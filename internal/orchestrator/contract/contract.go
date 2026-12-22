// Package contract holds the in-process StageAgent envelopes shared by the
// Orchestrator and the five stage agents.
package contract

import (
	"context"
	"encoding/json"
	"time"
)

// StageAgent is the in-process contract between the Orchestrator and one stage agent.
type StageAgent interface {
	AgentID() string
	Stage() string
	ToolProfile() string
	Run(ctx context.Context, env ExecutionEnvelope) (ResultEnvelope, error)
}

// ExecutionEnvelope is agent-execution.v1.
type ExecutionEnvelope struct {
	SchemaVersion      string    `json:"schema_version"`
	ExecutionID        string    `json:"execution_id"`
	ProjectID          string    `json:"project_id"`
	TenantID           string    `json:"tenant_id"`
	MigrationPath      string    `json:"migration_path,omitempty"`
	Stage              string    `json:"stage"`
	AgentID            string    `json:"agent_id"`
	WorkflowType       string    `json:"workflow_type"`
	Attempt            int       `json:"attempt"`
	ExecutionMode      string    `json:"execution_mode"`
	SourceVMIDs        []string  `json:"source_vm_ids,omitempty"`
	InputArtifactRefs  []string  `json:"input_artifact_refs"`
	ContextRef         string    `json:"context_ref"`
	AllowedToolProfile string    `json:"allowed_tool_profile"`
	Deadline           time.Time `json:"deadline"`
	TraceID            string    `json:"trace_id"`
	Trigger            string    `json:"trigger,omitempty"`
	FencingToken       int64     `json:"fencing_token,omitempty"`
}

// ResultEnvelope is agent-result.v1.
type ResultEnvelope struct {
	SchemaVersion     string          `json:"schema_version"`
	ExecutionID       string          `json:"execution_id"`
	AgentID           string          `json:"agent_id"`
	Status            string          `json:"status"`
	OutputSchema      string          `json:"output_schema"`
	OutputArtifactRef string          `json:"output_artifact_ref"`
	OutputSHA256      string          `json:"output_sha256"`
	Summary           string          `json:"summary"`
	Warnings          json.RawMessage `json:"warnings"`
	Blockers          json.RawMessage `json:"blockers"`
	EscalationRefs    []string        `json:"escalation_refs"`
	EvidenceRefs      []string        `json:"evidence_refs"`
	StartedAt         time.Time       `json:"started_at"`
	CompletedAt       time.Time       `json:"completed_at"`
}

// ArtifactAccess is the artifact read/write surface given to contract agents.
type ArtifactAccess interface {
	ReadArtifact(ctx context.Context, tenantID, projectID, artifactID string) (payload []byte, schema string, sha256 string, err error)
	WriteJSONArtifact(ctx context.Context, tenantID, projectID, executionID, kind, schema string, payload []byte) (id string, version int, sha256 string, err error)
}
