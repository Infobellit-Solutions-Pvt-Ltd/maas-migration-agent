package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestLogEmitsCorrelationAndScrubsSecrets(t *testing.T) {
	var buf bytes.Buffer
	SetLogger(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				a.Key = "ts"
			}
			if a.Key == slog.MessageKey {
				a.Key = "msg"
			}
			return a
		},
	})))
	ctx := WithRequestID(context.Background(), "req-1")
	ctx = WithTraceID(ctx, "trace-1")
	Log(ctx, Event{
		Msg: "stage_started", Event: "EXECUTION_STARTED",
		TenantID: "tenant-a", ProjectID: "proj-a", Stage: "DISCOVERY",
		ExecutionID: "exec-1", Attempt: 1, Outcome: "STARTED",
		Extra: map[string]any{"note": "bearer TOKEN"},
	})
	line := buf.String()
	if !strings.Contains(line, `"trace_id":"trace-1"`) || !strings.Contains(line, `"request_id":"req-1"`) {
		t.Fatalf("missing correlation: %s", line)
	}
	if !strings.Contains(line, `"event":"EXECUTION_STARTED"`) {
		t.Fatalf("missing event: %s", line)
	}
	if strings.Contains(strings.ToLower(line), "bearer token") && !strings.Contains(line, "redacted") {
		t.Fatalf("secret not scrubbed: %s", line)
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &obj); err != nil {
		t.Fatal(err)
	}
	if obj["service"] != "maas-orchestrator" {
		t.Fatalf("service = %v", obj["service"])
	}
}

func TestMetricsExposeStageCounters(t *testing.T) {
	m := NewMetrics("maas-orchestrator")
	m.ObserveStage("maas-orchestrator", "DISCOVERY", "COMPLETED", "STAGE", 0)
	out := m.Expose()
	if !strings.Contains(out, "maas_stage_executions_total") || !strings.Contains(out, "DISCOVERY") {
		t.Fatalf("metrics missing stage counter:\n%s", out)
	}
	if !strings.Contains(out, "maas_orchestrator_up") {
		t.Fatal("missing up gauge")
	}
}
