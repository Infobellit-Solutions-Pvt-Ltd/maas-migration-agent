package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
)

var ErrMigrationDisabled = errors.New("MMM migration integration is not configured")
var ErrMigrationUpstream = errors.New("MMM migration lookup is unavailable")
var ErrMigrationAccess = errors.New("source key-only access could not be verified")

type MigrationWorkflowRepository interface {
	SourceEvidence(context.Context, models.StartMigration) (models.MigrationSourceEvidence, error)
	ByRequestKey(context.Context, string) (models.MigrationDetail, error)
	Prepare(context.Context, models.PrepareMigration) (models.MigrationDetail, error)
	Get(context.Context, string) (models.MigrationDetail, error)
	List(context.Context, string, int, int) ([]models.MigrationDetail, error)
	Summary(context.Context, string) (models.DashboardSummary, error)
	Lease(context.Context, string, time.Duration) (models.MigrationDetail, error)
	BeginSubmission(context.Context, string, string, json.RawMessage) error
	SaveObservation(context.Context, string, string, models.MigrationStatus, *string, *int, models.MigrationObservation) error
	SaveTerminalCLIProgress(context.Context, string, models.MigrationObservation, models.MigrationCLIProgress) error
	Schedule(context.Context, string) error
}
type MigrationRemote interface {
	ShowHost(context.Context, string) (rmm.HostMetadata, error)
	SubmitDirectSync(context.Context, rmm.DirectSyncRequest) (rmm.Submission, error)
	ObserveMigration(context.Context, string, uint64) (models.MigrationObservation, error)
}
type MigrationOutputReader interface {
	FetchMigrationOutput(context.Context, uint64, string) (models.MigrationOutput, error)
}
type MigrationProgressReader interface {
	ReadProgress(context.Context, uint64, string, string) (models.MigrationCLIProgress, error)
}
type MigrationAccess interface {
	IdentityVerificationEnabled() bool
	Fingerprint(context.Context) (string, error)
	VerifyAccess(context.Context, utils.ConnectionTarget) error
}
type MigrationProvisioning interface {
	ProvisioningOptions(context.Context, string) (*CloudUserProvisioningOptions, error)
}
type MigrationWorkflowDependencies struct {
	Progress         MigrationProgressReader
	Store            MigrationWorkflowRepository
	Clouds           CloudUserInventoryStore
	Provisioning     MigrationProvisioning
	Output           MigrationOutputReader
	Remote           MigrationRemote
	Access           MigrationAccess
	OperationTimeout time.Duration
	Logger           *slog.Logger
}

// MigrationWorkflowService owns one bounded worker, explicitly run by the process.
type MigrationWorkflowService struct {
	deps  MigrationWorkflowDependencies
	wake  chan struct{}
	owner string
}

func NewMigrationWorkflowService(deps MigrationWorkflowDependencies) (*MigrationWorkflowService, error) {
	if deps.Store == nil || deps.Clouds == nil || deps.OperationTimeout < 0 {
		return nil, errors.New("invalid migration dependencies")
	}
	if deps.OperationTimeout == 0 {
		deps.OperationTimeout = 180 * time.Second
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	owner, err := utils.NewUUID()
	if err != nil {
		return nil, err
	}
	return &MigrationWorkflowService{deps: deps, wake: make(chan struct{}, 1), owner: owner}, nil
}
func (s *MigrationWorkflowService) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}
func terminalMigration(status models.MigrationStatus) bool {
	return status == models.MigrationSucceeded || status == models.MigrationFailed || status == models.MigrationCancelled
}

func normalizeStartMigration(input models.StartMigration) (models.StartMigration, error) {
	ids := []*string{&input.CloudUserID, &input.InventoryPageID, &input.PrecheckRunID}
	for _, id := range ids {
		canonical, err := utils.CanonicalUUID(*id)
		if err != nil {
			return input, stores.ErrInvalidInput
		}
		*id = canonical
	}
	input.SourceUsername = strings.TrimSpace(input.SourceUsername)
	input.TargetName = strings.TrimSpace(input.TargetName)
	if input.ServerID <= 0 || (input.ServerType != "virtual" && input.ServerType != "bare_metal") || !utils.ValidSourceAddress(input.ExpectedAddress) || input.SourcePort < 1 || input.SourcePort > 65535 || input.SourceUsername == "" || len(input.SourceUsername) > 255 || strings.ContainsFunc(input.SourceUsername, unicode.IsControl) || !rmm.IsMigrationName(input.TargetName) {
		return input, stores.ErrInvalidInput
	}
	for _, value := range []string{input.TargetRegion, input.VPC, input.SecurityGroup} {
		if len(value) > 154 || strings.ContainsFunc(value, unicode.IsControl) {
			return input, stores.ErrInvalidInput
		}
	}
	switch input.TargetMode {
	case models.MigrationTargetAutoprovision:
		if input.TargetCloudUserID == "" {
			input.TargetCloudUserID = input.CloudUserID
		}
		targetID, err := utils.CanonicalUUID(input.TargetCloudUserID)
		if err != nil {
			return input, stores.ErrInvalidInput
		}
		input.TargetCloudUserID = targetID
		if strings.TrimSpace(input.TargetRegion) == "" || strings.TrimSpace(input.VPC) == "" || input.AcknowledgeOverwrite {
			return input, stores.ErrInvalidInput
		}
	case models.MigrationTargetExisting:
		if input.TargetCloudUserID != "" || !input.AcknowledgeOverwrite || input.TargetRegion != "" || input.VPC != "" || input.SecurityGroup != "" {
			return input, stores.ErrInvalidInput
		}
	default:
		return input, stores.ErrInvalidInput
	}
	return input, nil
}
func migrationRequestKey(actor, key string) (string, error) {
	if _, err := utils.CanonicalUUID(actor); err != nil {
		return "", stores.ErrInvalidInput
	}
	if len(key) < 1 || len(key) > 128 {
		return "", stores.ErrInvalidInput
	}
	for _, r := range key {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_.:-", r)) {
			return "", stores.ErrInvalidInput
		}
	}
	return "http:" + actor + ":" + key, nil
}

func (s *MigrationWorkflowService) Create(ctx context.Context, actor, key string, input models.StartMigration) (models.MigrationDetail, error) {
	var empty models.MigrationDetail
	input, err := normalizeStartMigration(input)
	if err != nil {
		return empty, err
	}
	requestKey, err := migrationRequestKey(actor, key)
	if err != nil {
		return empty, err
	}
	encoded, _ := json.Marshal(input)
	sum := sha256.Sum256(encoded)
	hash := hex.EncodeToString(sum[:])
	existing, err := s.deps.Store.ByRequestKey(ctx, requestKey)
	if err == nil {
		if existing.RequestHash != hash {
			return empty, stores.ErrConflict
		}
		return existing, nil
	}
	if !errors.Is(err, stores.ErrNotFound) {
		return empty, err
	}
	if s.deps.Remote == nil || s.deps.Access == nil {
		return empty, ErrMigrationDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, s.deps.OperationTimeout)
	defer cancel()
	cloud, err := s.deps.Clouds.Get(ctx, input.CloudUserID)
	if err != nil {
		return empty, err
	}
	if cloud.ArchivedAt != nil || cloud.Provider != "ibm" {
		return empty, stores.ErrNotFound
	}
	evidence, err := s.deps.Store.SourceEvidence(ctx, input)
	if err != nil {
		return empty, err
	}
	fingerprint, err := s.deps.Access.Fingerprint(ctx)
	if err != nil {
		return empty, ErrMigrationAccess
	}
	if fingerprint != evidence.Fingerprint {
		return empty, stores.ErrConflict
	}
	if err = s.deps.Access.VerifyAccess(ctx, utils.ConnectionTarget{OS: "linux", Address: evidence.Address, Port: evidence.Port, Username: input.SourceUsername, SkipIdentityVerification: evidence.IdentityBypassed}); err != nil {
		return empty, fmt.Errorf("%w: %w", ErrMigrationAccess, contextError(ctx, err))
	}
	evidence.IdentityVerified = evidence.IdentityVerified && s.deps.Access.IdentityVerificationEnabled() && !evidence.IdentityBypassed
	prepared := models.PrepareMigration{Input: input, Source: evidence, Actor: actor, RequestKey: requestKey, RequestHash: hash, CloudName: cloud.Name, SourceFriendlyName: fmt.Sprintf("maas-classic-%s-%d", input.ServerType, input.ServerID)}
	if input.TargetMode == models.MigrationTargetAutoprovision {
		if s.deps.Provisioning == nil {
			return empty, ErrMigrationDisabled
		}
		options, err := s.deps.Provisioning.ProvisioningOptions(ctx, input.TargetCloudUserID)
		if err != nil {
			return empty, err
		}
		prepared.CloudName = options.Name
		valid := false
		for _, region := range options.Regions {
			if region.Name != input.TargetRegion {
				continue
			}
			for _, vpc := range region.VPCs {
				if vpc.Name != input.VPC {
					continue
				}
				if input.SecurityGroup == "" {
					valid = true
				}
				for _, group := range vpc.SecurityGroups {
					if group == input.SecurityGroup {
						valid = true
					}
				}
			}
		}
		if !valid {
			return empty, stores.ErrConflict
		}
	} else {
		target, err := s.Target(ctx, input.TargetName)
		if err != nil {
			return empty, err
		}
		if sameMigrationAddress(target.Address, evidence.Address) || target.Name == prepared.SourceFriendlyName {
			return empty, stores.ErrConflict
		}
		prepared.TargetAddress = target.Address
		prepared.TargetPort = target.SSHPort
	}
	result, err := s.deps.Store.Prepare(ctx, prepared)
	if err == nil {
		s.notify()
	}
	return result, err
}
func contextError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
func (s *MigrationWorkflowService) Target(ctx context.Context, name string) (rmm.HostMetadata, error) {
	if !rmm.IsMigrationName(name) {
		return rmm.HostMetadata{}, stores.ErrInvalidInput
	}
	if s.deps.Remote == nil {
		return rmm.HostMetadata{}, ErrMigrationDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, s.deps.OperationTimeout)
	defer cancel()
	target, err := s.deps.Remote.ShowHost(ctx, name)
	if err != nil {
		return target, fmt.Errorf("%w: %w", ErrMigrationUpstream, contextError(ctx, err))
	}
	if target.Name != name || target.OS != "OS_TYPE_LINUX" || !utils.ValidSourceAddress(target.Address) || target.SSHPort < 1 || target.SSHPort > 65535 || target.State != "Discovered" {
		return target, stores.ErrConflict
	}
	target.Waves = nil
	return target, nil
}
func (s *MigrationWorkflowService) Get(ctx context.Context, id string) (models.MigrationDetail, error) {
	if _, err := utils.CanonicalUUID(id); err != nil {
		return models.MigrationDetail{}, stores.ErrInvalidInput
	}
	return s.deps.Store.Get(ctx, id)
}
func (s *MigrationWorkflowService) List(ctx context.Context, id string, limit, offset int) ([]models.MigrationDetail, error) {
	if _, err := utils.CanonicalUUID(id); err != nil {
		return nil, stores.ErrInvalidInput
	}
	if limit < 1 || limit > 100 || offset < 0 {
		return nil, stores.ErrInvalidInput
	}
	return s.deps.Store.List(ctx, id, limit, offset)
}
func (s *MigrationWorkflowService) Summary(ctx context.Context, id string) (models.DashboardSummary, error) {
	if _, err := utils.CanonicalUUID(id); err != nil {
		return models.DashboardSummary{}, stores.ErrInvalidInput
	}
	return s.deps.Store.Summary(ctx, id)
}
func (s *MigrationWorkflowService) Refresh(ctx context.Context, id string) (models.MigrationDetail, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return current, err
	}
	if s.deps.Remote == nil {
		return current, ErrMigrationDisabled
	}
	if !terminalMigration(current.Status) {
		if err = s.deps.Store.Schedule(ctx, id); err != nil {
			return current, err
		}
		s.notify()
	} else if current.JobID != nil {
		jobID, err := strconv.ParseUint(*current.JobID, 10, 64)
		if err != nil {
			return current, stores.ErrInvalidInput
		}
		observed := current.Observation
		s.readCLIProgress(ctx, jobID, current, &observed)
		if err = s.deps.Store.SaveTerminalCLIProgress(ctx, current.ID, current.Observation, *observed.CLIProgress); err != nil && !errors.Is(err, stores.ErrConflict) {
			return current, err
		}
		return s.Get(ctx, current.ID)
	}
	return current, nil
}

// Run stops on cancellation; the application waits for it before closing the pool.
// One synchronous operation per worker prevents overlapping reconciliation calls.
func (s *MigrationWorkflowService) Run(ctx context.Context) {
	if s.deps.Remote == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	s.notify()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wake:
		}
		if ctx.Err() != nil {
			return
		}
		op, cancel := context.WithTimeout(ctx, s.deps.OperationTimeout)
		if err := s.ProcessNext(op); err != nil && !errors.Is(err, stores.ErrNotFound) && ctx.Err() == nil {
			s.deps.Logger.Error("MMM migration worker operation could not be persisted or reconciled")
		}
		cancel()
	}
}

// ProcessNext is also used by deterministic worker tests without spawning goroutines.
func (s *MigrationWorkflowService) ProcessNext(ctx context.Context) error {
	if s.deps.Remote == nil {
		return ErrMigrationDisabled
	}
	item, err := s.deps.Store.Lease(ctx, s.owner, s.deps.OperationTimeout+time.Minute)
	if err != nil {
		return err
	}
	observation := item.Observation
	if observation.Phases == nil {
		observation.Phases = []models.MigrationPhase{}
	}
	status := item.Status
	var jobID *string
	var httpStatus *int
	if status == models.MigrationQueued {
		// Validate local key identity and fresh access immediately before the one submission.
		cloud, cloudErr := s.deps.Clouds.Get(ctx, item.CloudUserID)
		accessErr := error(nil)
		if s.deps.Access == nil {
			accessErr = ErrMigrationDisabled
		} else {
			fingerprint, err := s.deps.Access.Fingerprint(ctx)
			accessErr = err
			if fingerprint != item.SourceFingerprint || (item.SourceIdentityVerified && !s.deps.Access.IdentityVerificationEnabled()) {
				accessErr = stores.ErrConflict
			}
			if accessErr == nil {
				accessErr = s.deps.Access.VerifyAccess(ctx, utils.ConnectionTarget{OS: "linux", Address: item.SourceAddress, Port: item.SourcePort, Username: item.SourceUsername, SkipIdentityVerification: item.SkipIdentityVerification})
			}
		}
		if cloudErr != nil || cloud.ArchivedAt != nil || accessErr != nil {
			status = models.MigrationFailed
			observation.Error = "Source key-only access or saved cloud user is no longer available; no migration was submitted"
		} else {
			request := rmm.DirectSyncRequest{Source: item.SourceAddress, SourceName: item.SourceFriendlyName, Username: item.SourceUsername, Port: item.SourcePort, TargetName: item.TargetName, TargetAddress: item.TargetAddress, Region: item.Region, VPC: item.VPC, SecurityGroup: item.SecurityGroup, JobName: "maas-" + item.ID}
			if item.TargetMode == models.MigrationTargetAutoprovision {
				request.CloudName = item.CloudName
			}
			command, err := rmm.BuildDirectSyncCommand(request)
			if err != nil {
				return err
			}
			if err = s.deps.Store.BeginSubmission(ctx, item.ID, s.owner, command); err != nil {
				return err
			}
			submission, submitErr := s.deps.Remote.SubmitDirectSync(ctx, request)
			httpStatus = &submission.HTTPStatus
			status = models.MigrationUnknown
			observation.Error = "Submission unverified; do not submit again. MMM may already be running this migration"
			if submission.Accepted && submission.JobID > 0 {
				job := strconv.FormatUint(submission.JobID, 10)
				jobID = &job
				status = models.MigrationRunning
				observation.Error = ""
			} else if submission.Rejected {
				status = models.MigrationFailed
				observation.Error = "MMM rejected the submission before accepting a migration"
			}
			_ = submitErr // Persist only the safe classification, never upstream content.
		}
	} else if item.JobID != nil {
		id, err := strconv.ParseUint(*item.JobID, 10, 64)
		if err != nil {
			return err
		}
		observed, err := s.deps.Remote.ObserveMigration(ctx, item.SourceFriendlyName, id)
		if err != nil {
			observation.Error = "MMM status update unavailable; showing the last observation"
		} else {
			observation = observed
			observation.CLIProgress = item.Observation.CLIProgress
			status = observed.Status
		}
		s.readCLIProgress(ctx, id, item, &observation)
	} else {
		// An interrupted submission cannot safely be replayed or matched by lookup job IDs.
		status = models.MigrationUnknown
		observation.Error = "Submission unverified; operator reconciliation is required. No migration command was repeated"
		_, _ = s.deps.Remote.ShowHost(ctx, item.SourceFriendlyName)
	}
	// The remote context may have expired. A short cleanup context saves uncertainty,
	// but never performs additional network calls or replays a command.
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.deps.Store.SaveObservation(saveCtx, item.ID, s.owner, status, jobID, httpStatus, observation)
}

func (s *MigrationWorkflowService) readCLIProgress(ctx context.Context, jobID uint64, item models.MigrationDetail, observation *models.MigrationObservation) {
	code := "cli_unavailable"
	if s.deps.Progress != nil {
		progress, err := s.deps.Progress.ReadProgress(ctx, jobID, item.SourceFriendlyName, item.TargetName)
		if err == nil {
			observation.CLIProgress = &progress
			return
		}
		code = "cli_read_failed"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			code = "cli_read_interrupted"
		}
		if errors.Is(err, utils.ErrMigrationCLIOutputLimit) {
			code = "cli_output_limit"
		}
	}
	progress := models.MigrationCLIProgress{Stages: []models.MigrationLogStage{}, Volumes: []models.MigrationVolumeProgress{}}
	if observation.CLIProgress != nil {
		progress = *observation.CLIProgress
	}
	progress.Availability = "unavailable"
	if progress.ReadAt != nil {
		progress.Availability = "stale"
	}
	progress.Code = code
	observation.CLIProgress = &progress
}

func sameMigrationAddress(first, second string) bool {
	a, e1 := netip.ParseAddr(first)
	b, e2 := netip.ParseAddr(second)
	return e1 == nil && e2 == nil && a.Unmap() == b.Unmap()
}

// Output reads the confirmed remote job only; it never submits or retries migration.
func (s *MigrationWorkflowService) Output(ctx context.Context, id string) (models.MigrationOutput, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return models.MigrationOutput{}, err
	}
	if current.JobID == nil {
		return models.MigrationOutput{}, stores.ErrConflict
	}
	job, err := strconv.ParseUint(*current.JobID, 10, 64)
	if err != nil || job == 0 {
		return models.MigrationOutput{}, stores.ErrConflict
	}
	if s.deps.Output == nil {
		return models.MigrationOutput{}, ErrMigrationDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, s.deps.OperationTimeout)
	defer cancel()
	output, err := s.deps.Output.FetchMigrationOutput(ctx, job, current.SourceFriendlyName)
	if err != nil {
		if ctx.Err() != nil {
			return output, ctx.Err()
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return output, err
		}
		return models.MigrationOutput{}, ErrMigrationUpstream
	}
	if output.JobID != job {
		return models.MigrationOutput{}, ErrMigrationUpstream
	}
	return output, nil
}
