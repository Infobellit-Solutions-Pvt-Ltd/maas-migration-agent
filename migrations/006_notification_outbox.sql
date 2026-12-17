-- Notification outbox for asynchronous Teams Workflows delivery.

CREATE TABLE IF NOT EXISTS notification_outbox (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    project_id UUID NOT NULL REFERENCES projects (id),
    stage_type TEXT,
    execution_id UUID,
    escalation_id UUID,
    event_type TEXT NOT NULL,
    severity TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT 'TEAMS_WORKFLOWS',
    idempotency_key TEXT NOT NULL,
    payload JSONB NOT NULL,
    status TEXT NOT NULL
        CHECK (status IN ('PENDING', 'IN_PROGRESS', 'RETRY_WAIT', 'DELIVERED', 'DEAD_LETTER')),
    attempt_count INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_owner TEXT,
    lease_token UUID,
    locked_at TIMESTAMPTZ,
    lease_until TIMESTAMPTZ,
    last_error TEXT,
    last_attempted_at TIMESTAMPTZ,
    delivered_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (idempotency_key)
);

CREATE INDEX IF NOT EXISTS notification_outbox_due
    ON notification_outbox (status, next_attempt_at)
    WHERE status IN ('PENDING', 'RETRY_WAIT');

CREATE INDEX IF NOT EXISTS notification_outbox_expired_lease
    ON notification_outbox (lease_until)
    WHERE status = 'IN_PROGRESS';

CREATE INDEX IF NOT EXISTS notification_outbox_tenant_project
    ON notification_outbox (tenant_id, project_id);

CREATE INDEX IF NOT EXISTS notification_outbox_retention
    ON notification_outbox (status, created_at);
