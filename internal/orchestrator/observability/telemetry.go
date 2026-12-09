package observability

import (
	"context"
	"net/http"
	"strconv"
	"time"
)

// Telemetry bundles logging helpers, metrics, and best-effort tracing.
type Telemetry struct {
	Cfg     Config
	Metrics *Metrics
	Tracer  *Tracer
}

// New constructs telemetry from config. Logger must be SetupLogger separately when files are used.
func New(cfg Config) *Telemetry {
	if cfg.ServiceName == "" {
		cfg.ServiceName = "maas-orchestrator"
	}
	return &Telemetry{
		Cfg:     cfg,
		Metrics: NewMetrics(cfg.ServiceName),
		Tracer:  NewTracer(cfg),
	}
}

// Middleware records HTTP access logs and metrics.
func (t *Telemetry) Middleware(next http.Handler) http.Handler {
	if t == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := r.Header.Get("X-Request-Id")
		ctx := WithRequestID(r.Context(), reqID)
		ctx, span := t.Tracer.Start(ctx, "http "+r.Method+" "+r.URL.Path, map[string]string{
			"http.method": r.Method,
			"http.route":  r.URL.Path,
		})
		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r.WithContext(ctx))
		d := time.Since(start)
		code := strconv.Itoa(rw.status)
		t.Metrics.ObserveHTTP(t.Cfg.ServiceName, r.Method, code, d)
		Log(ctx, Event{
			Msg:       "http_request",
			Event:     "HTTP_REQUEST",
			RequestID: reqID,
			TraceID:   TraceIDFrom(ctx),
			Outcome:   code,
			Extra: map[string]any{
				"method":   r.Method,
				"path":     r.URL.Path,
				"duration": d.Seconds(),
			},
		})
		var endErr error
		if rw.status >= 500 {
			endErr = errHTTP
		}
		span.End(endErr)
	})
}

var errHTTP = errString("http error")

type errString string

func (e errString) Error() string { return string(e) }

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// StageStarted logs EXECUTION_STARTED.
func (t *Telemetry) StageStarted(ctx context.Context, tenantID, projectID, stage, executionID, traceID, requestID string, attempt int) {
	if t == nil {
		return
	}
	Log(ctx, Event{
		Msg: "stage_started", Event: "EXECUTION_STARTED",
		TenantID: tenantID, ProjectID: projectID, Stage: stage,
		ExecutionID: executionID, Attempt: attempt, TraceID: traceID, RequestID: requestID,
		Outcome: "STARTED",
	})
}

// StageFinished logs and metrics for a completed stage attempt.
func (t *Telemetry) StageFinished(ctx context.Context, tenantID, projectID, stage, executionID, traceID, requestID, state string, attempt int, d time.Duration) {
	if t == nil {
		return
	}
	Log(ctx, Event{
		Msg: "stage_finished", Event: "EXECUTION_FINISHED",
		TenantID: tenantID, ProjectID: projectID, Stage: stage,
		ExecutionID: executionID, Attempt: attempt, TraceID: traceID, RequestID: requestID,
		Outcome: state,
		Extra:   map[string]any{"duration": d.Seconds()},
	})
	t.Metrics.ObserveStage(t.Cfg.ServiceName, stage, state, "STAGE", d)
}

// ApprovalLogged records a stage approval event.
func (t *Telemetry) ApprovalLogged(ctx context.Context, tenantID, projectID, stage, requestID string) {
	if t == nil {
		return
	}
	Log(ctx, Event{
		Msg: "stage_approved", Event: "STAGE_APPROVED",
		TenantID: tenantID, ProjectID: projectID, Stage: stage,
		RequestID: requestID, Outcome: "GRANTED",
	})
}

// HandoffLogged records handoff creation.
func (t *Telemetry) HandoffLogged(ctx context.Context, tenantID, projectID, fromStage, toStage, requestID string) {
	if t == nil {
		return
	}
	Log(ctx, Event{
		Msg: "handoff_created", Event: "HANDOFF_CREATED",
		TenantID: tenantID, ProjectID: projectID, Stage: fromStage,
		RequestID: requestID, Outcome: "ACTIVE",
		Extra: map[string]any{"to_stage": toStage},
	})
}

// EscalationLogged records an escalation open.
func (t *Telemetry) EscalationLogged(ctx context.Context, tenantID, projectID, stage, requestID string) {
	if t == nil {
		return
	}
	Log(ctx, Event{
		Msg: "escalation_opened", Event: "ESCALATION_OPENED",
		TenantID: tenantID, ProjectID: projectID, Stage: stage,
		RequestID: requestID, Outcome: "OPEN",
	})
	t.Metrics.EscalationOpened()
}
