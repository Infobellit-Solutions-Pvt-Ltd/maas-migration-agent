package observability

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

var errNonLoopback = errors.New("metrics address must be loopback")

// Metrics holds bounded Prometheus-compatible instrumentation (no external client dep).
type Metrics struct {
	service string

	mu           sync.Mutex
	httpRequests map[string]float64
	httpLatency  map[string]*latencyAgg
	stageTotal   map[string]float64
	stageLatency map[string]*latencyAgg
	escalations  float64
	up           float64
}

type latencyAgg struct {
	count float64
	sum   float64
}

// NewMetrics constructs process metrics.
func NewMetrics(service string) *Metrics {
	if service == "" {
		service = "maas-orchestrator"
	}
	return &Metrics{
		service:      service,
		httpRequests: map[string]float64{},
		httpLatency:  map[string]*latencyAgg{},
		stageTotal:   map[string]float64{},
		stageLatency: map[string]*latencyAgg{},
		up:           1,
	}
}

// Handler returns a Prometheus text exposition handler.
func (m *Metrics) Handler() http.Handler {
	if m == nil {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(m.Expose()))
	})
}

// Expose renders Prometheus text format.
func (m *Metrics) Expose() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "# HELP maas_orchestrator_up 1 while the orchestrator process is running.\n")
	fmt.Fprintf(&b, "# TYPE maas_orchestrator_up gauge\n")
	fmt.Fprintf(&b, "maas_orchestrator_up{service=%q} %g\n", m.service, m.up)

	fmt.Fprintf(&b, "# HELP maas_http_requests_total HTTP requests handled by the orchestrator API.\n")
	fmt.Fprintf(&b, "# TYPE maas_http_requests_total counter\n")
	for _, k := range sortedKeys(m.httpRequests) {
		method, code, _ := split2(k)
		fmt.Fprintf(&b, "maas_http_requests_total{service=%q,method=%q,code=%q} %g\n", m.service, method, code, m.httpRequests[k])
	}

	fmt.Fprintf(&b, "# HELP maas_http_request_duration_seconds HTTP request latency.\n")
	fmt.Fprintf(&b, "# TYPE maas_http_request_duration_seconds summary\n")
	for _, k := range sortedKeysAgg(m.httpLatency) {
		agg := m.httpLatency[k]
		fmt.Fprintf(&b, "maas_http_request_duration_seconds_sum{service=%q,method=%q} %g\n", m.service, k, agg.sum)
		fmt.Fprintf(&b, "maas_http_request_duration_seconds_count{service=%q,method=%q} %g\n", m.service, k, agg.count)
	}

	fmt.Fprintf(&b, "# HELP maas_stage_executions_total Stage execution outcomes.\n")
	fmt.Fprintf(&b, "# TYPE maas_stage_executions_total counter\n")
	for _, k := range sortedKeys(m.stageTotal) {
		stage, status, workflow := split3(k)
		fmt.Fprintf(&b, "maas_stage_executions_total{service=%q,stage=%q,status=%q,workflow_type=%q} %g\n",
			m.service, stage, status, workflow, m.stageTotal[k])
	}

	fmt.Fprintf(&b, "# HELP maas_stage_duration_seconds Stage execution duration.\n")
	fmt.Fprintf(&b, "# TYPE maas_stage_duration_seconds summary\n")
	for _, k := range sortedKeysAgg(m.stageLatency) {
		stage, status, workflow := split3(k)
		agg := m.stageLatency[k]
		fmt.Fprintf(&b, "maas_stage_duration_seconds_sum{service=%q,stage=%q,status=%q,workflow_type=%q} %g\n",
			m.service, stage, status, workflow, agg.sum)
		fmt.Fprintf(&b, "maas_stage_duration_seconds_count{service=%q,stage=%q,status=%q,workflow_type=%q} %g\n",
			m.service, stage, status, workflow, agg.count)
	}

	fmt.Fprintf(&b, "# HELP maas_escalations_opened_total Engineering escalations opened.\n")
	fmt.Fprintf(&b, "# TYPE maas_escalations_opened_total counter\n")
	fmt.Fprintf(&b, "maas_escalations_opened_total{service=%q} %g\n", m.service, m.escalations)
	return b.String()
}

// ObserveHTTP records one API request.
func (m *Metrics) ObserveHTTP(service, method, code string, d time.Duration) {
	if m == nil {
		return
	}
	_ = service
	m.mu.Lock()
	defer m.mu.Unlock()
	key := method + "|" + code
	m.httpRequests[key]++
	agg := m.httpLatency[method]
	if agg == nil {
		agg = &latencyAgg{}
		m.httpLatency[method] = agg
	}
	agg.count++
	agg.sum += d.Seconds()
}

// ObserveStage records one stage execution.
func (m *Metrics) ObserveStage(service, stage, status, workflowType string, d time.Duration) {
	if m == nil {
		return
	}
	_ = service
	if workflowType == "" {
		workflowType = "STAGE"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := stage + "|" + status + "|" + workflowType
	m.stageTotal[key]++
	agg := m.stageLatency[key]
	if agg == nil {
		agg = &latencyAgg{}
		m.stageLatency[key] = agg
	}
	agg.count++
	agg.sum += d.Seconds()
}

// EscalationOpened increments the escalation counter.
func (m *Metrics) EscalationOpened() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.escalations++
	m.mu.Unlock()
}

// ServeMetrics starts a loopback-only metrics HTTP server.
func ServeMetrics(addr string, h http.Handler) (shutdown func(context.Context) error, err error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return nil, errNonLoopback
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", h)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return srv.Shutdown, nil
}

func sortedKeys(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedKeysAgg(m map[string]*latencyAgg) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func split2(k string) (a, b string, ok bool) {
	parts := strings.SplitN(k, "|", 2)
	if len(parts) != 2 {
		return k, "", false
	}
	return parts[0], parts[1], true
}

func split3(k string) (a, b, c string) {
	parts := strings.SplitN(k, "|", 3)
	if len(parts) != 3 {
		return k, "", ""
	}
	return parts[0], parts[1], parts[2]
}
