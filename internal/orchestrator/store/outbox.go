package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// NotificationOutbox is one durable notification delivery row.
type NotificationOutbox struct {
	ID              string
	TenantID        string
	ProjectID       string
	StageType       *string
	ExecutionID     *string
	EscalationID    *string
	EventType       string
	Severity        string
	Provider        string
	IdempotencyKey  string
	Payload         json.RawMessage
	Status          string
	AttemptCount    int
	NextAttemptAt   time.Time
	LeaseOwner      *string
	LeaseToken      *string
	LockedAt        *time.Time
	LeaseUntil      *time.Time
	LastError       *string
	LastAttemptedAt *time.Time
	DeliveredAt     *time.Time
	CreatedAt       time.Time
}

// InsertNotificationOutbox inserts a PENDING row. Duplicate idempotency keys are ignored.
func (s *Store) InsertNotificationOutbox(ctx context.Context, row NotificationOutbox) (inserted bool, err error) {
	if row.ID == "" {
		row.ID = uuid.NewString()
	}
	if row.Provider == "" {
		row.Provider = "TEAMS_WORKFLOWS"
	}
	if row.Status == "" {
		row.Status = "PENDING"
	}
	if row.NextAttemptAt.IsZero() {
		row.NextAttemptAt = time.Now().UTC()
	}
	tag, err := s.q.Exec(ctx, `
		INSERT INTO notification_outbox (
			id, tenant_id, project_id, stage_type, execution_id, escalation_id,
			event_type, severity, provider, idempotency_key, payload, status,
			attempt_count, next_attempt_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,0,$13
		)
		ON CONFLICT (idempotency_key) DO NOTHING`,
		row.ID, row.TenantID, row.ProjectID, row.StageType, row.ExecutionID, row.EscalationID,
		row.EventType, row.Severity, row.Provider, row.IdempotencyKey, row.Payload, row.Status,
		row.NextAttemptAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ClaimNotificationOutbox claims up to limit due rows under a new lease_token each.
func (s *Store) ClaimNotificationOutbox(ctx context.Context, owner string, lease time.Duration, limit int) ([]NotificationOutbox, error) {
	if limit < 1 {
		limit = 1
	}
	if lease <= 0 {
		lease = time.Minute
	}
	var claimed []NotificationOutbox
	err := s.InTx(ctx, func(tx *Store) error {
		rows, err := tx.q.Query(ctx, `
			SELECT id FROM notification_outbox
			WHERE status IN ('PENDING', 'RETRY_WAIT')
			  AND next_attempt_at <= now()
			ORDER BY next_attempt_at, created_at
			FOR UPDATE SKIP LOCKED
			LIMIT $1`, limit)
		if err != nil {
			return err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		now := time.Now().UTC()
		until := now.Add(lease)
		for _, id := range ids {
			token := uuid.NewString()
			tag, err := tx.q.Exec(ctx, `
				UPDATE notification_outbox
				SET status = 'IN_PROGRESS',
				    lease_owner = $2,
				    lease_token = $3::uuid,
				    locked_at = $4,
				    lease_until = $5,
				    attempt_count = attempt_count + 1,
				    last_attempted_at = $4
				WHERE id = $1 AND status IN ('PENDING', 'RETRY_WAIT')`,
				id, owner, token, now, until)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			row, err := tx.getNotificationOutboxByID(ctx, id)
			if err != nil {
				return err
			}
			claimed = append(claimed, row)
		}
		return nil
	})
	return claimed, err
}

// CompleteNotificationOutbox applies a fenced status transition.
func (s *Store) CompleteNotificationOutbox(ctx context.Context, id, leaseToken, status string, lastError *string, nextAttemptAt *time.Time) (bool, error) {
	now := time.Now().UTC()
	var delivered *time.Time
	if status == "DELIVERED" {
		delivered = &now
	}
	tag, err := s.q.Exec(ctx, `
		UPDATE notification_outbox
		SET status = $3,
		    last_error = $4,
		    next_attempt_at = COALESCE($5, next_attempt_at),
		    delivered_at = COALESCE($6, delivered_at),
		    lease_owner = NULL,
		    lease_token = NULL,
		    locked_at = NULL,
		    lease_until = NULL
		WHERE id = $1
		  AND status = 'IN_PROGRESS'
		  AND lease_token = $2::uuid
		  AND lease_until > now()`,
		id, leaseToken, status, lastError, nextAttemptAt, delivered)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ReclaimExpiredNotificationLeases moves expired IN_PROGRESS rows back to RETRY_WAIT/PENDING.
func (s *Store) ReclaimExpiredNotificationLeases(ctx context.Context) (int64, error) {
	tag, err := s.q.Exec(ctx, `
		UPDATE notification_outbox
		SET status = CASE WHEN attempt_count = 0 THEN 'PENDING' ELSE 'RETRY_WAIT' END,
		    next_attempt_at = now(),
		    lease_owner = NULL,
		    lease_token = NULL,
		    locked_at = NULL,
		    lease_until = NULL
		WHERE status = 'IN_PROGRESS'
		  AND lease_until < now()`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// DeleteExpiredNotifications deletes terminal rows past retention.
func (s *Store) DeleteExpiredNotifications(ctx context.Context, deliveredRetention, deadLetterRetention time.Duration) (int64, error) {
	now := time.Now().UTC()
	deliveredBefore := now.Add(-deliveredRetention)
	deadBefore := now.Add(-deadLetterRetention)
	tag, err := s.q.Exec(ctx, `
		DELETE FROM notification_outbox
		WHERE (
		        status = 'DELIVERED'
		        AND delivered_at IS NOT NULL
		        AND delivered_at < $1
		      )
		   OR (
		        status = 'DEAD_LETTER'
		        AND created_at < $2
		      )`,
		deliveredBefore, deadBefore)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// CountNotificationOutboxByStatus returns counts keyed by status.
func (s *Store) CountNotificationOutboxByStatus(ctx context.Context) (map[string]int64, error) {
	rows, err := s.q.Query(ctx, `
		SELECT status, COUNT(*) FROM notification_outbox GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var status string
		var n int64
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		out[status] = n
	}
	return out, rows.Err()
}

// OldestPendingNotificationAge returns age of oldest PENDING/RETRY_WAIT row.
func (s *Store) OldestPendingNotificationAge(ctx context.Context) (time.Duration, bool, error) {
	var created time.Time
	err := s.q.QueryRow(ctx, `
		SELECT created_at FROM notification_outbox
		WHERE status IN ('PENDING', 'RETRY_WAIT')
		ORDER BY created_at
		LIMIT 1`).Scan(&created)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return time.Since(created), true, nil
}

// ListRunningExecutionsForStuckScan returns RUNNING executions with stage and start time.
func (s *Store) ListRunningExecutionsForStuckScan(ctx context.Context) ([]StuckExecution, error) {
	rows, err := s.q.Query(ctx, `
		SELECT e.id, e.tenant_id, e.project_id, st.stage_type, e.attempt_no, e.started_at, p.name
		FROM agent_executions e
		JOIN stages st ON st.id = e.stage_id
		JOIN projects p ON p.id = e.project_id
		WHERE e.state = 'RUNNING' AND e.completed_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StuckExecution
	for rows.Next() {
		var row StuckExecution
		if err := rows.Scan(&row.ExecutionID, &row.TenantID, &row.ProjectID, &row.StageType, &row.AttemptNo, &row.StartedAt, &row.ProjectName); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// StuckExecution is a RUNNING execution candidate for stuck notifications.
type StuckExecution struct {
	ExecutionID string
	TenantID    string
	ProjectID   string
	ProjectName string
	StageType   string
	AttemptNo   int
	StartedAt   time.Time
}

func (s *Store) getNotificationOutboxByID(ctx context.Context, id string) (NotificationOutbox, error) {
	var row NotificationOutbox
	var leaseToken *uuid.UUID
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, stage_type, execution_id, escalation_id,
		       event_type, severity, provider, idempotency_key, payload, status,
		       attempt_count, next_attempt_at, lease_owner, lease_token, locked_at, lease_until,
		       last_error, last_attempted_at, delivered_at, created_at
		FROM notification_outbox WHERE id = $1`, id).Scan(
		&row.ID, &row.TenantID, &row.ProjectID, &row.StageType, &row.ExecutionID, &row.EscalationID,
		&row.EventType, &row.Severity, &row.Provider, &row.IdempotencyKey, &row.Payload, &row.Status,
		&row.AttemptCount, &row.NextAttemptAt, &row.LeaseOwner, &leaseToken, &row.LockedAt, &row.LeaseUntil,
		&row.LastError, &row.LastAttemptedAt, &row.DeliveredAt, &row.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return NotificationOutbox{}, ErrNotFound
	}
	if err != nil {
		return NotificationOutbox{}, err
	}
	if leaseToken != nil {
		tok := leaseToken.String()
		row.LeaseToken = &tok
	}
	return row, nil
}

// GetNotificationOutboxByID loads one outbox row (tests/ops).
func (s *Store) GetNotificationOutboxByID(ctx context.Context, id string) (NotificationOutbox, error) {
	return s.getNotificationOutboxByID(ctx, id)
}

// GetNotificationOutboxByIdempotencyKey loads by idempotency key (tests).
func (s *Store) GetNotificationOutboxByIdempotencyKey(ctx context.Context, key string) (NotificationOutbox, error) {
	var id string
	err := s.q.QueryRow(ctx, `SELECT id FROM notification_outbox WHERE idempotency_key = $1`, key).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return NotificationOutbox{}, ErrNotFound
	}
	if err != nil {
		return NotificationOutbox{}, err
	}
	return s.getNotificationOutboxByID(ctx, id)
}
