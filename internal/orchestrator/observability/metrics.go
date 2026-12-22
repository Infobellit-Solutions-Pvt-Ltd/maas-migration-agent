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

	notifyEnqueued       map[string]float64
	notifyAccepted       map[string]float64
	notifyFail           map[string]float64
	notifyDeadLetter     float64
	notifyPending        float64
	notifyOldestPending  float64
	notifyExpiredLeases  float64
	notifyStaleLease     float64
	notifyConfigErrors   float64
	notifyDeliveryLatency *latencyAgg
	notifyWorkerLoopUp   float64
	notifyWebhookReady   float64
	notifyLastSuccess    float64
	notifyPoolInFlight   float64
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
		service:               service,
		httpRequests:          map[string]float64{},
		httpLatency:           map[string]*latencyAgg{},
		stageTotal:            map[string]float64{},
		stageLatency:          map[string]*latencyAgg{},
		up:                    1,
		notifyEnqueued:        map[string]float64{},
		notifyAccepted:        map[string]float64{},
		notifyFail:            map[string]float64{},
		notifyDeliveryLatency: &latencyAgg{},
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

	fmt.Fprintf(&b, "# HELP maas_orchestrator_process_up 1 while the orchestrator process is running.\n")
	fmt.Fprintf(&b, "# TYPE maas_orchestrator_process_up gauge\n")
	fmt.Fprintf(&b, "maas_orchestrator_process_up{service=%q} %g\n", m.service, m.up)

	fmt.Fprintf(&b, "# HELP maas_notifications_enqueued_total Notifications enqueued by primary event_type.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_enqueued_total counter\n")
	for _, k := range sortedKeys(m.notifyEnqueued) {
		fmt.Fprintf(&b, "maas_notifications_enqueued_total{service=%q,event_type=%q} %g\n", m.service, k, m.notifyEnqueued[k])
	}
	fmt.Fprintf(&b, "# HELP maas_notifications_workflow_accepted_total Workflow HTTP acceptances.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_workflow_accepted_total counter\n")
	for _, k := range sortedKeys(m.notifyAccepted) {
		fmt.Fprintf(&b, "maas_notifications_workflow_accepted_total{service=%q,provider=%q} %g\n", m.service, k, m.notifyAccepted[k])
	}
	fmt.Fprintf(&b, "# HELP maas_notifications_delivery_failures_total Notification delivery failures.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_delivery_failures_total counter\n")
	for _, k := range sortedKeys(m.notifyFail) {
		fmt.Fprintf(&b, "maas_notifications_delivery_failures_total{service=%q,reason=%q} %g\n", m.service, k, m.notifyFail[k])
	}
	fmt.Fprintf(&b, "# HELP maas_notifications_dead_letter_total Permanently failed notifications.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_dead_letter_total counter\n")
	fmt.Fprintf(&b, "maas_notifications_dead_letter_total{service=%q} %g\n", m.service, m.notifyDeadLetter)
	fmt.Fprintf(&b, "# HELP maas_notifications_pending Pending and retry-wait notifications.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_pending gauge\n")
	fmt.Fprintf(&b, "maas_notifications_pending{service=%q} %g\n", m.service, m.notifyPending)
	fmt.Fprintf(&b, "# HELP maas_notifications_oldest_pending_age_seconds Age of oldest pending notification.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_oldest_pending_age_seconds gauge\n")
	fmt.Fprintf(&b, "maas_notifications_oldest_pending_age_seconds{service=%q} %g\n", m.service, m.notifyOldestPending)
	fmt.Fprintf(&b, "# HELP maas_notifications_expired_leases_total Expired lease reclamations.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_expired_leases_total counter\n")
	fmt.Fprintf(&b, "maas_notifications_expired_leases_total{service=%q} %g\n", m.service, m.notifyExpiredLeases)
	fmt.Fprintf(&b, "# HELP maas_notifications_stale_lease_cas_total Fencing rejects on completion.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_stale_lease_cas_total counter\n")
	fmt.Fprintf(&b, "maas_notifications_stale_lease_cas_total{service=%q} %g\n", m.service, m.notifyStaleLease)
	fmt.Fprintf(&b, "# HELP maas_notifications_config_errors_total Webhook config pause observations.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_config_errors_total counter\n")
	fmt.Fprintf(&b, "maas_notifications_config_errors_total{service=%q} %g\n", m.service, m.notifyConfigErrors)
	fmt.Fprintf(&b, "# HELP maas_notifications_worker_loop_up 1 while the notification poll loop is healthy.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_worker_loop_up gauge\n")
	fmt.Fprintf(&b, "maas_notifications_worker_loop_up{service=%q} %g\n", m.service, m.notifyWorkerLoopUp)
	fmt.Fprintf(&b, "# HELP maas_notifications_webhook_config_ready 1 when enabled and webhook URL is valid.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_webhook_config_ready gauge\n")
	fmt.Fprintf(&b, "maas_notifications_webhook_config_ready{service=%q} %g\n", m.service, m.notifyWebhookReady)
	fmt.Fprintf(&b, "# HELP maas_notifications_worker_last_success_unixtime Unix time of last successful delivery tick.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_worker_last_success_unixtime gauge\n")
	fmt.Fprintf(&b, "maas_notifications_worker_last_success_unixtime{service=%q} %g\n", m.service, m.notifyLastSuccess)
	fmt.Fprintf(&b, "# HELP maas_notifications_pool_in_flight In-flight notification deliveries.\n")
	fmt.Fprintf(&b, "# TYPE maas_notifications_pool_in_flight gauge\n")
	fmt.Fprintf(&b, "maas_notifications_pool_in_flight{service=%q} %g\n", m.service, m.notifyPoolInFlight)
	if m.notifyDeliveryLatency != nil {
		fmt.Fprintf(&b, "# HELP maas_notifications_delivery_latency_seconds Enqueue to workflow-accepted latency.\n")
		fmt.Fprintf(&b, "# TYPE maas_notifications_delivery_latency_seconds summary\n")
		fmt.Fprintf(&b, "maas_notifications_delivery_latency_seconds_sum{service=%q} %g\n", m.service, m.notifyDeliveryLatency.sum)
		fmt.Fprintf(&b, "maas_notifications_delivery_latency_seconds_count{service=%q} %g\n", m.service, m.notifyDeliveryLatency.count)
	}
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

// NotificationEnqueued increments enqueue counter for a primary event_type.
func (m *Metrics) NotificationEnqueued(eventType string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyEnqueued[eventType]++
	m.mu.Unlock()
}

// NotificationWorkflowAccepted increments workflow-accepted counter.
func (m *Metrics) NotificationWorkflowAccepted(provider string) {
	if m == nil {
		return
	}
	if provider == "" {
		provider = "TEAMS_WORKFLOWS"
	}
	m.mu.Lock()
	m.notifyAccepted[provider]++
	m.mu.Unlock()
}

// NotificationDeliveryFailure increments failure counter.
func (m *Metrics) NotificationDeliveryFailure(reason string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyFail[reason]++
	m.mu.Unlock()
}

// NotificationDeadLetter increments dead-letter counter.
func (m *Metrics) NotificationDeadLetter() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyDeadLetter++
	m.mu.Unlock()
}

// NotificationExpiredLeases adds reclaimed lease count.
func (m *Metrics) NotificationExpiredLeases(n int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyExpiredLeases += float64(n)
	m.mu.Unlock()
}

// NotificationStaleLease increments fencing reject counter.
func (m *Metrics) NotificationStaleLease() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyStaleLease++
	m.mu.Unlock()
}

// NotificationConfigError increments config-pause observations.
func (m *Metrics) NotificationConfigError() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyConfigErrors++
	m.mu.Unlock()
}

// NotificationDeliveryLatency records enqueue-to-accept latency.
func (m *Metrics) NotificationDeliveryLatency(d time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.notifyDeliveryLatency == nil {
		m.notifyDeliveryLatency = &latencyAgg{}
	}
	m.notifyDeliveryLatency.count++
	m.notifyDeliveryLatency.sum += d.Seconds()
	m.mu.Unlock()
}

// SetNotificationPending sets pending gauge.
func (m *Metrics) SetNotificationPending(n int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyPending = float64(n)
	m.mu.Unlock()
}

// SetNotificationOldestPendingAge sets oldest pending age seconds.
func (m *Metrics) SetNotificationOldestPendingAge(d time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyOldestPending = d.Seconds()
	m.mu.Unlock()
}

// SetNotificationWorkerLoopUp sets loop health gauge.
func (m *Metrics) SetNotificationWorkerLoopUp(up bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if up {
		m.notifyWorkerLoopUp = 1
	} else {
		m.notifyWorkerLoopUp = 0
	}
	m.mu.Unlock()
}

// SetNotificationWebhookReady sets delivery readiness gauge.
func (m *Metrics) SetNotificationWebhookReady(ready bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	if ready {
		m.notifyWebhookReady = 1
	} else {
		m.notifyWebhookReady = 0
	}
	m.mu.Unlock()
}

// SetNotificationLastSuccessUnix sets last success unix timestamp.
func (m *Metrics) SetNotificationLastSuccessUnix(ts int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyLastSuccess = float64(ts)
	m.mu.Unlock()
}

// SetNotificationPoolInFlight sets in-flight pool gauge.
func (m *Metrics) SetNotificationPoolInFlight(n int64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.notifyPoolInFlight = float64(n)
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
