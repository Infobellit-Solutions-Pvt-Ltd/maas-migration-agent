package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// ClassicClient is the service's credential-bearing collection boundary.
type ClassicClient interface {
	ValidateAccount(context.Context, string) (int64, error)
	CollectInventory(context.Context, int64, string) (classic.Inventory, error)
}

// ManagedServiceClient collects IBM Cloud metadata outside the agent graph.
type ManagedServiceClient interface {
	CollectInventory(context.Context, string) (classic.Inventory, error)
}

// Dependencies supplies independent credential-bearing collectors and fact analysis.
type Dependencies struct {
	Classic         ClassicClient
	ManagedServices ManagedServiceClient
	Analyzer        Analyzer
}

// Analyzer receives inventory facts only; no credential resolution is available.
type Analyzer interface {
	Analyze(context.Context, Input) (Analysis, error)
}

// Service composes collection and analysis without storing credentials.
type Service struct {
	classic  ClassicClient
	managed  ManagedServiceClient
	analyzer Analyzer
	cfg      ServiceConfig
}

// ServiceConfig requires an overall deadline and selects a local test policy.
// The zero Retry policy makes a single attempt.
type ServiceConfig struct {
	Timeout time.Duration
	Mode    evidence.Mode
	Retry   RetryPolicy
}

// NewService requires explicit dependencies and a positive overall deadline.
func NewService(deps Dependencies, cfg ServiceConfig) (*Service, error) {
	if deps.Classic == nil || deps.ManagedServices == nil || deps.Analyzer == nil || cfg.Timeout <= 0 || (cfg.Mode != "" && !cfg.Mode.Valid()) || !cfg.Retry.valid() {
		return nil, ErrInvalidInput
	}
	return &Service{classic: deps.Classic, managed: deps.ManagedServices, analyzer: deps.Analyzer, cfg: cfg}, nil
}

// Discover uses the key only for backend collection, before entering the agent.
// Always inspect both the result and error: an analysis failure retains inventory.
// Only transient provider failures are retried, within the one overall deadline.
func (s *Service) Discover(ctx context.Context, apiKey string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()
	var attempts []Attempt
	delay := s.cfg.Retry.Backoff
	for number := 1; ; number++ {
		result, err := s.attempt(ctx, apiKey)
		entry := Attempt{Number: number, Outcome: "completed"}
		if err != nil {
			entry.Outcome, entry.Category = "stopped", FailureCategory(err)
		}
		if err == nil || number >= s.cfg.Retry.attempts() || !retryable(err) || ctx.Err() != nil {
			return withAttempts(result, s.cfg.Retry, append(attempts, entry)), err
		}
		entry.Outcome = "retry"
		if waitErr := wait(ctx, delay); waitErr != nil {
			entry.Outcome = "stopped"
			return withAttempts(result, s.cfg.Retry, append(attempts, entry)), waitErr
		}
		attempts = append(attempts, entry)
		delay *= 2
	}
}

// withAttempts records attempt history only when the policy allows retries.
func withAttempts(result Result, policy RetryPolicy, attempts []Attempt) Result {
	if policy.attempts() > 1 {
		result.Attempts = attempts
	}
	return result
}

// attempt runs one collection and analysis pass under the overall deadline set by Discover.
func (s *Service) attempt(ctx context.Context, apiKey string) (Result, error) {
	result := Result{RequiresReview: true, AnalysisStatus: AnalysisNotRun, RulesEngine: evidence.RulesEngine, Findings: []Finding{}, Review: evidence.Decide(s.cfg.Mode, "", []Finding{{Severity: evidence.Blocker}})}
	if strings.TrimSpace(apiKey) == "" || len(apiKey) > 4096 {
		return result, ErrInvalidInput
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	accountID, err := s.classic.ValidateAccount(ctx, apiKey)
	if err != nil {
		return result, safeError(ctx, err)
	}
	if accountID <= 0 {
		return result, integrations.ErrDependency
	}
	result.AccountID = accountID
	inventory, collectErr := s.classic.CollectInventory(ctx, accountID, apiKey)
	if ctx.Err() == nil && collectErr == nil {
		managed, managedErr := s.managed.CollectInventory(ctx, apiKey)
		inventory.Resources = append(inventory.Resources, managed.Resources...)
		inventory.Categories = append(inventory.Categories, managed.Categories...)
		collectErr = managedErr
	}
	result.Inventory, err = cloneInventory(inventory.WithoutSubnets())
	if err != nil {
		return result, err
	}
	redactInventory(&result.Inventory, apiKey)
	if collectErr != nil {
		// Keep safe partial facts and identify incomplete categories even when
		// cancellation prevented rule execution.
		if normalized, normalizeErr := evidence.Normalize(ctx, result.Inventory, accountID); normalizeErr == nil {
			result.Findings, result.Review, _ = evidence.Evaluate(ctx, accountID, normalized, s.cfg.Mode)
		}
		result.Findings = append(result.Findings, Finding{Code: "collection_failed", Message: "Inventory collection did not finish successfully", Severity: evidence.Blocker})
		sort.Slice(result.Findings, func(i, j int) bool {
			a, b := result.Findings[i], result.Findings[j]
			return a.Code+"\x00"+a.ResourceKey+"\x00"+a.Message < b.Code+"\x00"+b.ResourceKey+"\x00"+b.Message
		})
		result.Review = evidence.Decide(s.cfg.Mode, result.Review.InputHash, result.Findings)
		return result, safeError(ctx, collectErr)
	}
	result.AnalysisStatus = AnalysisFailed
	analysisInput, err := cloneInventory(result.Inventory)
	if err != nil {
		return result, err
	}
	analysis, err := s.analyzer.Analyze(ctx, Input{AccountID: accountID, Inventory: analysisInput, Mode: s.cfg.Mode})
	if err != nil {
		return result, safeError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	result.Inventory = analysis.Inventory
	// Preserve the collection timestamp in output, outside canonical hashes.
	result.Inventory.CollectedAt = inventory.CollectedAt
	result.Findings = analysis.Findings
	result.Review = analysis.Review
	result.RequiresReview = result.Review.Status != evidence.Accepted

	result.AnalysisStatus = AnalysisCompleted
	return result, nil
}

func cloneInventory(inventory classic.Inventory) (classic.Inventory, error) {
	data, err := json.Marshal(inventory)
	if err != nil {
		return classic.Inventory{}, ErrInvalidInput
	}
	var clone classic.Inventory
	if json.Unmarshal(data, &clone) != nil {
		return classic.Inventory{}, ErrInvalidInput
	}
	return clone, nil
}

func redactInventory(inventory *classic.Inventory, apiKey string) {
	clean := func(s string) string { return strings.ReplaceAll(s, apiKey, "[REDACTED]") }
	for i := range inventory.Categories {
		c := &inventory.Categories[i]
		c.Kind, c.ErrorCode, c.ErrorDescription = clean(c.Kind), clean(c.ErrorCode), clean(c.ErrorDescription)
	}
	for i := range inventory.Resources {
		r := &inventory.Resources[i]
		for _, value := range []*string{&r.ID, &r.Kind, &r.Name, &r.OS, &r.OSVersion, &r.PublicIP, &r.PrivateIP, &r.DataCenter, &r.Network, &r.CIDR, &r.PlacementSource, &r.StorageType, &r.SubnetType, &r.RoutingType, &r.EndpointIP, &r.Endpoint, &r.Status} {
			*value = clean(*value)
		}
		if m := r.ManagedService; m != nil {
			for _, field := range []*string{&m.CloudAccountID, &m.CRN, &m.Region, &m.ServiceID, &m.PlanID, &m.ResourceGroupID, &m.State, &m.Type, &m.DeploymentCRN} {
				*field = clean(*field)
			}
		}
		for j := range r.Attachments {
			ref := &r.Attachments[j]
			ref.ID, ref.Kind, ref.Relation = clean(ref.ID), clean(ref.Kind), clean(ref.Relation)
		}
		for j := range r.BackendMembers {
			m := &r.BackendMembers[j]
			m.ID, m.Address, m.Status = clean(m.ID), clean(m.Address), clean(m.Status)
		}
		for j := range r.PlacementEvidence {
			r.PlacementEvidence[j].Source = clean(r.PlacementEvidence[j].Source)
			r.PlacementEvidence[j].DataCenter = clean(r.PlacementEvidence[j].DataCenter)
			r.PlacementEvidence[j].ResourceID = clean(r.PlacementEvidence[j].ResourceID)
		}
		for j := range r.VLANIDs {
			r.VLANIDs[j] = clean(r.VLANIDs[j])
		}
		for j := range r.SubnetIDs {
			r.SubnetIDs[j] = clean(r.SubnetIDs[j])
		}
		for j := range r.VLANEvidence {
			observation := &r.VLANEvidence[j]
			for _, field := range []*string{&observation.VLANID, &observation.Source, &observation.InterfaceID, &observation.AddressID, &observation.PrimarySubnetID} {
				*field = clean(*field)
			}
		}
		for j := range r.StorageVolumeIDs {
			r.StorageVolumeIDs[j] = clean(r.StorageVolumeIDs[j])
		}
		classic.RedactHardwareDetails(r, apiKey)
		for j := range r.Disks {
			r.Disks[j].ID, r.Disks[j].Type = clean(r.Disks[j].ID), clean(r.Disks[j].Type)
		}
	}
}

func safeError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var timeoutProvider *integrations.ProviderError
	if errors.As(err, &timeoutProvider) && errors.Is(err, context.DeadlineExceeded) {
		// A per-request timeout keeps both facts: the deadline category and the provider code used by retries.
		return errors.Join(context.DeadlineExceeded, timeoutProvider)
	}
	for _, category := range []error{context.Canceled, context.DeadlineExceeded, ErrInvalidInput, evidence.ErrInvalid, ErrAnalysis} {
		if errors.Is(err, category) {
			return category
		}
	}
	if errors.Is(err, integrations.ErrAPIKeyInvalid) {
		return errors.Join(integrations.ErrCredentials, integrations.ErrAPIKeyInvalid)
	}
	if errors.Is(err, integrations.ErrIdentityLink) {
		return errors.Join(integrations.ErrCredentials, integrations.ErrIdentityLink)
	}
	var provider *integrations.ProviderError
	if errors.As(err, &provider) {
		return provider
	}
	for _, category := range []error{integrations.ErrInvalid, integrations.ErrCredentials, integrations.ErrPermission, integrations.ErrLimit, integrations.ErrDependency} {
		if errors.Is(err, category) {
			return category
		}
	}
	return ErrAnalysis
}
