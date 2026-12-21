# Teams Notifications (Orchestration Layer)

Asynchronous Microsoft Teams notifications via Power Automate **Workflows** webhooks for `cmd/orchestrator`.

## Scope

- **In scope:** Orchestration Layer (`cmd/orchestrator` / `internal/orchestrator`)
- **Agent-stage workflow:** lifecycle transitions for Discovery through Target Design enqueue through database triggers in the unified Main Orchestrator database. See [`unified-orchestration.md`](unified-orchestration.md).
- **Out of scope:** interactive Teams buttons, automatic stage-retry exhaustion events

## Architecture

1. Lifecycle transitions enqueue rows into `notification_outbox` inside the same PostgreSQL transaction as the business state change.
2. A background worker claims rows with a unique per-claim `lease_token`, commits, then POSTs Adaptive Cards.
3. Delivery failures never roll back migration/stage state.

## Primary event types

| `event_type` | When |
|---|---|
| `STAGE_EXECUTION_FAILED` | Stage run fails |
| `VALIDATION_FAILED` | Validation rejected (not `UNSUPPORTED`) |
| `GUIDED_APPROVAL_REQUIRED` | Guided mode awaits pin approval |
| `ENGINEER_DECISION_REQUIRED` | Escalation opened (`OPEN`) |
| `MANUAL_INTERVENTION_REQUIRED` | Escalation → `NEEDS_INFORMATION` |
| `STAGE_EXECUTION_STUCK` | `RUNNING` longer than configured threshold |

`ENGINEER_HANDOFF_CREATED` is **associated metadata** on the decision notification (one Teams post).

## Configuration

| Variable | Purpose |
|---|---|
| `MAAS_NOTIFY_ENABLED` | Master switch (default false) |
| `MAAS_TEAMS_WEBHOOK_URL` | HTTPS Workflows webhook (secret) |
| `MAAS_CONSOLE_BASE_URL` | Investigation link prefix |
| `MAAS_TEAMS_HTTP_TIMEOUT` | HTTP timeout |
| `MAAS_NOTIFY_MAX_DELIVERY_ATTEMPTS` | Outbox delivery budget |
| `MAAS_NOTIFY_BATCH_SIZE` / `MAAS_NOTIFY_DELIVERY_CONCURRENCY` | Claim batch + pool |
| `MAAS_NOTIFY_LEASE_DURATION_MIN` | Lease floor; effective lease uses batch/concurrency formula |
| `MAAS_NOTIFY_STUCK_MIN` / `MAAS_NOTIFY_STUCK_AFTER_*` | Stuck thresholds |
| `MAAS_NOTIFY_RETENTION_DAYS` / `MAAS_NOTIFY_DEAD_LETTER_RETENTION_DAYS` | Terminal row deletion |

### Secrets

- **Production / Test / shared Dev:** platform secrets manager injects `MAAS_TEAMS_WEBHOOK_URL` at runtime (same pattern as `MAAS_JWT_SECRET`). Identify the deployment injection convention before enabling outside local mock mode.
- **Local:** `.env` may hold a mock or disposable test-channel URL only. Never commit production webhooks. `.env` is not a production secret store.

### Missing webhook while enabled

Delivery **pauses**. Rows stay `PENDING` / `RETRY_WAIT`. Attempts are not consumed. Delivery resumes when a valid HTTPS URL appears.

## Teams Workflows setup

1. Channel → … → Workflows → webhook template (e.g. Send webhook alerts to a channel).
2. Copy webhook URL into the secrets store for that environment.
3. If the default foreach step fails: Compose body → **Post card in a chat or channel**.
4. v1 auth: **Anyone** (do not send an auth header). Evaluate tenant-restricted OAuth before production.
5. Assign workflow **co-owners**.
6. Validate on a **non-prod** channel that the Adaptive Card is **visible**, not only HTTP 202.

## Reliability notes

- Fencing uses per-claim `lease_token` (not process id alone).
- At-least-once delivery: crash after Teams accepts but before `DELIVERED` can produce a **duplicate** Teams post.
- Stuck detection is **notify-only** and does not change execution state.
- Retention **deletes** terminal rows only (`DELIVERED` / `DEAD_LETTER`), never in-flight rows.

## Dead-letter recovery

```sql
SELECT id, event_type, last_error, created_at
FROM notification_outbox
WHERE status = 'DEAD_LETTER'
ORDER BY created_at;

UPDATE notification_outbox
SET status = 'PENDING',
    attempt_count = 0,
    next_attempt_at = now(),
    last_error = NULL,
    lease_owner = NULL,
    lease_token = NULL,
    locked_at = NULL,
    lease_until = NULL
WHERE id = '<id>';
```

## Local smoke test (WSL)

From the repo root in WSL:

```bash
# Terminal A — orchestrator (loads repo-root .env)
go run ./cmd/orchestrator

# Terminal B
chmod +x scripts/notify-smoke.sh
./scripts/notify-smoke.sh webhook   # Adaptive Card → Teams only
./scripts/notify-smoke.sh guided    # GUIDED Discovery → GUIDED_APPROVAL_REQUIRED
./scripts/notify-smoke.sh outbox    # recent notification_outbox rows (needs psql)
./scripts/notify-smoke.sh           # all of the above
```

Requires `curl` and `python3`. Orchestrator must listen on `http://127.0.0.1:8090`.

## Future: Agents API

When stacks wire, reuse `internal/orchestrator/notify` (or extract to `internal/notify`) and enqueue from `internal/agentsorch` with the same idempotency scheme. Until then, Agents API console stages do not Teams-alert.
