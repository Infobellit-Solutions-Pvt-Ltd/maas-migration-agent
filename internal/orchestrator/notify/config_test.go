package notify

import (
	"testing"
	"time"
)

func TestLeaseDurationFormula(t *testing.T) {
	cfg := Config{
		BatchSize:           10,
		DeliveryConcurrency: 4,
		HTTPTimeout:         10 * time.Second,
		ProcessingSlack:     5 * time.Second,
		LeaseDurationMin:    60 * time.Second,
	}
	d := cfg.LeaseDuration()
	if d < 60*time.Second {
		t.Fatalf("lease duration %s below floor", d)
	}
	cfg.BatchSize = 40
	cfg.LeaseDurationMin = 60 * time.Second
	d = cfg.LeaseDuration()
	// ceil(40/4)=10 waves * 15s + 15s = 165s
	if d < 160*time.Second {
		t.Fatalf("expected larger lease for big batch, got %s", d)
	}
}

func TestEventFilterAndWebhookReady(t *testing.T) {
	cfg := ConfigFromEnv(func(k string) string {
		switch k {
		case "MAAS_NOTIFY_ENABLED":
			return "true"
		case "MAAS_TEAMS_WEBHOOK_URL":
			return "https://example.logic.azure.com/workflows/x"
		case "MAAS_NOTIFY_EVENT_FILTER":
			return "STAGE_EXECUTION_FAILED,VALIDATION_FAILED"
		default:
			return ""
		}
	})
	if !cfg.WebhookReady() {
		t.Fatal("expected webhook ready")
	}
	if !cfg.EventAllowed(EventStageExecutionFailed) {
		t.Fatal("expected failure allowed")
	}
	if cfg.EventAllowed(EventGuidedApprovalRequired) {
		t.Fatal("guided should be filtered out")
	}
}

func TestStuckThreshold(t *testing.T) {
	cfg := Config{
		StuckMin: 15 * time.Minute,
		StuckAfter: map[string]time.Duration{
			"DISCOVERY": 30 * time.Minute,
		},
	}
	if got := cfg.StuckThreshold("DISCOVERY"); got != 30*time.Minute {
		t.Fatalf("discovery threshold=%s", got)
	}
	if got := cfg.StuckThreshold("SOURCE_DESIGN"); got != 15*time.Minute {
		t.Fatalf("source threshold=%s", got)
	}
}
