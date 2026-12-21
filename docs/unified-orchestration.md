# Unified orchestration

`cmd/orchestrator` is the primary backend for the frontend. It serves the Main Orchestrator API and the agent-stage API from one process.

## Architecture

```text
Frontend Console (JWT)
        |
        v
cmd/orchestrator :8090
        |
        +-- Main Orchestrator lifecycle, Migration Execution, reports
        |
        +-- Agent-stage API reused in-process from internal/api and internal/agentsorch
                |
                +-- Discovery, Source Design, Profile Mapping, Target Design
        |
        v
PostgreSQL database from MAAS_DATABASE_URL
        |
        v
notification_outbox -> notification worker -> Teams Workflows
```

`cmd/orchestration-api` remains on `:8080` as a compatibility entry point. It starts the same unified handler, uses `MAAS_DATABASE_URL`, and requires JWT authentication. It no longer opens the legacy `DATABASE_URL` database or starts a separate Agents API runtime.

## Agent mode

The Main Orchestrator registers the real stage agents unless `MAAS_AGENT_MODE=fixture`. Fixture mode is for development and tests. Real-agent startup initializes the Classic client, the IBM Cloud client, the Discovery analyzer, and the `IBM_API_KEY` resolver.

Agent-stage HTTP operations for Discovery through Target Design use the existing agent workflow implementation in-process, so inventory import, input editing, diagrams, decisions, and approvals keep their previous behavior. Those operations write the shared tables in the Main Orchestrator database.

The native Main Orchestrator routes for stage start, retry, and approval remain available to existing orchestrator clients. They can still change the same stage rows. Callers of Discovery through Target Design should use the agent-stage routes (`/run`, `/rerun`, and the console approval contract) so those stages follow one workflow implementation.

## Authentication

The frontend sends `Authorization: Bearer <token>` and `X-MaaS-API: console`. `POST /v1/tenants` creates the local tenant and returns a JWT. The server derives tenant and user identity from the token. Tenant and user headers supplied by a client do not select the identity.

## Database

Migration `007_unified_agent_workflow` is additive. It adds the columns and tables required by the agent workflow to the Main Orchestrator database and aligns columns that previously used different names.

The legacy Agents API database selected by `DATABASE_URL` is not changed or deleted. Existing projects in that database are not copied automatically. A data migration from that database needs a separate review because project identity, tenant constraints, and column types differ.

## Notifications

Database triggers on stage and escalation transitions insert outbox rows in the same transaction as the state change. The existing notification worker delivers those rows. Idempotency keys match the keys used by the existing orchestrator notification hooks, so the same event is not stored twice.

Events covered by these transitions:

- `STAGE_EXECUTION_FAILED`
- `VALIDATION_FAILED`
- `GUIDED_APPROVAL_REQUIRED`
- `ENGINEER_DECISION_REQUIRED`, with associated `ENGINEER_HANDOFF_CREATED`
- `MANUAL_INTERVENTION_REQUIRED`

`STAGE_EXECUTION_STUCK` remains produced by the notification worker's stuck scan.

`notification_settings` records whether notifications are enabled, the console base URL, and the event filter from the process environment at startup.

A Discovery execution that ends as `FAILED` while its stage moves to `AWAITING_INPUT` does not change the stage to `FAILED`, so the stage trigger does not enqueue `STAGE_EXECUTION_FAILED` for that case. The frontend shows the failed execution and its open decision.

## Known limitations

- Discovery through Target Design requests from the console are handled by the existing agent workflow code, `internal/agentsorch`, running inside the Main Orchestrator process. That code still applies its own lifecycle transitions to the shared stage and execution tables. Native Main Orchestrator routes such as `/stages/{stage}/start`, `/retry`, and approval without the console header can change those same rows. Lifecycle ownership is shared by two implementations on one database.
- The legacy database `maas`, selected by `DATABASE_URL`, still contains its existing projects. Those projects have not been copied into the Main Orchestrator database.
- Migration `007_unified_agent_workflow` is applied when the Main Orchestrator starts against its database. It had been applied to the verification database `maas_unified_verify` during testing.
- `POST /v1/tenants` is unauthenticated on the loopback listener and issues a local JWT with operator, approver, engineer, and tenant administrator roles. `POST /v1/auth/token` also issues local tokens. This is suitable for local development only.
- CORS allows the frontend origins `http://localhost:3000` and `http://127.0.0.1:3000`.
- LIVE Discovery depends on `IBM_API_KEY` and access to the source account. A LIVE run during verification ended with `collection_failed`.

## Endpoint compatibility

| Existing Agents API endpoint | Main Orchestrator endpoint | Status | Frontend |
|---|---|---|---|
| `POST /v1/tenants` | `POST /v1/tenants` | Available; response includes JWT | Uses Main Orchestrator |
| `POST /v1/projects` | `POST /v1/projects` with `X-MaaS-API: console` | Agent project fields accepted | Uses Main Orchestrator |
| `POST .../stages/{stage}/run` | same path | Available | Uses Main Orchestrator |
| `POST .../stages/{stage}/rerun` | same path | Available | Uses Main Orchestrator |
| `GET .../stages/{stage}` | same path | Available | Uses Main Orchestrator |
| `GET .../stages/{stage}/executions` | same path with console header | Agent response shape | Uses Main Orchestrator |
| `GET .../executions/{eid}` and `/result`, `/view`, `/tools` | same paths | Available | Uses Main Orchestrator |
| `POST .../stages/{stage}/approve` | same path with console header | Artifact pin approval | Uses Main Orchestrator |
| `GET .../stages/{stage}/artifacts` | same path | Available | Uses Main Orchestrator |
| `GET .../stages/{stage}/validation` | same path with console header | Agent response shape | Uses Main Orchestrator |
| `PUT .../stages/{stage}/input` | same path | Available | Uses Main Orchestrator |
| `POST .../discovery/import` and `/import-file` | same paths | JSON, XLSX, CSV, and TSV import retained | Uses Main Orchestrator |
| `PUT .../source_design/diagram` and `.../target_design/diagram` | same paths | Available; CORS allows PUT | Uses Main Orchestrator |
| `GET /v1/projects/{id}/decisions` and `POST .../decisions/{id}/answer` | same paths | Available | Uses Main Orchestrator |
| `GET /v1/projects/{id}/handoffs` and `/history` | same paths with console header | Agent response shape | Uses Main Orchestrator |
| Escalation list and decision, and project resume | same paths with console header | Agent response shape | Uses Main Orchestrator |

## Local run

```bash
docker compose up -d postgres
go run ./cmd/orchestrator
cd frontend
bun --bun run dev
```

Open `http://localhost:3000`. The frontend uses `VITE_ORCHESTRATOR_URL=http://127.0.0.1:8090`.

Required environment:

- `MAAS_DATABASE_URL`
- `MAAS_JWT_SECRET`
- `IBM_API_KEY` for LIVE Discovery
- `MAAS_NOTIFY_ENABLED` and `MAAS_TEAMS_WEBHOOK_URL` for Teams delivery

## Deprecation of the compatibility entry point

Stop using `cmd/orchestration-api` after consumers call `cmd/orchestrator` on port 8090. The frontend in this repository now calls port 8090. Remove `cmd/orchestration-api` only after other consumers have been checked. Keep the legacy database until its existing projects have been reviewed for migration.
