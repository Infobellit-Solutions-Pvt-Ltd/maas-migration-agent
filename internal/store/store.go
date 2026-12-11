package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Sentinel errors.
var (
	ErrNotFound            = errors.New("not found")
	ErrConflict            = errors.New("conflict")
	ErrStageVersionMismatch = errors.New("stage_version_mismatch")
	ErrTenantFrozen        = errors.New("tenant_frozen")
	ErrForbidden           = errors.New("forbidden")
	ErrInvalid             = errors.New("invalid")
)

// Store is the orchestration persistence API used by Gateway and Orchestrator.
type Store interface {
	CreateTenant(ctx context.Context, t Tenant) error
	GetTenant(ctx context.Context, id string) (Tenant, error)
	FreezeTenant(ctx context.Context, id string) error

	CreateUser(ctx context.Context, u User) error
	CreateMembership(ctx context.Context, m Membership) error
	RoleFor(ctx context.Context, tenantID, userID string) (string, error)
	HasRole(ctx context.Context, tenantID, userID string, roles ...string) bool

	CreateProject(ctx context.Context, p Project, vms []ProjectVM, stages []Stage) error
	GetProject(ctx context.Context, tenantID, projectID string) (Project, error)
	UpdateProjectStatus(ctx context.Context, tenantID, projectID, status string) error
	ListProjectVMs(ctx context.Context, tenantID, projectID string) ([]ProjectVM, error)

	GetStage(ctx context.Context, tenantID, projectID, stageType string) (Stage, error)
	UpdateStage(ctx context.Context, tenantID string, stage Stage, expectedVersion int) error

	NextAttemptNo(ctx context.Context, stageID string) (int, error)
	CreateExecution(ctx context.Context, e AgentExecution) error
	UpdateExecution(ctx context.Context, e AgentExecution) error
	GetExecution(ctx context.Context, tenantID, executionID string) (AgentExecution, error)
	ListExecutions(ctx context.Context, tenantID, stageID string) ([]AgentExecution, error)

	NextArtifactVersion(ctx context.Context, projectID, kind string) (int, error)
	CreateArtifact(ctx context.Context, a Artifact) error
	GetArtifact(ctx context.Context, tenantID, artifactID string) (Artifact, error)
	GetArtifactByKindVersion(ctx context.Context, tenantID, projectID, kind string, version int) (Artifact, error)
	ListArtifacts(ctx context.Context, tenantID, projectID, kind string) ([]Artifact, error)

	CreateHandoff(ctx context.Context, h Handoff) error
	SupersedeHandoffsFrom(ctx context.Context, tenantID, projectID, fromStage string) error
	ListHandoffs(ctx context.Context, tenantID, projectID string) ([]Handoff, error)

	CreateApproval(ctx context.Context, a Approval) error
	GetApproval(ctx context.Context, tenantID, approvalID string) (Approval, error)

	CreateValidation(ctx context.Context, v StageValidation) error
	LatestValidation(ctx context.Context, tenantID, stageID string) (StageValidation, error)
	GetValidationByExecution(ctx context.Context, tenantID, executionID string) (StageValidation, error)

	CreateDecision(ctx context.Context, d StageDecision) error
	ListDecisions(ctx context.Context, tenantID, projectID, status string) ([]StageDecision, error)
	GetDecision(ctx context.Context, tenantID, decisionID string) (StageDecision, error)
	UpdateDecision(ctx context.Context, d StageDecision) error

	CreateToolInvocation(ctx context.Context, t ToolInvocation) error
	ListToolInvocations(ctx context.Context, tenantID, projectID, executionID string) ([]ToolInvocation, error)

	AppendAudit(ctx context.Context, e AuditEvent) error
	ListAudit(ctx context.Context, tenantID, projectID string) ([]AuditEvent, error)

	CreateEscalation(ctx context.Context, e EngineeringEscalation) error
	GetEscalation(ctx context.Context, tenantID, escalationID string) (EngineeringEscalation, error)
	ListEscalations(ctx context.Context, tenantID, projectID string) ([]EngineeringEscalation, error)
	UpdateEscalation(ctx context.Context, e EngineeringEscalation) error

	CreateTask(ctx context.Context, t Task) error
	UpdateTask(ctx context.Context, t Task) error
	GetTaskByStage(ctx context.Context, tenantID, projectID, stageID string) (Task, error)
	ListExpiredLeases(ctx context.Context, now time.Time) ([]Task, error)

	// EnsureNotFrozen rejects mutating work when the tenant is frozen.
	EnsureNotFrozen(ctx context.Context, tenantID string) error
}

// SourceScope is the JSON shape of projects.source_scope.
type SourceScope struct {
	SourceVMIDs []string `json:"source_vm_ids"`
	AccountRef  string   `json:"account_ref,omitempty"`
	AccountID   int64    `json:"account_id,omitempty"`
}

// MarshalScope encodes source scope.
func MarshalScope(s SourceScope) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}
