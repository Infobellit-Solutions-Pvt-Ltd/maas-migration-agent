package services

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
)

var ErrPrecheckBusy = errors.New("a connection precheck is already running")

// ClassicPrecheckSnapshots reads active cloud-user pages without IBM or secret access.
type ClassicPrecheckSnapshots interface {
	ActiveCloudUser(context.Context, string) error
	GetSnapshot(context.Context, string, string) (models.ClassicInventoryPage, error)
}

// ClassicPrecheckHistory persists only typed, credential-free completed evidence.
type ClassicPrecheckHistory interface {
	Save(context.Context, models.SavedClassicPrecheckRun) error
	Read(context.Context, string, []models.ClassicServerReference) (models.SavedClassicPrechecks, error)
}

// ErrPrecheckResultsNotSaved indicates that probes completed but persistence did not confirm success.
var ErrPrecheckResultsNotSaved = errors.New("precheck results could not be saved")

// SourceSSHKeyInstaller installs RMM public access and verifies a fresh key-only login.
type SourceSSHKeyInstaller interface {
	InstallAndVerify(context.Context, utils.ConnectionTarget) (utils.SSHKeySetupResult, error)
}

// SourceConnectionChecker probes a resolved address without retaining credentials.
type SourceConnectionChecker interface {
	Check(context.Context, utils.ConnectionTarget) (bool, error)
}

// ClassicPrecheckService permits one batch and at most four concurrent probes.
// Keep one instance for the appliance's HTTP server.
type ClassicPrecheckService struct {
	store     ClassicPrecheckSnapshots
	checker   SourceConnectionChecker
	active    chan struct{}
	history   ClassicPrecheckHistory
	installer SourceSSHKeyInstaller
}

func NewClassicPrecheckService(store ClassicPrecheckSnapshots, checker SourceConnectionChecker, history ClassicPrecheckHistory, installer SourceSSHKeyInstaller) (*ClassicPrecheckService, error) {
	if store == nil || checker == nil || history == nil {
		return nil, errors.New("precheck dependencies are required")
	}
	return &ClassicPrecheckService{store: store, checker: checker, active: make(chan struct{}, 1), history: history, installer: installer}, nil
}

// ValidateClassicPrechecks normalizes defaults and rejects invalid entire batches
// before any cloud request or source login. It does not trim passwords.
func ValidateClassicPrechecks(input *models.RunClassicPrechecks) error {
	id, err := utils.CanonicalUUID(input.CloudUserID)
	if err != nil || len(input.Targets) < 1 || len(input.Targets) > 20 {
		return stores.ErrInvalidInput
	}
	input.CloudUserID = id
	pageID, err := utils.CanonicalUUID(input.InventoryPageID)
	if err != nil {
		return stores.ErrInvalidInput
	}
	input.InventoryPageID = pageID
	seen := make(map[models.ClassicServerReference]bool, len(input.Targets))
	for i := range input.Targets {
		target := &input.Targets[i]
		if target.ServerID <= 0 || (target.ServerType != "virtual" && target.ServerType != "bare_metal") || seen[target.ClassicServerReference] || !utils.ValidSourceAddress(target.ExpectedAddress) {
			return stores.ErrInvalidInput
		}
		seen[target.ClassicServerReference] = true
		if target.ConnectionOnly {
			if target.OS != "windows" || target.WinRMTransport != "" || target.Port < 1 || target.Port > 65535 {
				return stores.ErrInvalidInput
			}
			// TCP probing neither needs nor retains accidentally supplied login input.
			target.Username, target.Password = "", ""
			continue
		}
		if strings.TrimSpace(target.Username) == "" || strings.ContainsAny(target.Username, "\r\n\x00") || target.Password == "" || strings.ContainsRune(target.Password, 0) {
			return stores.ErrInvalidInput
		}
		switch target.OS {
		case "linux":
			if target.WinRMTransport != "" {
				return stores.ErrInvalidInput
			}
			if target.Port == 0 {
				target.Port = 22
			}
		case "windows":
			if target.WinRMTransport == "" {
				target.WinRMTransport = "https"
			}
			switch target.WinRMTransport {
			case "https":
				if target.Port == 0 {
					target.Port = 5986
				}
			case "http":
				if !input.AllowInsecureWinRMHTTP {
					return stores.ErrInvalidInput
				}
				if target.Port == 0 {
					target.Port = 5985
				}
			default:
				return stores.ErrInvalidInput
			}
		default:
			return stores.ErrInvalidInput
		}
		if target.Port < 1 || target.Port > 65535 {
			return stores.ErrInvalidInput
		}
	}
	return nil
}

// Run validates every resolved destination before sending any source credentials.
// Completed results stay in request order, including mixed probe outcomes.
func (s *ClassicPrecheckService) Run(ctx context.Context, input models.RunClassicPrechecks) (*models.ClassicPrecheckResponse, error) {
	// Copy the slice before default normalization so callers retain ownership.
	input.Targets = append([]models.ClassicPrecheckTarget(nil), input.Targets...)
	if err := ValidateClassicPrechecks(&input); err != nil {
		return nil, err
	}
	select {
	case s.active <- struct{}{}:
		defer func() { <-s.active }()
	default:
		return nil, ErrPrecheckBusy
	}
	startedAt := time.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, classicPrecheckTimeout)
	defer cancel()
	lookupCtx, stopLookup := context.WithTimeout(ctx, classicLookupTimeout)
	addresses, names, err := s.resolve(lookupCtx, input)
	stopLookup()
	if err != nil {
		return nil, err
	}
	results := make([]models.ClassicPrecheckResult, len(input.Targets))
	// Indices are distributed through a bounded, request-owned queue. Workers own
	// separate result slots, and all workers join before results are read.
	jobs := make(chan int, len(input.Targets))
	for i := range input.Targets {
		jobs <- i
	}
	close(jobs)
	var workers sync.WaitGroup
	for range min(4, len(input.Targets)) {
		workers.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				target := input.Targets[i]
				probeCtx, stop := context.WithTimeout(ctx, 15*time.Second)
				started := time.Now()
				protocol := "ssh"
				if target.OS == "windows" {
					protocol = "winrm-" + target.WinRMTransport
				}
				if target.ConnectionOnly {
					protocol = "tcp"
				}
				verified, err := s.checker.Check(probeCtx, utils.ConnectionTarget{Address: addresses[i], OS: target.OS, Port: target.Port, Username: target.Username, Password: target.Password, WinRMHTTPS: target.WinRMTransport == "https", SkipIdentityVerification: input.SkipIdentityVerification, TCPOnly: target.ConnectionOnly})
				if probeCtx.Err() != nil {
					err = probeCtx.Err()
				}
				stop()
				result := models.ClassicPrecheckResult{ClassicServerReference: target.ClassicServerReference, Address: addresses[i], Protocol: protocol, Port: target.Port, Status: "passed", CheckedAt: time.Now().UTC(), DurationMS: time.Since(started).Milliseconds(), Code: "connection_verified", Message: "Connection, authentication, and verification command succeeded.", IdentityVerified: verified}
				if target.ConnectionOnly {
					result.IdentityVerified = false
					result.Message = "TCP connectivity established. Login and server identity were not checked."
				}
				if err != nil {
					result.Status = "failed"
					result.IdentityVerified = false
					result.Code = precheckFailureCode(err)
					result.Message = precheckFailureMessage(result.Code)
				}
				results[i] = result
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Stage 2 starts only after every Stage 1 worker has joined.
	stageJobs := make(chan int, len(input.Targets))
	for i := range input.Targets {
		stageJobs <- i
	}
	close(stageJobs)
	var stageWorkers sync.WaitGroup
	for range min(4, len(input.Targets)) {
		stageWorkers.Go(func() {
			for i := range stageJobs {
				if ctx.Err() != nil {
					return
				}
				target := input.Targets[i]
				outcome := &models.ClassicSSHKeySetup{Status: "skipped", Code: "source_connection_failed", InstallationState: "not_attempted", CheckedAt: time.Now().UTC()}
				results[i].SSHKeySetup = outcome
				if target.OS != "linux" {
					outcome.Status = "not_applicable"
					outcome.Code = "windows_not_applicable"
					continue
				}
				if results[i].Status != "passed" {
					continue
				}
				if s.installer == nil {
					outcome.Code = "key_not_configured"
					continue
				}
				stageCtx, stop := context.WithTimeout(ctx, 30*time.Second)
				started := time.Now()
				evidence, err := s.installer.InstallAndVerify(stageCtx, utils.ConnectionTarget{Address: addresses[i], OS: target.OS, Username: target.Username, Password: target.Password, Port: target.Port, SkipIdentityVerification: input.SkipIdentityVerification})
				stageErr := stageCtx.Err()
				stop()
				outcome.CheckedAt = time.Now().UTC()
				outcome.DurationMS = time.Since(started).Milliseconds()
				outcome.InstallationState = evidence.InstallationState
				if outcome.InstallationState == "" {
					outcome.InstallationState = "not_attempted"
				}
				if evidence.Fingerprint != "" {
					outcome.Fingerprint = &evidence.Fingerprint
				}
				if err == nil && stageErr == nil {
					outcome.Status = "passed"
					outcome.Code = "key_login_verified"
					outcome.IdentityVerified = evidence.IdentityVerified
					outcome.LoginVerified = true
				} else {
					outcome.Status = "failed"
					outcome.Code = "key_setup_failed"
					var connection *utils.ConnectionError
					if errors.As(err, &connection) {
						switch connection.Code {
						case "key_config_invalid", "trust_not_configured", "connection_failed", "authentication_or_handshake_failed", "identity_untrusted", "key_inspection_failed", "key_install_outcome_unverified", "key_login_failed", "key_setup_interrupted", "output_limit":
							outcome.Code = connection.Code
						}
					}
					if stageErr != nil {
						outcome.Code = "key_setup_interrupted"
					}
				}
			}
		})
	}
	stageWorkers.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	completedAt := time.Now().UTC()
	runID, err := utils.NewUUID()
	if err != nil {
		return nil, ErrPrecheckResultsNotSaved
	}
	run := models.SavedClassicPrecheckRun{RunID: runID, CloudUserID: input.CloudUserID, InventoryPageID: input.InventoryPageID, StartedAt: startedAt, CompletedAt: completedAt, IdentityBypassed: input.SkipIdentityVerification, Items: make([]models.SavedClassicPrecheckResult, len(results))}
	for i, result := range results {
		run.Items[i] = models.SavedClassicPrecheckResult{ClassicPrecheckResult: result, ServerName: names[i]}
	}
	if err := s.history.Save(ctx, run); err != nil {
		return nil, &precheckSaveError{cause: err}
	}
	return &models.ClassicPrecheckResponse{RunID: runID, StartedAt: startedAt, CompletedAt: completedAt, Items: results}, nil
}
func (s *ClassicPrecheckService) resolve(ctx context.Context, input models.RunClassicPrechecks) ([]string, []string, error) {
	if err := s.store.ActiveCloudUser(ctx, input.CloudUserID); err != nil {
		return nil, nil, err
	}
	page, err := s.store.GetSnapshot(ctx, input.CloudUserID, input.InventoryPageID)
	if errors.Is(err, stores.ErrNotFound) {
		return nil, nil, stores.ErrConflict
	}
	if err != nil {
		return nil, nil, err
	}
	saved := make(map[models.ClassicServerReference]models.ClassicServer, len(page.Servers))
	for _, server := range page.Servers {
		if server.ID != nil {
			saved[models.ClassicServerReference{ServerType: server.Type, ServerID: *server.ID}] = server
		}
	}
	addresses := make([]string, len(input.Targets))
	names := make([]string, len(input.Targets))
	for i, target := range input.Targets {
		server, ok := saved[target.ClassicServerReference]
		if !ok {
			return nil, nil, stores.ErrConflict
		}
		if server.ID == nil || *server.ID != target.ServerID || server.Type != target.ServerType {
			return nil, nil, stores.ErrConflict
		}
		address := target.ExpectedAddress
		if !matchesInventoryAddress(server, address) {
			return nil, nil, stores.ErrConflict
		}
		addresses[i] = address
		if server.Name != nil && *server.Name != "" {
			names[i] = *server.Name
		} else if server.FQDN != nil && *server.FQDN != "" {
			names[i] = *server.FQDN
		} else {
			names[i] = fmt.Sprintf("Server %d", target.ServerID)
		}
	}
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	return addresses, names, nil
}
func precheckFailureCode(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	var check *utils.ConnectionError
	if errors.As(err, &check) {
		return check.Code
	}
	return "connection_failed"
}
func precheckFailureMessage(code string) string {
	switch code {
	case "connection_failed":
		return "TCP connectivity failed. The selected server IP and port could not be reached; login was not attempted."
	case "trust_not_configured":
		return "SSH trust is not configured. Configure known hosts or explicitly enable the test bypass."
	case "identity_untrusted":
		return "The server identity could not be verified."
	case "authentication_rejected", "authentication_or_handshake_failed", "authentication_or_command_failed":
		return "Authentication or protocol verification was rejected. Check credentials and server policy."
	case "timeout", "timeout_or_cancelled":
		return "The connection precheck timed out."
	case "cancelled":
		return "The connection precheck was cancelled."
	case "command_failed", "verification_failed":
		return "The fixed verification command did not complete successfully."
	case "output_limit":
		return "The server response exceeded the verification output limit."
	default:
		return "Unable to verify the source connection."
	}
}

// Saved returns historical results for active inventory without credentials or cloud calls.
func (s *ClassicPrecheckService) Saved(ctx context.Context, cloudID, pageID string) (models.SavedClassicPrechecks, error) {
	empty := models.SavedClassicPrechecks{}
	cloudID, err := utils.CanonicalUUID(cloudID)
	if err != nil {
		return empty, stores.ErrInvalidInput
	}
	pageID, err = utils.CanonicalUUID(pageID)
	if err != nil {
		return empty, stores.ErrInvalidInput
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.store.ActiveCloudUser(ctx, cloudID); err != nil {
		return empty, err
	}
	page, err := s.store.GetSnapshot(ctx, cloudID, pageID)
	if errors.Is(err, stores.ErrNotFound) {
		return empty, stores.ErrConflict
	}
	if err != nil {
		return empty, err
	}
	refs := make([]models.ClassicServerReference, 0, len(page.Servers))
	servers := make(map[models.ClassicServerReference]models.ClassicServer, len(page.Servers))
	for _, server := range page.Servers {
		if server.ID == nil {
			continue
		}
		ref := models.ClassicServerReference{ServerType: server.Type, ServerID: *server.ID}
		refs = append(refs, ref)
		servers[ref] = server
	}
	saved, err := s.history.Read(ctx, cloudID, refs)
	if err != nil {
		return empty, err
	}
	match := func(result *models.SavedClassicPrecheckResult) {
		server, exists := servers[result.ClassicServerReference]
		result.MatchesCurrentAddress = exists && matchesInventoryAddress(server, result.Address)
		if result.Status == "passed" {
			result.Message = "Connection, authentication, and verification command succeeded."
			if result.Protocol == "tcp" {
				result.Message = "TCP connectivity established. Login and server identity were not checked."
			}
		} else {
			result.Message = precheckFailureMessage(result.Code)
		}
	}
	for i := range saved.Items {
		match(&saved.Items[i])
	}
	if saved.LatestRun != nil {
		for i := range saved.LatestRun.Items {
			match(&saved.LatestRun.Items[i])
			if !saved.LatestRun.Items[i].MatchesCurrentAddress {
				saved.LatestRun.OutdatedTargets = true
			}
		}
	}
	return saved, nil
}

type precheckSaveError struct{ cause error }

func (e *precheckSaveError) Error() string   { return ErrPrecheckResultsNotSaved.Error() }
func (e *precheckSaveError) Unwrap() []error { return []error{ErrPrecheckResultsNotSaved, e.cause} }

// matchesInventoryAddress permits only usable addresses saved for this server.
func matchesInventoryAddress(server models.ClassicServer, address string) bool {
	if !utils.ValidSourceAddress(address) {
		return false
	}
	checked, err := netip.ParseAddr(address)
	if err != nil {
		return false
	}
	for _, saved := range []*string{server.PublicIP, server.PrivateIP} {
		if saved == nil {
			continue
		}
		current, err := netip.ParseAddr(*saved)
		if err == nil && current.Unmap() == checked.Unmap() {
			return true
		}
	}
	return false
}
