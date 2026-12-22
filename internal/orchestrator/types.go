// Package orchestrator owns two-VM project context, stage execution history,
// and handoffs between the five migration agents.
package orchestrator

import (
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/contract"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/waveplanner"
)

const (
	schemaExecution = "agent-execution.v1"
	schemaResult    = "agent-result.v1"
	schemaHandoff   = "stage-handoff.v1"
	schemaStageOut  = "stage-output.v1"

	modeGuided     = "GUIDED"
	modeAutonomous = "AUTONOMOUS"

	pathClassicToVPC   = "CLASSIC_TO_VPC"
	pathVMwareToHyperV = "VMWARE_TO_HYPERV"

	collectionLive    = "LIVE"
	collectionImport  = "IMPORT"
	collectionFixture = "FIXTURE"

	statusCreated           = "CREATED"
	statusInProgress        = "IN_PROGRESS"
	statusFailed            = "FAILED"
	statusBlockedEscalation = "BLOCKED_ESCALATION"

	stageDiscovery = "DISCOVERY"
	stageSource    = "SOURCE_DESIGN"
	stageMapping   = "PROFILE_MAPPING"
	stageTarget    = "TARGET_DESIGN"
	stageMigration = "MIGRATION_EXECUTION"

	stateNotStarted        = "NOT_STARTED"
	stateReady             = "READY"
	stateRunning           = "RUNNING"
	stateOutputSubmitted   = "OUTPUT_SUBMITTED"
	stateAwaitingApproval  = "AWAITING_APPROVAL"
	stateApproved          = "APPROVED"
	stateCompleted         = "COMPLETED"
	stateValidationFailed  = "VALIDATION_FAILED"
	stateFailed            = "FAILED"
	stateBlockedEscalation = "BLOCKED_ESCALATION"
	schemaEngineerHandoff     = "engineer-handoff.v1"
	schemaEngineerResolution  = "engineer-resolution.v1"
	triggerInitial            = "INITIAL"
	triggerRetry              = "RETRY"
	triggerResume             = "RESUME"

	verdictAccepted    = "ACCEPTED"
	verdictRejected    = "REJECTED"
	verdictUnsupported = "UNSUPPORTED"

	outcomeSucceeded = "SUCCEEDED"
	outcomeFailed    = "FAILED"

	pathDiscovery = "discovery"
	pathSource    = "source_design"
	pathMapping   = "profile_mapping"
	pathTarget    = "target_design"
	pathMigration = "migration_execution"
)

var stageOrder = []string{stageDiscovery, stageSource, stageMapping, stageTarget, stageMigration}

var pathToStage = map[string]string{
	pathDiscovery: stageDiscovery,
	pathSource:    stageSource,
	pathMapping:   stageMapping,
	pathTarget:    stageTarget,
	pathMigration: stageMigration,
}

var stageAgentID = map[string]string{
	stageDiscovery: "discovery-agent",
	stageSource:    "source-design-agent",
	stageMapping:   "profile-mapping-agent",
	stageTarget:    "target-design-agent",
	stageMigration: "migration-execution-agent",
}

var stageProfile = map[string]string{
	stageDiscovery: "discovery-readonly.v1",
	stageSource:    "design-readonly.v1",
	stageMapping:   "design-readonly.v1",
	stageTarget:    "design-readonly.v1",
	stageMigration: "migration-prepare.v1",
}

var stageOutputSchema = map[string]string{
	stageDiscovery: "discovery-output.v1",
	stageSource:    "source-design-output.v1",
	stageMapping:   "profile-mapping-output.v1",
	stageTarget:    "target-design-output.v1",
	stageMigration: "migration-execution-output.v1",
}

var stageOutputKind = map[string]string{
	stageDiscovery: "discovery-output",
	stageSource:    "source-design-output",
	stageMapping:   "profile-mapping-output",
	stageTarget:    "target-design-output",
	stageMigration: "migration-execution-output",
}

var stageInputKind = map[string]string{
	stageDiscovery: "discovery-input",
	stageSource:    "source-design-input",
	stageMapping:   "profile-mapping-input",
	stageTarget:    "target-design-input",
	stageMigration: "migration-execution-input",
}

var stageInputSchema = map[string]string{
	stageDiscovery: "discovery-input.v1",
	stageSource:    "source-design-input.v1",
	stageMapping:   "profile-mapping-input.v1",
	stageTarget:    "target-design-input.v1",
	stageMigration: "migration-execution-input.v1",
}

var stageUpstream = map[string][]string{
	stageDiscovery: {},
	stageSource:    {stageDiscovery},
	stageMapping:   {stageSource},
	stageTarget:    {stageDiscovery, stageSource, stageMapping},
	stageMigration: {stageTarget},
}

var stageConsumers = map[string][]string{
	stageDiscovery: {stageSource, stageTarget},
	stageSource:    {stageMapping, stageTarget},
	stageMapping:   {stageTarget},
	stageTarget:    {stageMigration},
}

var nextStage = map[string]string{
	stageDiscovery: stageSource,
	stageSource:    stageMapping,
	stageMapping:   stageTarget,
	stageTarget:    stageMigration,
}

// StageAgent is the in-process contract between the Orchestrator and one stage agent.
type StageAgent = contract.StageAgent

// ExecutionEnvelope is agent-execution.v1.
type ExecutionEnvelope = contract.ExecutionEnvelope

// ResultEnvelope is agent-result.v1.
type ResultEnvelope = contract.ResultEnvelope

// Actor is the Orchestrator auth context. HTTP identity comes from the operator JWT.
type Actor struct {
	TenantID string
	UserID   string
	Roles    []string
}

// EscalationView is one engineering escalation.
type EscalationView struct {
	ID                      string          `json:"id"`
	ProjectID               string          `json:"project_id"`
	SourceStage             string          `json:"source_stage"`
	AffectedResourceIDs     json.RawMessage `json:"affected_resource_ids"`
	Category                string          `json:"category"`
	Description             string          `json:"description"`
	Reason                  string          `json:"reason"`
	EvidenceRefs            json.RawMessage `json:"evidence_refs"`
	ProposedResolution      *string         `json:"proposed_resolution,omitempty"`
	AssignedEngineeringRole string          `json:"assigned_engineering_role"`
	Status                  string          `json:"status"`
	EngineerDecision        *string         `json:"engineer_decision,omitempty"`
}

// EscalationDecisionRequest is POST .../escalations/{id}/decision.
type EscalationDecisionRequest struct {
	Decision   string `json:"decision"`
	Resolution string `json:"resolution,omitempty"`
}

// CreateProjectTarget is path-specific target metadata on POST /v1/projects.
type CreateProjectTarget struct {
	Region             string `json:"region,omitempty"`
	Zone               string `json:"zone,omitempty"`
	HyperVInventoryRef string `json:"hyperv_inventory_ref,omitempty"`
}

// CreateProjectRequest is POST /v1/projects.
type CreateProjectRequest struct {
	Name           string               `json:"name"`
	ExecutionMode  string               `json:"execution_mode"`
	MigrationPath  string               `json:"migration_path,omitempty"`
	CollectionMode string               `json:"collection_mode,omitempty"`
	SourceVMIDs    []string             `json:"source_vm_ids,omitempty"`
	TargetRegion   string               `json:"target_region,omitempty"`
	TargetZone     string               `json:"target_zone,omitempty"`
	Target         *CreateProjectTarget `json:"target,omitempty"`
}

// SelectVMsRequest is POST /v1/projects/{id}/vms/select.
type SelectVMsRequest struct {
	SourceVMIDs      []string                      `json:"source_vm_ids"`
	Priority         map[string]int                `json:"priority,omitempty"`
	MigrationWindows []waveplanner.MigrationWindow `json:"migration_windows,omitempty"`
}

// VMView is one project VM in API responses.
type VMView struct {
	ID                    string  `json:"id"`
	SourceVMID            string  `json:"source_vm_id"`
	WaveID                string  `json:"wave_id,omitempty"`
	TargetVSIID           *string `json:"target_vsi_id,omitempty"`
	TargetHyperVVMID      string  `json:"target_hyperv_vm_id,omitempty"`
	State                 string  `json:"state"`
	MigrationStatus       string  `json:"migration_status,omitempty"`
	MonitoringStatus      string  `json:"monitoring_status,omitempty"`
	Readiness             string  `json:"readiness,omitempty"`
	RsyncWorkloadID       string  `json:"rsync_workload_id,omitempty"`
	RsyncStage            string  `json:"rsync_stage,omitempty"`
	RsyncCutoverConfirmed bool    `json:"rsync_cutover_confirmed,omitempty"`
	LastDiagnosisRef      string  `json:"last_diagnosis_ref,omitempty"`
	ReadinessReportRef    string  `json:"readiness_report_ref,omitempty"`
	RecoveryOutcomeRef    string  `json:"recovery_outcome_ref,omitempty"`
}

// ProjectView is GET /v1/projects/{id} and the create response.
type ProjectView struct {
	ID                 string   `json:"id"`
	TenantID           string   `json:"tenant_id"`
	Name               string   `json:"name,omitempty"`
	Status             string   `json:"status"`
	ExecutionMode      string   `json:"execution_mode"`
	MigrationPath      string   `json:"migration_path,omitempty"`
	CollectionMode     string   `json:"collection_mode,omitempty"`
	Concurrency        int      `json:"concurrency,omitempty"`
	ApprovedWavePlanID string   `json:"approved_wave_plan_id,omitempty"`
	ProjectVersion     int      `json:"project_version"`
	CurrentStage       string   `json:"current_stage,omitempty"`
	VMs                []VMView `json:"vms"`
}

// StageView is one stage in GET /v1/projects/{id}/stages.
type StageView struct {
	Stage                    string  `json:"stage"`
	State                    string  `json:"state"`
	StateVersion             int     `json:"state_version"`
	CurrentExecutionID       *string `json:"current_execution_id"`
	AcceptedOutputArtifactID *string `json:"accepted_output_artifact_id"`
}

// ExecutionView is one execution history row.
type ExecutionView struct {
	ID                    string          `json:"execution_id"`
	Stage                 string          `json:"stage"`
	AgentID               string          `json:"agent_id"`
	AttemptNo             int             `json:"attempt_no"`
	Trigger               string          `json:"trigger"`
	State                 string          `json:"state"`
	Outcome               *string         `json:"outcome"`
	ValidationVerdict     *string         `json:"validation_verdict"`
	OutputArtifactID      *string         `json:"output_artifact_id"`
	OutputArtifactVersion *int            `json:"output_artifact_version,omitempty"`
	OutputSHA256          *string         `json:"output_sha256"`
	OutputSchema          *string         `json:"output_schema"`
	Summary               *string         `json:"summary"`
	StartedAt             time.Time       `json:"started_at"`
	CompletedAt           *time.Time      `json:"completed_at"`
	StageOutput           json.RawMessage `json:"stage_output,omitempty"`
}

// HandoffView is stage-handoff.v1 plus status.
type HandoffView struct {
	SchemaVersion          string    `json:"schema_version"`
	HandoffID              string    `json:"handoff_id"`
	ProjectID              string    `json:"project_id"`
	FromStage              string    `json:"from_stage"`
	ToStage                string    `json:"to_stage"`
	SourceExecutionID      string    `json:"source_execution_id"`
	SourceOutputArtifactID string    `json:"source_output_artifact_id"`
	SourceOutputVersion    int       `json:"source_output_version"`
	SourceOutputSHA256     string    `json:"source_output_sha256"`
	ContractSchema         string    `json:"contract_schema"`
	ValidationStatus       string    `json:"validation_status"`
	StageApprovalID        *string   `json:"stage_approval_id"`
	Status                 string    `json:"status"`
	CreatedAt              time.Time `json:"created_at"`
}

// ApproveRequest is POST .../approve.
type ApproveRequest struct {
	ArtifactID      string `json:"artifact_id"`
	ArtifactVersion int    `json:"artifact_version"`
	ArtifactSHA256  string `json:"artifact_sha256"`
}

// HistoryView is GET /v1/projects/{id}/history.
type HistoryView struct {
	Project    ProjectView     `json:"project"`
	Stages     []StageView     `json:"stages"`
	Executions []ExecutionView `json:"executions"`
	Handoffs   []HandoffView   `json:"handoffs"`
	Approvals  []ApprovalView  `json:"approvals"`
	Audit      []AuditView     `json:"audit"`
}

// ApprovalView is one Guided stage or ACTION approval.
type ApprovalView struct {
	ID             string          `json:"id"`
	ApprovalType   string          `json:"approval_type"`
	Stage          string          `json:"stage,omitempty"`
	Action         string          `json:"action,omitempty"`
	ResourceScope  json.RawMessage `json:"resource_scope,omitempty"`
	ArtifactID     string          `json:"artifact_id"`
	PayloadVersion int             `json:"payload_version"`
	PayloadSHA256  string          `json:"payload_sha256"`
	Status         string          `json:"status"`
	CreatedAt      time.Time       `json:"created_at"`
}

// AuditView is one audit event.
type AuditView struct {
	ID        string          `json:"id"`
	Actor     string          `json:"actor"`
	Action    string          `json:"action"`
	Target    *string         `json:"target,omitempty"`
	Decision  *string         `json:"decision,omitempty"`
	Checksums json.RawMessage `json:"checksums,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

// StartResult is returned after a stage start.
type StartResult struct {
	ExecutionID string `json:"execution_id"`
	AttemptNo   int    `json:"attempt_no"`
	Stage       string `json:"stage"`
	State       string `json:"state"`
}

// ResumeRequest is POST /v1/projects/{id}/resume.
type ResumeRequest struct {
	Apply bool `json:"apply"`
}

// ResumeAction is one step in a resume plan.
type ResumeAction struct {
	Stage  string `json:"stage"`
	Action string `json:"action"`
	Detail string `json:"detail,omitempty"`
}

// ResumePlan is returned by Resume (and optionally applied).
type ResumePlan struct {
	ResumeFromStage string         `json:"resume_from_stage,omitempty"`
	Actions         []ResumeAction `json:"actions"`
	Applied         bool           `json:"applied"`
}

// ArtifactAccess is the artifact read/write surface given to contract agents.
type ArtifactAccess = contract.ArtifactAccess
