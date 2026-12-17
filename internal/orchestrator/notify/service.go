package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/observability"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// Service enqueues notifications and drives fenced delivery outcomes.
type Service struct {
	store    *store.Store
	cfg      Config
	provider Provider
	metrics  *observability.Metrics
	now      func() time.Time
}

// NewService constructs a notification service.
func NewService(st *store.Store, cfg Config, provider Provider, metrics *observability.Metrics) *Service {
	return &Service{
		store:    st,
		cfg:      cfg,
		provider: provider,
		metrics:  metrics,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// Config returns a copy of the current config.
func (s *Service) Config() Config {
	if s == nil {
		return Config{}
	}
	return s.cfg
}

// SetConfig replaces runtime config (e.g. after env refresh in tests).
func (s *Service) SetConfig(cfg Config) {
	if s != nil {
		s.cfg = cfg
	}
}

// SetProvider replaces the delivery provider.
func (s *Service) SetProvider(p Provider) {
	if s != nil {
		s.provider = p
	}
}

// Enqueue persists a notification inside the caller's transaction store when tx is non-nil.
// Pass the transactional *store.Store from InTx so enqueue commits with business state.
func (s *Service) Enqueue(ctx context.Context, tx *store.Store, e Event) error {
	if s == nil || !s.cfg.Enabled {
		return nil
	}
	if !e.Type.IsPrimary() || !s.cfg.EventAllowed(e.Type) {
		return nil
	}
	st := s.store
	if tx != nil {
		st = tx
	}
	if st == nil {
		return errors.New("notification store is required")
	}
	payload := BuildPayload(e, s.cfg.ConsoleBaseURL)
	raw, err := MarshalPayload(payload)
	if err != nil {
		return err
	}
	if ContainsSecret(raw) {
		return errors.New("notification payload contains secret material")
	}
	key := IdempotencyKey(ProviderTeamsWorkflows, e)
	var stage *string
	if e.Stage != "" {
		stage = &e.Stage
	}
	var execID *string
	if e.ExecutionID != "" {
		execID = &e.ExecutionID
	}
	var escID *string
	if e.EscalationID != "" {
		escID = &e.EscalationID
	}
	inserted, err := st.InsertNotificationOutbox(ctx, store.NotificationOutbox{
		ID:             uuid.NewString(),
		TenantID:       e.TenantID,
		ProjectID:      e.ProjectID,
		StageType:      stage,
		ExecutionID:    execID,
		EscalationID:   escID,
		EventType:      string(e.Type),
		Severity:       payload.Severity,
		Provider:       ProviderTeamsWorkflows,
		IdempotencyKey: key,
		Payload:        raw,
		Status:         StatusPending,
		NextAttemptAt:  s.now(),
	})
	if err != nil {
		return err
	}
	if inserted && s.metrics != nil {
		s.metrics.NotificationEnqueued(string(e.Type))
	}
	observability.Log(ctx, observability.Event{
		Msg: "notification enqueued", Event: "NOTIFY_ENQUEUED",
		TenantID: e.TenantID, ProjectID: e.ProjectID, Stage: e.Stage, ExecutionID: e.ExecutionID,
		Outcome: string(e.Type),
	})
	return nil
}

// WebhookReady mirrors config readiness for metrics/worker gating.
func (s *Service) WebhookReady() bool {
	return s != nil && s.cfg.WebhookReady()
}

// DeliverOne formats and sends one claimed row, then fences the outcome.
func (s *Service) DeliverOne(ctx context.Context, row store.NotificationOutbox) error {
	if s == nil || s.store == nil {
		return errors.New("notification service is not configured")
	}
	if row.LeaseToken == nil || *row.LeaseToken == "" {
		return errors.New("claimed notification missing lease_token")
	}
	token := *row.LeaseToken

	var payload Payload
	if err := json.Unmarshal(row.Payload, &payload); err != nil {
		msg := "invalid notification payload"
		_, _ = s.store.CompleteNotificationOutbox(ctx, row.ID, token, StatusDeadLetter, &msg, nil)
		if s.metrics != nil {
			s.metrics.NotificationDeadLetter()
		}
		return err
	}
	formatted, err := FormatAdaptiveCard(payload)
	if err != nil {
		msg := SanitizeText(err.Error())
		_, _ = s.store.CompleteNotificationOutbox(ctx, row.ID, token, StatusDeadLetter, &msg, nil)
		if s.metrics != nil {
			s.metrics.NotificationDeadLetter()
			s.metrics.NotificationDeliveryFailure("format")
		}
		return err
	}
	if s.provider == nil {
		msg := "notification provider is not configured"
		_, _ = s.store.CompleteNotificationOutbox(ctx, row.ID, token, StatusDeadLetter, &msg, nil)
		return errors.New(msg)
	}

	enqueuedAt := row.CreatedAt
	ack, sendErr := s.provider.Send(ctx, formatted)
	if sendErr == nil {
		ok, cerr := s.store.CompleteNotificationOutbox(ctx, row.ID, token, StatusDelivered, nil, nil)
		if cerr != nil {
			return cerr
		}
		if !ok {
			if s.metrics != nil {
				s.metrics.NotificationStaleLease()
			}
			observability.Log(ctx, observability.Event{Msg: "stale lease on deliver", Event: "NOTIFY_STALE_LEASE", Outcome: row.ID})
			return nil
		}
		if s.metrics != nil {
			s.metrics.NotificationWorkflowAccepted(row.Provider)
			s.metrics.NotificationDeliveryLatency(s.now().Sub(enqueuedAt))
		}
		observability.Log(ctx, observability.Event{
			Msg: "notification workflow accepted", Event: "NOTIFY_WORKFLOW_ACCEPTED",
			TenantID: row.TenantID, ProjectID: row.ProjectID, Outcome: fmt.Sprintf("%d", ack.StatusCode),
		})
		return nil
	}

	class := ClassifyError(sendErr)
	msg := SanitizeText(sendErr.Error())
	if class == DeliveryPermanent || row.AttemptCount >= s.cfg.MaxDeliveryAttempts {
		ok, cerr := s.store.CompleteNotificationOutbox(ctx, row.ID, token, StatusDeadLetter, &msg, nil)
		if cerr != nil {
			return cerr
		}
		if !ok {
			if s.metrics != nil {
				s.metrics.NotificationStaleLease()
			}
			return nil
		}
		if s.metrics != nil {
			s.metrics.NotificationDeadLetter()
			s.metrics.NotificationDeliveryFailure("permanent")
		}
		observability.Log(ctx, observability.Event{Msg: "notification dead letter", Event: "NOTIFY_DEAD_LETTER", Outcome: msg})
		return sendErr
	}

	next := s.cfg.NextBackoff(row.AttemptCount)
	var de *DeliveryError
	if errors.As(sendErr, &de) && de.RetryAfter > 0 {
		next = de.RetryAfter
	}
	nextAt := s.now().Add(next)
	ok, cerr := s.store.CompleteNotificationOutbox(ctx, row.ID, token, StatusRetryWait, &msg, &nextAt)
	if cerr != nil {
		return cerr
	}
	if !ok {
		if s.metrics != nil {
			s.metrics.NotificationStaleLease()
		}
		return nil
	}
	if s.metrics != nil {
		s.metrics.NotificationDeliveryFailure("transient")
	}
	observability.Log(ctx, observability.Event{Msg: "notification retry scheduled", Event: "NOTIFY_RETRY", Outcome: msg})
	return sendErr
}
