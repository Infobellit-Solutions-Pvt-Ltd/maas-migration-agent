package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Tracer is a best-effort OTLP/HTTP JSON exporter. Failures never surface to callers.
type Tracer struct {
	enabled  bool
	endpoint string
	service  string
	client   *http.Client
	mu       sync.Mutex
}

// NewTracer builds a tracer. When disabled, Start is a no-op.
func NewTracer(cfg Config) *Tracer {
	return &Tracer{
		enabled:  cfg.TracingEnabled,
		endpoint: strings.TrimRight(cfg.OTLPEndpoint, "/"),
		service:  cfg.ServiceName,
		client:   &http.Client{Timeout: 2 * time.Second},
	}
}

// Span is one in-flight span.
type Span struct {
	tracer    *Tracer
	traceID   string
	spanID    string
	name      string
	start     time.Time
	attrs     map[string]string
}

// Start begins a span. Parent context may carry a trace id.
func (t *Tracer) Start(ctx context.Context, name string, attrs map[string]string) (context.Context, *Span) {
	traceID := TraceIDFrom(ctx)
	if traceID == "" {
		traceID = strings.ReplaceAll(uuid.NewString(), "-", "")
	}
	if len(traceID) > 32 {
		traceID = traceID[:32]
	}
	spanID := strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	ctx = WithTraceID(ctx, traceID)
	sp := &Span{
		tracer:  t,
		traceID: traceID,
		spanID:  spanID,
		name:    name,
		start:   time.Now().UTC(),
		attrs:   attrs,
	}
	return ctx, sp
}

// End exports the span best-effort.
func (s *Span) End(err error) {
	if s == nil || s.tracer == nil || !s.tracer.enabled {
		return
	}
	end := time.Now().UTC()
	statusCode := 1 // OK in OTLP status
	statusMsg := ""
	if err != nil {
		statusCode = 2
		statusMsg = "error"
	}
	attrs := make([]map[string]any, 0, len(s.attrs)+2)
	for k, v := range s.attrs {
		attrs = append(attrs, map[string]any{
			"key": k,
			"value": map[string]any{"stringValue": scrub(v)},
		})
	}
	attrs = append(attrs,
		map[string]any{"key": "service.name", "value": map[string]any{"stringValue": s.tracer.service}},
	)
	payload := map[string]any{
		"resourceSpans": []any{
			map[string]any{
				"resource": map[string]any{
					"attributes": []any{
						map[string]any{"key": "service.name", "value": map[string]any{"stringValue": s.tracer.service}},
					},
				},
				"scopeSpans": []any{
					map[string]any{
						"scope": map[string]any{"name": "maas-orchestrator"},
						"spans": []any{
							map[string]any{
								"traceId":           s.traceID,
								"spanId":            s.spanID,
								"name":              s.name,
								"kind":              1,
								"startTimeUnixNano": uint64(s.start.UnixNano()),
								"endTimeUnixNano":   uint64(end.UnixNano()),
								"attributes":        attrs,
								"status":            map[string]any{"code": statusCode, "message": statusMsg},
							},
						},
					},
				},
			},
		},
	}
	raw, marshalErr := json.Marshal(payload)
	if marshalErr != nil || containsSecret(string(raw)) {
		return
	}
	url := s.tracer.endpoint + "/v1/traces"
	req, reqErr := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if reqErr != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	go func() {
		s.tracer.mu.Lock()
		defer s.tracer.mu.Unlock()
		resp, doErr := s.tracer.client.Do(req)
		if doErr != nil {
			return
		}
		_ = resp.Body.Close()
	}()
}
