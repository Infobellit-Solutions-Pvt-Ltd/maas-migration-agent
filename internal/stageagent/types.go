// Package stageagent defines stage envelopes, blockers, and the StageAgent contract.
package stageagent

import (
	"context"
	"time"
)

// Execution modes from the Orchestrator (CLI may still say assisted/autonomous).
const (
	ModeGuided     = "GUIDED"
	ModeAutonomous = "AUTONOMOUS"
)

// Outcomes reported by agents (domain results, not infra errors).
const (
	OutcomeSucceeded  = "SUCCEEDED"
	OutcomeBlocked    = "BLOCKED"
	OutcomeNeedsInput = "NEEDS_INPUT"
	OutcomeFailed     = "FAILED"
)

// Validation verdicts set by the Orchestrator.
const (
	VerdictAccepted    = "ACCEPTED"
	VerdictRejected    = "REJECTED"
	VerdictNeedsInput  = "NEEDS_INPUT"
	VerdictUnsupported = "UNSUPPORTED"
)

// Acceptance recorded on validations.
const (
	AcceptanceSystem          = "SYSTEM"
	AcceptancePendingApproval = "PENDING_APPROVAL"
	AcceptanceNone            = "NONE"
)

// Execution triggers.
const (
	TriggerInitial     = "INITIAL"
	TriggerAutoRetry   = "AUTO_RETRY"
	TriggerRetry       = "RETRY"
	TriggerReExecution = "RE_EXECUTION"
	TriggerEdit        = "EDIT"
	TriggerResume      = "RESUME"
)

// Blocker severity and category.
const (
	SeverityBlocker = "blocker"
	SeverityWarning = "warning"

	CategoryDecision    = "DECISION"
	CategoryMissingInfo = "MISSING_INFO"
	CategoryException   = "EXCEPTION"
	CategoryUnsupported = "UNSUPPORTED"
	CategoryEvidenceGap = "EVIDENCE_GAP"

	ResolvableOperator = "OPERATOR"
	ResolvableEngineer = "ENGINEER"
	ResolvableSystem   = "SYSTEM"
)

// Stage and agent ids.
const (
	StageDiscovery           = "DISCOVERY"
	StageSourceDesign        = "SOURCE_DESIGN"
	StageProfileMapping      = "PROFILE_MAPPING"
	StageTargetDesign        = "TARGET_DESIGN"
	AgentDiscovery           = "discovery-agent"
	AgentSourceDesign        = "source-design-agent"
	AgentProfileMapping      = "profile-mapping-agent"
	AgentTargetDesign        = "target-design-agent"
	ProfileDiscoveryReadonly = "discovery-readonly.v1"
	ProfileDesignReadonly    = "design-readonly.v1"
	ProfilePlatformStage     = "platform-stage.v1"
)

// ArtifactRef pins an immutable artifact version.
type ArtifactRef struct {
	ArtifactID string `json:"artifact_id"`
	Version    int    `json:"version"`
	SHA256     string `json:"sha256"`
}

// Blocker is the stable stage blocker object (design §12.4).
type Blocker struct {
	Code         string `json:"code"`
	Severity     string `json:"severity"`
	Category     string `json:"category"`
	ResourceKey  string `json:"resource_key,omitempty"`
	Message      string `json:"message"`
	ResolvableBy string `json:"resolvable_by"`
	EvidenceRef  string `json:"evidence_ref,omitempty"`
}

// ExecutionEnvelope is what the Orchestrator passes into StageAgent.Run.
type ExecutionEnvelope struct {
	ExecutionID   string            `json:"execution_id"`
	TenantID      string            `json:"tenant_id"`
	ProjectID     string            `json:"project_id"`
	StageID       string            `json:"stage_id"`
	Stage         string            `json:"stage"`
	AgentID       string            `json:"agent_id"`
	AttemptNo     int               `json:"attempt_no"`
	Trigger       string            `json:"trigger"`
	ExecutionMode string            `json:"execution_mode"`
	FencingToken  int64             `json:"fencing_token"`
	InputRef      ArtifactRef       `json:"input_ref"`
	Deadline      time.Time         `json:"deadline"`
	AccountRef    string            `json:"account_ref,omitempty"`
	Extras        map[string]string `json:"extras,omitempty"`
}

// ResultEnvelope is the agent-result returned to the Orchestrator.
type ResultEnvelope struct {
	SchemaVersion     string    `json:"schema_version"`
	ExecutionID       string    `json:"execution_id"`
	Stage             string    `json:"stage"`
	AgentID           string    `json:"agent_id"`
	AttemptNo         int       `json:"attempt_no"`
	Trigger           string    `json:"trigger"`
	Outcome           string    `json:"outcome"`
	FailureCategory   string    `json:"failure_category,omitempty"`
	Summary           string    `json:"summary"`
	Blockers          []Blocker `json:"blockers"`
	Warnings          []Blocker `json:"warnings"`
	OutputSchema      string    `json:"output_schema,omitempty"`
	OutputArtifactRef string    `json:"output_artifact_ref,omitempty"`
	OutputSHA256      string    `json:"output_sha256,omitempty"`
	StartedAt         time.Time `json:"started_at"`
	CompletedAt       time.Time `json:"completed_at"`
}

// StageAgent is the fixed-graph adapter contract (§11.2).
type StageAgent interface {
	AgentID() string
	Stage() string
	ToolProfile() string
	Run(ctx context.Context, env ExecutionEnvelope) (ResultEnvelope, error)
}

// MapFindingCategory maps known finding/provider codes to design categories.
func MapFindingCategory(code string) (category, resolvableBy string) {
	switch code {
	case "permission_denied", "credentials_rejected", "invalid_api_key", "identity_link_required":
		return CategoryException, ResolvableEngineer
	case "provider_unavailable", "provider_timeout", "provider_transport_error":
		return CategoryException, ResolvableSystem
	case "deadline_exceeded", "collection_cancelled", "dependency_unavailable":
		return CategoryException, ResolvableOperator
	case "datacenter_unknown", "missing_vlan", "placement_conflict", "storage_location_lookup_failed", "evidence_incomplete":
		return CategoryEvidenceGap, ResolvableEngineer
	case "invalid_inventory":
		return CategoryUnsupported, ResolvableEngineer
	case "inventory_import_invalid", "communication_missing", "overlay_conflict",
		"boot_disk_unknown", "disk_capacity_unknown", "network_evidence_missing":
		return CategoryMissingInfo, ResolvableOperator
	case "os_unsupported":
		return CategoryUnsupported, ResolvableEngineer
	default:
		if code == "" {
			return CategoryException, ResolvableEngineer
		}
		return CategoryEvidenceGap, ResolvableEngineer
	}
}
