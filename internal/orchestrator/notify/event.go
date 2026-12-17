// Package notify provides provider-independent notification enqueue and delivery
// for the Orchestration Layer (Teams Workflows webhook in v1).
package notify

import (
	"encoding/json"
	"fmt"
	"time"
)

// Primary event types stored in notification_outbox.event_type.
const (
	EventStageExecutionFailed       EventType = "STAGE_EXECUTION_FAILED"
	EventValidationFailed           EventType = "VALIDATION_FAILED"
	EventGuidedApprovalRequired     EventType = "GUIDED_APPROVAL_REQUIRED"
	EventEngineerDecisionRequired   EventType = "ENGINEER_DECISION_REQUIRED"
	EventManualInterventionRequired EventType = "MANUAL_INTERVENTION_REQUIRED"
	EventStageExecutionStuck        EventType = "STAGE_EXECUTION_STUCK"
)

// AssociatedEngineerHandoffCreated is payload metadata only (not a primary event_type).
const AssociatedEngineerHandoffCreated = "ENGINEER_HANDOFF_CREATED"

// ProviderTeamsWorkflows is the v1 delivery provider name.
const ProviderTeamsWorkflows = "TEAMS_WORKFLOWS"

// Outbox delivery statuses.
const (
	StatusPending    = "PENDING"
	StatusInProgress = "IN_PROGRESS"
	StatusRetryWait  = "RETRY_WAIT"
	StatusDelivered  = "DELIVERED"
	StatusDeadLetter = "DEAD_LETTER"
)

// Severity levels for Adaptive Cards.
const (
	SeverityHigh     = "high"
	SeverityMedium   = "medium"
	SeverityCritical = "critical"
)

// EventType is a primary notification event_type.
type EventType string

// AllPrimaryEventTypes lists the six primary event types for filters and tests.
func AllPrimaryEventTypes() []EventType {
	return []EventType{
		EventStageExecutionFailed,
		EventValidationFailed,
		EventGuidedApprovalRequired,
		EventEngineerDecisionRequired,
		EventManualInterventionRequired,
		EventStageExecutionStuck,
	}
}

// IsPrimary reports whether t is a known primary event type.
func (t EventType) IsPrimary() bool {
	switch t {
	case EventStageExecutionFailed, EventValidationFailed, EventGuidedApprovalRequired,
		EventEngineerDecisionRequired, EventManualInterventionRequired, EventStageExecutionStuck:
		return true
	default:
		return false
	}
}

// DefaultSeverity returns the plan severity for a primary event.
func DefaultSeverity(t EventType) string {
	switch t {
	case EventGuidedApprovalRequired:
		return SeverityMedium
	case EventEngineerDecisionRequired:
		return SeverityCritical
	default:
		return SeverityHigh
	}
}

// DefaultRequiredAction returns the engineer/operator action text for cards.
func DefaultRequiredAction(t EventType) string {
	switch t {
	case EventStageExecutionFailed:
		return "Inspect execution; fix inputs; operator Retry"
	case EventValidationFailed:
		return "Fix inputs/artifacts; Retry"
	case EventGuidedApprovalRequired:
		return "Approve pinned artifact in MaaS"
	case EventEngineerDecisionRequired:
		return "Engineer decision required in MaaS"
	case EventManualInterventionRequired:
		return "Provide requested information / intervene in MaaS"
	case EventStageExecutionStuck:
		return "Investigate process; Resume if appropriate"
	default:
		return "Investigate in MaaS"
	}
}

// Payload is the JSONB body stored on the outbox row and used for formatting.
type Payload struct {
	SchemaVersion     string     `json:"schema_version"`
	EventType         EventType  `json:"event_type"`
	AssociatedEvents  []string   `json:"associated_events,omitempty"`
	Severity          string     `json:"severity"`
	TenantID          string     `json:"tenant_id"`
	ProjectID         string     `json:"project_id"`
	ProjectName       string     `json:"project_name,omitempty"`
	Stage             string     `json:"stage,omitempty"`
	ExecutionID       string     `json:"execution_id,omitempty"`
	AttemptNo         int        `json:"attempt_no,omitempty"`
	EscalationID      string     `json:"escalation_id,omitempty"`
	HandoffArtifactID string     `json:"handoff_artifact_id,omitempty"`
	Description       string     `json:"description,omitempty"`
	ErrorSummary      string     `json:"error_summary,omitempty"`
	RequiredAction    string     `json:"required_action,omitempty"`
	InvestigationURL  string     `json:"investigation_url,omitempty"`
	OccurredAt        time.Time  `json:"occurred_at"`
}

const payloadSchema = "maas-notification.v1"

// Event is the domain input for Enqueue.
type Event struct {
	Type              EventType
	AssociatedEvents  []string
	Severity          string
	TenantID          string
	ProjectID         string
	ProjectName       string
	Stage             string
	ExecutionID       string
	AttemptNo         int
	EscalationID      string
	HandoffArtifactID string
	Description       string
	ErrorSummary      string
	RequiredAction    string
	OccurredAt        time.Time
}

// IdempotencyKey builds the stable unique key for an event.
func IdempotencyKey(provider string, e Event) string {
	if provider == "" {
		provider = ProviderTeamsWorkflows
	}
	switch e.Type {
	case EventEngineerDecisionRequired:
		return fmt.Sprintf("%s:%s:%s:%s:OPEN", e.TenantID, provider, e.Type, e.EscalationID)
	case EventManualInterventionRequired:
		return fmt.Sprintf("%s:%s:%s:%s:NEEDS_INFORMATION", e.TenantID, provider, e.Type, e.EscalationID)
	default:
		return fmt.Sprintf("%s:%s:%s:%s", e.TenantID, provider, e.Type, e.ExecutionID)
	}
}

// BuildPayload constructs a sanitized payload for persistence.
func BuildPayload(e Event, consoleBaseURL string) Payload {
	sev := e.Severity
	if sev == "" {
		sev = DefaultSeverity(e.Type)
	}
	action := e.RequiredAction
	if action == "" {
		action = DefaultRequiredAction(e.Type)
	}
	occurred := e.OccurredAt
	if occurred.IsZero() {
		occurred = time.Now().UTC()
	}
	url := ""
	if consoleBaseURL != "" && e.ProjectID != "" {
		url = consoleBaseURL + "/?project=" + e.ProjectID
	}
	return Payload{
		SchemaVersion:     payloadSchema,
		EventType:         e.Type,
		AssociatedEvents:  append([]string(nil), e.AssociatedEvents...),
		Severity:          sev,
		TenantID:          e.TenantID,
		ProjectID:         e.ProjectID,
		ProjectName:       e.ProjectName,
		Stage:             e.Stage,
		ExecutionID:       e.ExecutionID,
		AttemptNo:         e.AttemptNo,
		EscalationID:      e.EscalationID,
		HandoffArtifactID: e.HandoffArtifactID,
		Description:       SanitizeText(e.Description),
		ErrorSummary:      SanitizeText(e.ErrorSummary),
		RequiredAction:    action,
		InvestigationURL:  url,
		OccurredAt:        occurred.UTC(),
	}
}

// MarshalPayload encodes payload as JSONB bytes.
func MarshalPayload(p Payload) (json.RawMessage, error) {
	return json.Marshal(p)
}
