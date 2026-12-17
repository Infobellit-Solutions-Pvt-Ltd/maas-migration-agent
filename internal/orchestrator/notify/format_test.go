package notify

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestFormatAdaptiveCardAndSanitize(t *testing.T) {
	p := BuildPayload(Event{
		Type:             EventEngineerDecisionRequired,
		AssociatedEvents: []string{AssociatedEngineerHandoffCreated},
		TenantID:         "t1",
		ProjectID:        "p1",
		ProjectName:      "demo",
		Stage:            "DISCOVERY",
		ExecutionID:      "e1",
		EscalationID:     "esc1",
		HandoffArtifactID: "h1",
		Description:      "unsupported change",
		ErrorSummary:     "bearer token should redact",
		OccurredAt:       time.Now().UTC(),
	}, "http://127.0.0.1:3000")
	if p.ErrorSummary != "[redacted]" {
		t.Fatalf("expected redacted summary, got %q", p.ErrorSummary)
	}
	raw, err := FormatAdaptiveCard(p)
	if err != nil {
		t.Fatal(err)
	}
	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if envelope["type"] != "message" {
		t.Fatalf("type=%v", envelope["type"])
	}
	if !strings.Contains(string(raw), "ENGINEER_DECISION_REQUIRED") {
		t.Fatal("missing primary event")
	}
	if !strings.Contains(string(raw), AssociatedEngineerHandoffCreated) {
		t.Fatal("missing associated handoff")
	}
}

func TestIdempotencyKeys(t *testing.T) {
	e := Event{TenantID: "t", Type: EventStageExecutionFailed, ExecutionID: "e1"}
	if got := IdempotencyKey(ProviderTeamsWorkflows, e); !strings.Contains(got, "STAGE_EXECUTION_FAILED:e1") {
		t.Fatalf("got %s", got)
	}
	e = Event{TenantID: "t", Type: EventEngineerDecisionRequired, EscalationID: "esc"}
	if got := IdempotencyKey(ProviderTeamsWorkflows, e); !strings.HasSuffix(got, "OPEN") {
		t.Fatalf("got %s", got)
	}
}
