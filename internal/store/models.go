// Package store is the durable orchestration persistence layer.
package store

import (
	"encoding/json"
	"time"
)

// Tenant statuses.
const (
	TenantActive = "ACTIVE"
	TenantFrozen = "FROZEN"
)

// Project statuses.
const (
	ProjectCreated           = "CREATED"
	ProjectInProgress        = "IN_PROGRESS"
	ProjectBlockedEscalation = "BLOCKED_ESCALATION"
	ProjectRecoveryRequired  = "RECOVERY_REQUIRED"
	ProjectCompleted         = "COMPLETED"
	ProjectFailed            = "FAILED"
)

// Stage states.
const (
	StageNotStarted         = "NOT_STARTED"
	StageReady              = "READY"
	StageRunning            = "RUNNING"
	StageOutputSubmitted    = "OUTPUT_SUBMITTED"
	StageValidationFailed   = "VALIDATION_FAILED"
	StageAwaitingApproval   = "AWAITING_APPROVAL"
	StageAwaitingInput      = "AWAITING_INPUT"
	StageApproved           = "APPROVED"
	StageCompleted          = "COMPLETED"
	StageFailed             = "FAILED"
	StageBlockedEscalation  = "BLOCKED_ESCALATION"
	StageRecoveryRequired   = "RECOVERY_REQUIRED"
)

// Execution states.
const (
	ExecPending      = "PENDING"
	ExecRunning      = "RUNNING"
	ExecCompleted    = "COMPLETED"
	ExecFailed       = "FAILED"
	ExecInterrupted  = "INTERRUPTED"
)

// Roles.
const (
	RoleOperator = "Project Operator"
	RoleApprover = "Approver"
	RoleEngineer = "Engineer"
	RoleAdmin    = "Tenant Administrator"
	RoleAuditor  = "Read-only Auditor"
)

// Artifact origins.
const (
	OriginAgent              = "AGENT"
	OriginUserEdit           = "USER_EDIT"
	OriginEngineerResolution = "ENGINEER_RESOLUTION"
	OriginImport             = "IMPORT"
	OriginSystem             = "SYSTEM"
)

// Handoff statuses.
const (
	HandoffActive     = "ACTIVE"
	HandoffSuperseded = "SUPERSEDED"
)

// Decision statuses / kinds.
const (
	DecisionOpen       = "OPEN"
	DecisionAnswered   = "ANSWERED"
	DecisionCancelled  = "CANCELLED"
	DecisionSuperseded = "SUPERSEDED"

	DecisionKindDecision    = "DECISION"
	DecisionKindMissingInfo = "MISSING_INFO"
	DecisionKindException   = "EXCEPTION"
)

// Tenant is a tenancy boundary.
type Tenant struct {
	ID            string
	Status        string
	PolicyVersion string
	CreatedAt     time.Time
}

// User is an identity-provider subject.
type User struct {
	ID        string
	Subject   string
	CreatedAt time.Time
}

// Membership binds a user to a tenant role.
type Membership struct {
	ID       string
	TenantID string
	UserID   string
	Role     string
}

// Project is a two-VM migration project.
type Project struct {
	ID             string
	TenantID       string
	Name           string
	Status         string
	ExecutionMode  string
	ProjectVersion int
	SourceScope    json.RawMessage
	TargetScope    json.RawMessage
	AccountRef     string
	AccountID      int64
	CreatedBy      string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// ProjectVM is one selected Classic VM.
type ProjectVM struct {
	ID             string
	TenantID       string
	ProjectID      string
	SourceVMID     string
	TargetVSIID    string
	LifecycleState string
}

// Stage is one pipeline stage row.
type Stage struct {
	ID                       string
	TenantID                 string
	ProjectID                string
	StageType                string
	State                    string
	StateVersion             int
	CurrentExecutionID       string
	AcceptedOutputArtifactID string
	AcceptedInputArtifactID  string
	LatestInputArtifactID    string
	PauseReason              string
	CreatedAt                time.Time
	UpdatedAt                time.Time
}

// AgentExecution is one attempt.
type AgentExecution struct {
	ID                    string
	TenantID              string
	ProjectID             string
	StageID               string
	AgentID               string
	WorkflowType          string
	AttemptNo             int
	State                 string
	Trigger               string
	Outcome               string
	OutputSchema          string
	Blockers              json.RawMessage
	Warnings              json.RawMessage
	Summary               string
	FailureCategory       string
	ValidationVerdict     string
	InputRefs             json.RawMessage
	OutputArtifactID      string
	OutputSHA256          string
	Error                 json.RawMessage
	SupersedesExecutionID string
	TaskID                string
	FencingToken          int64
	StartedAt             time.Time
	CompletedAt           time.Time
}

// Artifact is an immutable versioned payload.
type Artifact struct {
	ID                   string
	TenantID             string
	ProjectID            string
	Kind                 string
	Version              int
	ContentType          string
	SHA256               string
	SchemaName           string
	PayloadJSON          json.RawMessage
	PayloadBytes         []byte
	Sensitivity          string
	Origin               string
	ParentArtifactID     string
	CreatedByExecutionID string
	CreatedAt            time.Time
}

// Handoff pins a producer→consumer artifact.
type Handoff struct {
	ID                   string
	TenantID             string
	ProjectID            string
	FromStage            string
	ToStage              string
	SourceExecutionID    string
	ArtifactID           string
	Version              int
	SHA256               string
	ContractSchema       string
	ValidationStatus     string
	StageApprovalID      string
	Status               string
	SupersededByHandoffID string
	Selections           json.RawMessage
	CreatedAt            time.Time
}

// Approval is a stage/action/retry grant.
type Approval struct {
	ID             string
	TenantID       string
	ProjectID      string
	ApprovalType   string
	Action         string
	ResourceScope  json.RawMessage
	PayloadVersion int
	PayloadSHA256  string
	ApproverUserID string
	Status         string
	CreatedAt      time.Time
}

// StageValidation is one validation report row.
type StageValidation struct {
	ID               string
	TenantID         string
	ProjectID        string
	StageID          string
	ExecutionID      string
	ArtifactID       string
	ArtifactSHA256   string
	ValidatorVersion string
	PolicyVersion    string
	Verdict          string
	Acceptance       string
	Report           json.RawMessage
	CreatedAt        time.Time
}

// StageDecision pauses a stage for operator/engineer input.
type StageDecision struct {
	ID               string
	TenantID         string
	ProjectID        string
	StageID          string
	ExecutionID      string
	Kind             string
	Code             string
	Prompt           string
	AnswerSchema     json.RawMessage
	ResolvableBy     string
	Status           string
	AnswerArtifactID string
	AnsweredBy       string
	AnsweredAt       *time.Time
	CreatedAt        time.Time
}

// ToolInvocation records one Gateway call.
type ToolInvocation struct {
	ID            string
	TenantID      string
	ProjectID     string
	ExecutionID   string
	AgentID       string
	ToolName      string
	Profile       string
	Status        string
	PayloadSHA256 string
	PayloadRef    string
	ResultRef     string
	ErrorCode     string
	DurationMS    int
	StartedAt     time.Time
}

// AuditEvent is an append-only history row.
type AuditEvent struct {
	ID        string
	TenantID  string
	ProjectID string
	EventType string
	ActorID   string
	Payload   json.RawMessage
	CreatedAt time.Time
}

// Escalation statuses.
const (
	EscalationOpen              = "OPEN"
	EscalationResolved          = "RESOLVED"
	EscalationNeedsInformation  = "NEEDS_INFORMATION"
	EscalationRejected          = "REJECTED"
)

// EngineeringEscalation is an unsupported-case handoff.
type EngineeringEscalation struct {
	ID                     string
	TenantID               string
	ProjectID              string
	SourceStage            string
	AffectedResourceIDs    json.RawMessage
	Category               string
	Description            string
	EvidenceRefs           json.RawMessage
	AssignedEngineeringRole string
	Status                 string
	CreatedAt              time.Time
}

// Task lease states.
const (
	TaskRunning     = "RUNNING"
	TaskCompleted   = "COMPLETED"
	TaskInterrupted = "INTERRUPTED"
)

// Task is a leased stage-run unit for resume/sweeper.
type Task struct {
	ID             string
	TenantID       string
	ProjectID      string
	StageID        string
	State          string
	LeaseOwner     string
	LeaseExpiresAt *time.Time
	FencingToken   int64
	CreatedAt      time.Time
}
