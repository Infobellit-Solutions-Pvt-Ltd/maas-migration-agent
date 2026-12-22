package notify

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/observability"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// Worker polls the outbox, reclaims leases, and delivers via a bounded pool.
type Worker struct {
	svc     *Service
	store   *store.Store
	cfg     Config
	metrics *observability.Metrics
	owner   string

	stopCh chan struct{}
	doneCh chan struct{}

	loopOK       atomic.Bool
	lastSuccess  atomic.Int64
	inFlight     atomic.Int64
	retentionEvery time.Duration
	lastRetention  time.Time
}

// NewWorker constructs a notification worker.
func NewWorker(svc *Service, st *store.Store, cfg Config, metrics *observability.Metrics) *Worker {
	owner := cfg.OwnerID
	if owner == "" {
		host, _ := os.Hostname()
		owner = fmt.Sprintf("%s-%d-%s", host, os.Getpid(), uuid.NewString()[:8])
	}
	w := &Worker{
		svc:            svc,
		store:          st,
		cfg:            cfg,
		metrics:        metrics,
		owner:          owner,
		stopCh:         make(chan struct{}),
		doneCh:         make(chan struct{}),
		retentionEvery: time.Hour,
	}
	w.loopOK.Store(false)
	return w
}

// Start runs the poll loop until Stop or ctx cancel.
func (w *Worker) Start(ctx context.Context) {
	if w == nil {
		return
	}
	go w.run(ctx)
}

// Stop signals the worker to exit and waits briefly for the loop to finish.
func (w *Worker) Stop() {
	if w == nil {
		return
	}
	select {
	case <-w.stopCh:
	default:
		close(w.stopCh)
	}
	select {
	case <-w.doneCh:
	case <-time.After(5 * time.Second):
	}
}

func (w *Worker) run(ctx context.Context) {
	defer close(w.doneCh)
	ticker := time.NewTicker(w.cfg.PollInterval)
	defer ticker.Stop()
	w.loopOK.Store(true)
	w.markLoopMetrics()
	for {
		select {
		case <-ctx.Done():
			w.loopOK.Store(false)
			w.markLoopMetrics()
			return
		case <-w.stopCh:
			w.loopOK.Store(false)
			w.markLoopMetrics()
			return
		case <-ticker.C:
			w.tick(ctx)
			w.loopOK.Store(true)
			w.markLoopMetrics()
		}
	}
}

func (w *Worker) markLoopMetrics() {
	if w.metrics == nil {
		return
	}
	w.metrics.SetNotificationWorkerLoopUp(w.loopOK.Load())
	w.metrics.SetNotificationWebhookReady(w.svc != nil && w.svc.WebhookReady())
	w.metrics.SetNotificationLastSuccessUnix(w.lastSuccess.Load())
	w.metrics.SetNotificationPoolInFlight(w.inFlight.Load())
	if counts, err := w.store.CountNotificationOutboxByStatus(context.Background()); err == nil {
		pending := counts[StatusPending] + counts[StatusRetryWait]
		w.metrics.SetNotificationPending(pending)
	}
	if age, ok, err := w.store.OldestPendingNotificationAge(context.Background()); err == nil && ok {
		w.metrics.SetNotificationOldestPendingAge(age)
	} else if err == nil {
		w.metrics.SetNotificationOldestPendingAge(0)
	}
}

// TickOnce exposes one poll iteration for tests.
func (w *Worker) TickOnce(ctx context.Context) {
	w.tick(ctx)
	w.markLoopMetrics()
}

func (w *Worker) tick(ctx context.Context) {
	if w == nil || w.store == nil || w.svc == nil {
		return
	}
	if n, err := w.store.ReclaimExpiredNotificationLeases(ctx); err == nil && n > 0 {
		if w.metrics != nil {
			w.metrics.NotificationExpiredLeases(n)
		}
		observability.Log(ctx, observability.Event{Msg: "notification leases recovered", Event: "NOTIFY_LEASE_RECOVERED", Outcome: fmt.Sprintf("%d", n)})
	}

	w.scanStuck(ctx)

	if time.Since(w.lastRetention) >= w.retentionEvery {
		w.lastRetention = time.Now()
		deliveredAge := time.Duration(w.cfg.RetentionDays) * 24 * time.Hour
		deadAge := time.Duration(w.cfg.DeadLetterRetentionDays) * 24 * time.Hour
		if n, err := w.store.DeleteExpiredNotifications(ctx, deliveredAge, deadAge); err == nil && n > 0 {
			observability.Log(ctx, observability.Event{Msg: "notification retention deleted", Event: "NOTIFY_RETENTION_DELETED", Outcome: fmt.Sprintf("%d", n)})
		}
	}

	if !w.cfg.Enabled {
		return
	}
	if !w.svc.WebhookReady() {
		if w.metrics != nil {
			w.metrics.NotificationConfigError()
		}
		observability.Log(ctx, observability.Event{Msg: "notification delivery paused; webhook not ready", Event: "NOTIFY_CONFIG_PAUSE"})
		return
	}

	claimed, err := w.store.ClaimNotificationOutbox(ctx, w.owner, w.cfg.LeaseDuration(), w.cfg.BatchSize)
	if err != nil || len(claimed) == 0 {
		if err == nil {
			w.lastSuccess.Store(time.Now().Unix())
		}
		return
	}

	sem := make(chan struct{}, w.cfg.DeliveryConcurrency)
	var wg sync.WaitGroup
	for _, row := range claimed {
		row := row
		wg.Add(1)
		sem <- struct{}{}
		w.inFlight.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem; w.inFlight.Add(-1) }()
			_ = w.svc.DeliverOne(ctx, row)
		}()
	}
	wg.Wait()
	w.lastSuccess.Store(time.Now().Unix())
}

func (w *Worker) scanStuck(ctx context.Context) {
	if !w.cfg.Enabled {
		return
	}
	rows, err := w.store.ListRunningExecutionsForStuckScan(ctx)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, row := range rows {
		threshold := w.cfg.StuckThreshold(row.StageType)
		if now.Sub(row.StartedAt) < threshold {
			continue
		}
		ev := Event{
			Type:        EventStageExecutionStuck,
			TenantID:    row.TenantID,
			ProjectID:   row.ProjectID,
			ProjectName: row.ProjectName,
			Stage:       row.StageType,
			ExecutionID: row.ExecutionID,
			AttemptNo:   row.AttemptNo,
			Description: "stage execution exceeded configured stuck threshold",
			ErrorSummary: fmt.Sprintf("RUNNING for more than %s", threshold),
			OccurredAt:  now,
		}
		if err := w.svc.Enqueue(ctx, nil, ev); err == nil {
			observability.Log(ctx, observability.Event{
				Msg: "stuck execution notification", Event: "NOTIFY_STUCK_DETECTED",
				TenantID: row.TenantID, ProjectID: row.ProjectID, Stage: row.StageType, ExecutionID: row.ExecutionID,
			})
		}
	}
}
