# Orchestration Layer — Implementation Overview

How the Orchestration Layer is wired in **`maas-migration-agent`** only: a loopback Go service that owns two-VM project context, runs five stage agents in order, and persists every handoff in PostgreSQL.

**Implementation status:** Tasks **1–11 are complete** on `develop` (Phase 1 reports + release packet). Full task map, ownership, and merge/conflict rules live in [`.cursor/plans/IMPLEMENTATION_INDEX.md`](../../.cursor/plans/IMPLEMENTATION_INDEX.md). Agents stages 1–4 record: [`Agents_Implementation_Documentation.md`](Agents_Implementation_Documentation.md). Phase 1 review index: [`phase1-release-review.md`](phase1-release-review.md).

### Dual entrypoints on develop

`develop` hosts **both** stacks side by side (not yet cross-wired):

| Stack | Entrypoint | Package root | Owns |
|-------|------------|--------------|------|
| Orchestration Tasks 1–11 + MEA | `cmd/orchestrator` (`127.0.0.1:8090`) | `internal/orchestrator` | JWT/gate/retry/resume/obs/frontend/MEA Terraform+Rsync/reports |
| Agents stages 1–4 | `cmd/orchestration-api` (`:8080`) | `internal/agentsorch` (+ `internal/api`, `internal/toolgateway`, `internal/store`) | Real Discovery / Source Design / Profile Mapping / Target Design |

Stages 1–4 in `cmd/orchestrator` remain contract **fixtures** until a later wiring pass. MEA stays on the Tasks 1–8 stack only.

## Completed tasks (1–11)

| # | Plan | Delivered |
|---|------|-----------|
| 1 | Orchestration slice | Store, five-agent handoff, create/start/approve/history API |
| 2 | Mode gating | Guided pin wait; Autonomous in-scope advance; block unapproved starts |
| 3 | RBAC / isolation | JWT roles, tenant isolation, no credentials in agents/logs, engineer escalation |
| 4 | Visibility | Console VMs, all-stage executions, handoff status |
| 5 | Observability | JSON logs, `/metrics`, OTLP; Fluent Bit / Prom / Grafana / Loki Compose |
| 6 | Record + pause | Full audit path; Autonomous stops on fail / escalation / needs-info |
| 7 | Control / recovery | Failure diagnosis, stage retry, resume (never re-run COMPLETED) |
| 8 | MEA Terraform | Plan → ACTION approve → Gateway apply (mock in tests; live with IBM creds) |
| 9–10 | MEA Rsync + readiness | Echo stages ACTION-gated; final delta + cutover; readiness → `COMPLETED` |
| 11 | Reports + Phase 1 release | Immutable snapshot JSON+PDF; Phase 1 acceptance E2E; [`phase1-release-review.md`](phase1-release-review.md) |

## What it owns

| Concern | Implementation |
|---|---|
| Process entry | `cmd/orchestrator` → loopback HTTP (`127.0.0.1:8090`) |
| Public API facade | `orchestration` package (`Runtime`) |
| Core engine | `internal/orchestrator` (gate, RBAC, recovery, actions, escalation) |
| Stage agents | `internal/orchestrator/agents` (5 agents via `StageAgent` contract) |
| Tool Gateway / MEA | `internal/gateway`, `internal/mea/terraform`, `ibm-vpc-terraform` |
| Persistence | `internal/orchestrator/store` + `migrations/001`–`005_*.sql` (incl. Rsync MEA + reports) |
| Reporting | `internal/orchestrator/reporting` (deterministic snapshot → JSON + minimal PDF) |
| Observability | `internal/orchestrator/observability` + `deploy/observability` |
| Notifications | `internal/orchestrator/notify` + `notification_outbox` (Teams Workflows; see [`teams-notifications.md`](teams-notifications.md)) |
| Operator console | `frontend` (JSON against Orchestrator only) |

## High-level architecture

```mermaid
flowchart TB
  UI["Operator Console<br/>frontend/"]
  API["Loopback JSON API<br/>cmd/orchestrator"]
  ORCH["Orchestrator<br/>gates · approve · handoff · escalate · retry · resume"]
  AGENTS["Stage Agents<br/>DISCOVERY → SOURCE_DESIGN → PROFILE_MAPPING<br/>→ TARGET_DESIGN → MIGRATION_EXECUTION"]
  GW["Tool Gateway<br/>terraform.plan / apply"]
  DB[(PostgreSQL<br/>projects · stages · executions<br/>artifacts · approvals · audit)]
  OBS["Observability<br/>logs · metrics · OTLP"]

  UI -->|JWT + REST| API
  API --> ORCH
  ORCH -->|ExecutionEnvelope| AGENTS
  AGENTS -->|ResultEnvelope + artifacts| ORCH
  ORCH --> GW
  GW -->|approved apply| TF[ibm-vpc-terraform]
  ORCH <--> DB
  AGENTS <-->|scoped artifact I/O| DB
  ORCH -.-> OBS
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
- Modes: **GUIDED** (operator approval pins artifact version + SHA) or **AUTONOMOUS** (auto-accept after validation; still stops on fail/escalation).
- Migration Execution produces **`PLAN_READY`** only; Terraform apply requires separate **ACTION** approve + execute through the Tool Gateway.

## Runtime flow (one stage)

1. **Start** — eligibility gate (`READY`, upstream complete, scoped handoffs; Guided also needs granted approval pins).
2. **Prepare** — build stage input artifact + context snapshot; open an `Execution` row.
3. **Run** — call `StageAgent.Run` with an `ExecutionEnvelope` (tenant/project scoped, tool profile locked).
4. **Finish** — validate result; on accept either await approval (Guided) or complete + handoff (Autonomous).
5. **Advance** — mark consumer stages `READY` and optionally start the next stage.

Supporting paths: **retry**, **resume** (interrupted executions), **escalation** (unsupported/blocked → engineer decision), and **action approve/execute** (Terraform apply under MEA).

## Package map

```
cmd/orchestrator/          # process + loopback listener
orchestration/             # public Runtime used by main + external tests
migrations/                # 001 orchestration + 002 RBAC/escalation
internal/orchestrator/
  orchestrator.go          # project/stage lifecycle
  http.go                  # /v1 routes
  gate.go                  # start eligibility
  actions.go               # action approve / terraform execute
  recovery.go              # retry + resume
  escalation.go            # engineer handoff
  auth.go / rbac.go        # JWT + roles
  contract/                # StageAgent + envelopes
  agents/                  # five stage implementations
  store/                   # PostgreSQL persistence
  observability/           # metrics, tracing, logs
internal/gateway/          # Tool Gateway (Task 8)
internal/mea/terraform/    # MEA provisioner (Task 8)
internal/integrations/terraform/
ibm-vpc-terraform/
deploy/observability/
frontend/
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
| `POST` | `/v1/projects/{id}/actions/terraform_apply/approve` | ACTION pin for plan |
| `POST` | `/v1/projects/{id}/actions/terraform_apply/execute` | Provision via Gateway |
| `POST` | `/v1/projects/{id}/vms/{vm}/rsync/prepare` | Create workload + pinned `rsync-stage-request` |
| `POST` | `/v1/projects/{id}/actions/rsync_initial_sync\|rsync_delta_sync\|rsync_final_delta/approve` | ACTION pin for Rsync stage |
| `POST` | `/v1/projects/{id}/actions/rsync_*/execute` | Start Echo stage via Gateway (mutating stages) |
| `POST` | `/v1/projects/{id}/actions/retry/approve` + `/execute` | Controlled retry after `diagnosis-report` |
| `POST` | `/v1/projects/{id}/vms/{vm}/rsync/poll` | Refresh Echo status / monitoring |
| `POST` | `/v1/projects/{id}/vms/{vm}/readiness` | Run boot/connectivity/service/app checks |
| `POST` | `/v1/projects/{id}/reports` | Build immutable snapshot + JSON (+ PDF) artifacts (`requireOperate`) |
| `GET` | `/v1/projects/{id}/reports/{report_id}` | Report metadata + artifact refs |
| `GET` | `/v1/projects/{id}/artifacts` | Artifact index (kind/id/version/sha256) |
| `GET` | `/v1/projects/{id}/stages/{stage}/validation` | Latest `stage_validations` report |
| `GET` | `/v1/projects/{id}/handoffs` · `/history` · `/escalations` · `/vms` | Audit / visibility |
| `POST` | `/v1/projects/{id}/vms/select` | Select in-scope VM(s) after accepted Discovery (Phase 2) |
| `POST` | `/v1/projects/{id}/vms/{vm}/starwind/precheck` | Non-mutating StarWind V2V precheck (`VMWARE_TO_HYPERV`) |
| `POST` | `/v1/projects/{id}/actions/starwind_migrate/approve` + `/execute` | ACTION-gated StarWind V2V migrate for one Hyper-V pilot VM |
| `GET` | `/v1/projects/{id}/vms/{vm}/recovery-outcome` | Latest immutable `recovery-outcome.v1` artifact |
| `PUT` | `/v1/projects/{id}/concurrency` | Set project in-wave concurrency (`1..5`, default `1`) |
| `POST` / `GET` | `/v1/projects/{id}/wave-plan` | Generate (post-`PROFILE_MAPPING`) / read deterministic `wave-plan.v1` |
| `POST` | `/v1/projects/{id}/wave-plan/approve` | Pin `artifact_id + plan_version + sha256` (required in Guided & Autonomous) |
| `POST` | `/v1/projects/{id}/wave-plan/revisions` | Create next `plan_version` preserving `LOCKED_COMPLETED` VMs |
| `GET` | `/v1/projects/{id}/waves` · `/waves/{wave_id}` | List / inspect waves with independent per-VM statuses & counts |
| `POST` | `/v1/projects/{id}/waves/{wave_id}/start` · `/pause` · `/resume` · `/stop` | Single-active-wave lifecycle controls preserving completed workloads |
| `GET` | `/v1/projects/{id}/dashboards/waves` · `/dashboards/vms` | Wave & per-VM dashboards with state-gated control flags |
| `GET` / `POST` | `/v1/projects/{id}/exceptions` · `/exceptions/{exception_id}/route` | Unified exception inbox & §8.6 failed-check routing (`exception-report.v1`, no auto-rerun) |
| `POST` | `/v1/projects/{id}/terraform/plan` + `/actions/terraform_apply_landing_zone\|terraform_apply_wave_vsis/...` | Classic landing-zone (once) + variable-size wave VSI provisioning |

Env: `MAAS_RSYNC_MODE=mock|live` (default mock without `ECHO_BASE_URL`), optional `ECHO_BASE_URL` / `ECHO_BEARER_TOKEN`. `MAAS_STARWIND_MODE=mock|live` (default mock without vCenter+Hyper-V credentials; live fails closed).

## Merge / conflict guidance (summary)

- Resolve only inside **`maas-migration-agent`** (and companion `tests/maas-migration-agent` if present).
- Use **this doc +** [`.cursor/plans/IMPLEMENTATION_INDEX.md`](../../.cursor/plans/IMPLEMENTATION_INDEX.md) **and** the teammate’s implementation doc.
- Prefer keeping **orchestration shell** (Tasks 1–7) and **MEA/Gateway/Terraform** (Task 8) from this branch.
- Prefer teammate **stages 1–4 agent bodies** when they still honor the `StageAgent` contract, envelopes, and pinned handoffs.
- Do not drop JWT/gating/escalation/retry/resume/observability/ACTION terraform flow when combining.

## Design principles (as implemented)

- **Orchestrator is the sole coordinator** — agents never advance stages themselves.
- **Artifacts are immutable** — approvals pin `id + version + sha256`.
- **Envelopes enforce scope** — tenant, project, agent id, and tool profile checked before and during run.
- **Fail closed** — invalid agent output stops the workflow; operator (or escalation) decides next step.
- **Apply is never inside MEA `Run`** — plan first; ACTION approve + Gateway execute later.
- **Loopback-only HTTP** — console and Orchestrator talk on localhost; DB is the durable source of truth.

For the full design rationale, see `MaaS_Orchestration_and_Migration_Execution_Design_v1.md`.
