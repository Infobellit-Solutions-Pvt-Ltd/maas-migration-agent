# Orchestration Layer — Implementation Overview

How the Orchestration Layer is wired in `maas-migration-agent`: a loopback Go service that owns two-VM project context, runs five stage agents in order, and persists every handoff in PostgreSQL.

## What it owns

| Concern | Implementation |
|---|---|
| Process entry | `cmd/orchestrator` → loopback HTTP (`127.0.0.1:8090`) |
| Public API facade | `orchestration` package (`Runtime`) |
| Core engine | `internal/orchestrator` |
| Stage agents | `internal/orchestrator/agents` (5 agents via `StageAgent` contract) |
| Persistence | `internal/orchestrator/store` + `migrations/001_orchestration.sql` |
| Operator console | `frontend` (JSON against Orchestrator only) |

## High-level architecture

```mermaid
flowchart TB
  UI["Operator Console<br/>frontend/"]
  API["Loopback JSON API<br/>cmd/orchestrator"]
  ORCH["Orchestrator<br/>gates · approve · handoff · escalate"]
  AGENTS["Stage Agents<br/>DISCOVERY → SOURCE_DESIGN → PROFILE_MAPPING<br/>→ TARGET_DESIGN → MIGRATION_EXECUTION"]
  DB[(PostgreSQL<br/>projects · stages · executions<br/>artifacts · approvals · audit)]

  UI -->|JWT + REST| API
  API --> ORCH
  ORCH -->|ExecutionEnvelope| AGENTS
  AGENTS -->|ResultEnvelope + artifacts| ORCH
  ORCH <--> DB
  AGENTS <-->|scoped artifact I/O| DB
```

## Stage pipeline

Fixed order for a two-VM Classic → VPC migration project:

```mermaid
flowchart LR
  D[DISCOVERY] --> S[SOURCE_DESIGN]
  S --> P[PROFILE_MAPPING]
  P --> T[TARGET_DESIGN]
  T --> M[MIGRATION_EXECUTION]
```

- Each stage maps to one agent (`discovery-agent`, `source-design-agent`, …).
- Upstream outputs become pinned inputs for the next stage via **handoffs**.
- Modes: **GUIDED** (operator approval pins artifact version + SHA) or **AUTONOMOUS** (auto-accept after validation).

## Runtime flow (one stage)

1. **Start** — eligibility gate (`READY`, upstream complete, scoped handoffs; Guided also needs granted approval pins).
2. **Prepare** — build stage input artifact + context snapshot; open an `Execution` row.
3. **Run** — call `StageAgent.Run` with an `ExecutionEnvelope` (tenant/project scoped, tool profile locked).
4. **Finish** — validate result; on accept either await approval (Guided) or complete + handoff (Autonomous).
5. **Advance** — mark consumer stages `READY` and optionally start the next stage.

Supporting paths: **retry**, **resume** (interrupted executions), **escalation** (unsupported/blocked → engineer decision), and **action approve/execute** (e.g. Terraform apply under MEA).

## Package map

```
cmd/orchestrator/          # process + loopback listener
orchestration/             # public Runtime used by main + external tests
internal/orchestrator/
  orchestrator.go          # project/stage lifecycle
  http.go                  # /v1 routes
  gate.go                  # start eligibility
  actions.go               # action approve / terraform execute
  recovery.go              # retry + resume
  escalation.go            # engineer handoff
  contract/                # StageAgent + envelopes
  agents/                  # five stage implementations
  store/                   # PostgreSQL persistence
  observability/           # metrics, tracing, logs
```

## Key API surface

| Method | Path | Role |
|---|---|---|
| `POST` | `/v1/auth/token` | Mint local operator JWT |
| `POST` | `/v1/projects` | Create two-VM project + five stages |
| `POST` | `/v1/projects/{id}/stages/{stage}/start` | Run a stage |
| `POST` | `/v1/projects/{id}/stages/{stage}/approve` | Guided pin + handoff |
| `POST` | `/v1/projects/{id}/stages/{stage}/retry` | Re-run failed stage |
| `POST` | `/v1/projects/{id}/resume` | Reconcile / continue |
| `GET` | `/v1/projects/{id}/handoffs` · `/history` · `/escalations` | Audit trail |

## Design principles (as implemented)

- **Orchestrator is the sole coordinator** — agents never advance stages themselves.
- **Artifacts are immutable** — approvals pin `id + version + sha256`.
- **Envelopes enforce scope** — tenant, project, agent id, and tool profile checked before and during run.
- **Fail closed** — invalid agent output stops the workflow; operator (or escalation) decides next step.
- **Loopback-only HTTP** — console and Orchestrator talk on localhost; DB is the durable source of truth.

For the full design rationale, see `MaaS_Orchestration_and_Migration_Execution_Design_v1.md`.
