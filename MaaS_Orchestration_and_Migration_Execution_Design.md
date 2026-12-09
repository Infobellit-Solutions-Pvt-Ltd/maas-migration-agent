# MaaS Migration Platform

## Orchestration Layer & Migration Execution Layer — Phase 1 Design

**Version:** 2.0  
**Date:** 01 December 2026  
**Status:** Design baseline (cutover out of scope)

**Goal:** Run a durable, tenant-isolated, approval-governed **two-VM** migration from IBM Classic to IBM Cloud VPC using five agents, with Guided and Autonomous modes.

**Out of scope for this document:** Cutover, traffic switch, DNS/LB flip, and post-cutover ownership transfer.

---

## 1. Simple overview

| Piece | What it does |
|---|---|
| **Operator console** | One Orchestration view for status, the five-stage rail, approvals, history, and escalations |
| **Orchestrator** | Owns project state, stage order, approvals, handoffs |
| **5 agents** | Propose stage outputs; never approve or hold credentials |
| **Tool Gateway** | Only path to cloud / MMM / validation tools |
| **PostgreSQL** | Only durable store for state, APIs, schemas, audit |

**Five agents (fixed order):**

1. Discovery
2. Source Design
3. Profile Mapping
4. Target Design
5. Migration Execution

**Stage names:** the console, Orchestrator, and stage records use these five names. The fifth stage is **Migration Execution**. The operator console shows that full name on the Orchestration pipeline. Migration Execution is stage 5 of that pipeline. The platform still has an Orchestration Layer and a Migration Execution Layer.

| Order | Display name | Stage id | Path | Agent |
|---|---|---|---|---|
| 1 | Discovery | `DISCOVERY` | `discovery` | `discovery-agent` |
| 2 | Source Design | `SOURCE_DESIGN` | `source_design` | `source-design-agent` |
| 3 | Profile Mapping | `PROFILE_MAPPING` | `profile_mapping` | `profile-mapping-agent` |
| 4 | Target Design | `TARGET_DESIGN` | `target_design` | `target-design-agent` |
| 5 | Migration Execution | `MIGRATION_EXECUTION` | `migration_execution` | `migration-execution-agent` |

**Migration Execution covers:** Terraform (1 VPC, 1 subnet, 1 SG, 2 VSIs), MMM migration for both VMs, diagnosis, readiness checks.  
**Phase 1 ends when:** both VMs are migrated successfully and readiness is `READY`.

---

## 2. System design

### 2.1 Layers

```text
┌─────────────────────────────────────────────────────────┐
│ Operator console                                         │
└───────────────────────────┬─────────────────────────────┘
                            │ HTTPS / JSON
┌───────────────────────────▼─────────────────────────────┐
│ ORCHESTRATION LAYER                                      │
│  Auth + RBAC  →  Orchestrator  →  5 Agents (Eino)        │
└───────────────────────────┬─────────────────────────────┘
                            │ tool invoke (Go)
┌───────────────────────────▼─────────────────────────────┐
│ MIGRATION EXECUTION LAYER                                │
│  Tool Gateway → IBM/Terraform | MMM | Validation tools   │
└─────────────┬───────────────────────┬───────────────────┘
              │                       │
       ┌──────▼──────┐         ┌──────▼──────┐
       │ PostgreSQL  │         │ IBM / MMM   │
       └─────────────┘         └─────────────┘
```

### 2.2 Ownership (keep this distinction)

| Who | Owns | Does not |
|---|---|---|
| **Orchestrator** | Workflow state, approvals, handoffs | Run cloud APIs itself |
| **Agents** | Stage reasoning and proposals | Approve actions or store credentials |
| **Tool Gateway** | Enforce scope + approval before tools | Own business workflow |
| **Integrations / tools** | Deterministic IBM, MMM, validation calls | Decide stage progression |

### 2.3 Modes

| Control | Guided | Autonomous |
|---|---|---|
| Schema + policy validation | Required | Required |
| Human approval after every stage | Required | Not required |
| Auto-advance to next stage | No | Yes |
| Terraform apply approval | Required | Required |
| MMM start approval | Required | Required |

### 2.4 End-to-end flow

```mermaid
flowchart TD
  A[Create project<br/>2 VMs + mode] --> B[Discovery]
  B --> C[Source Design]
  C --> D[Profile Mapping]
  D --> E[Target Design<br/>incl. SG policy]
  E --> F[Migration Execution]
  F --> G[Approve + provision<br/>VPC subnet SG 2 VSIs]
  G --> H[Approve + migrate VM-1]
  G --> I[Approve + migrate VM-2]
  H --> J[Validate VM-1]
  I --> K[Validate VM-2]
  J --> L{Both READY?}
  K --> L
  L -->|Yes| M[Project COMPLETED]
  L -->|No| N[Diagnose / escalate / retry]
  N --> J
```

**Guided:** after each agent stage, wait for operator stage approval.  
**Autonomous:** after valid stage output, Orchestrator starts the next stage.  
**Always:** Terraform and MMM still need explicit action approval.

---

## 3. Agent communication protocol (detailed)

Agents **do not call each other**. The Orchestrator is the only coordinator.

### 3.1 Protocol choice

| Path | Protocol | Format |
|---|---|---|
| Console → Orchestrator | **HTTPS** | JSON REST |
| Orchestrator → Agent runtime | **In-process Go** (Eino Compose) | Typed structs + JSON envelopes |
| Agent → tools | **Go Tool Gateway interface** | `ToolRequest` / `ToolResult` JSON payloads |
| Integrations → IBM / MMM | Vendor HTTPS APIs | Called only from integration services |

**Not used in Phase 1:** MCP as internal agent transport, direct agent-to-agent RPC, message broker.

### 3.2 Communication flow

```mermaid
sequenceDiagram
  participant C as Console
  participant O as Orchestrator
  participant A as Agent
  participant G as Tool Gateway
  participant T as Integration / Tool
  participant DB as PostgreSQL

  C->>O: HTTPS JSON API
  O->>DB: load project + auth context
  O->>A: start execution envelope
  A->>G: tool invoke request
  G->>DB: check approval + scope
  G->>T: deterministic call
  T-->>G: result
  G-->>A: tool result ref
  A-->>O: result envelope + artifact
  O->>DB: validate, store, handoff
  O-->>C: status / approval needed
```

### 3.3 Execution envelope (Orchestrator → Agent)

```json
{
  "schema_version": "agent-execution.v1",
  "execution_id": "uuid",
  "project_id": "uuid",
  "tenant_id": "uuid",
  "stage": "DISCOVERY",
  "agent_id": "discovery-agent",
  "workflow_type": "STAGE",
  "attempt": 1,
  "execution_mode": "GUIDED",
  "input_artifact_refs": ["artifact-uuid"],
  "context_ref": "context-snapshot-uuid",
  "allowed_tool_profile": "discovery-readonly.v1",
  "deadline": "2026-12-01T12:00:00Z",
  "trace_id": "trace-id"
}
```

Rules:

- `tenant_id` / actor come only from Orchestrator auth context.
- Never include API keys, tokens, passwords, or Terraform state.
- `allowed_tool_profile` limits which tools the agent may call.

`workflow_type` values for Migration Execution Agent:

| Value | Meaning |
|---|---|
| `STAGE` | Normal stage run |
| `DIAGNOSIS` | Failure investigation |
| `VALIDATION` | Readiness workflow |

### 3.4 Result envelope (Agent → Orchestrator)

```json
{
  "schema_version": "agent-result.v1",
  "execution_id": "uuid",
  "agent_id": "discovery-agent",
  "status": "COMPLETED",
  "output_schema": "discovery-output.v1",
  "output_artifact_ref": "artifact-uuid",
  "output_sha256": "hex",
  "summary": "short operator summary",
  "warnings": [],
  "blockers": [],
  "escalation_refs": [],
  "evidence_refs": [],
  "started_at": "2026-12-01T11:00:00Z",
  "completed_at": "2026-12-01T11:05:00Z"
}
```

Orchestrator accepts output only after schema + invariant checks. Invalid output → `FAILED` (no auto self-fix).

### 3.5 Handoff envelope (stage → next stage)

```json
{
  "schema_version": "stage-handoff.v1",
  "handoff_id": "uuid",
  "project_id": "uuid",
  "from_stage": "DISCOVERY",
  "to_stage": "SOURCE_DESIGN",
  "source_execution_id": "uuid",
  "source_output_artifact_id": "uuid",
  "source_output_version": 1,
  "source_output_sha256": "hex",
  "contract_schema": "discovery-output.v1",
  "validation_status": "VALID",
  "stage_approval_id": "uuid-or-null",
  "created_at": "2026-12-01T11:06:00Z"
}
```

- Downstream agent receives only accepted artifacts + scoped context.
- Guided: `stage_approval_id` required.
- Autonomous: may be null after system acceptance.

### 3.6 Tool invoke contract

```go
type ToolRequest struct {
    TenantID      string
    ProjectID     string
    ExecutionID   string
    AgentID       string
    ToolName      string
    ResourceIDs   []string
    PayloadRef    string
    PayloadSHA256 string
    Arguments     json.RawMessage
}

type ToolResult struct {
    InvocationID string
    Status       string // SUCCEEDED | FAILED | REJECTED
    ResultRef    string
    ErrorCode    string
}
```

Gateway checks every call: identity → stage allowlist → resource scope → approval (mutations) → dispatch → audit.

### 3.7 Tool profiles

| Profile | Agent may | Agent may not |
|---|---|---|
| `discovery-readonly.v1` | Read Classic / metadata | Provision, migrate |
| `design-readonly.v1` | Read accepted artifacts + catalogs | Cloud mutation |
| `migration-prepare.v1` | Build Terraform input, prepare MMM request | Apply / host sync |
| `validation.v1` | Boot / connectivity / app check tools | Change infra |
| `diagnosis-readonly.v1` | Read logs and observations | Retry or mutate |
| `approved-mutation.v1` | One exact approved action | Anything outside payload |

---

## 4. API design (detailed)

Base path: `/v1`  
Auth: Bearer token (operator JWT)  
Content-Type: `application/json`  
Every response includes `X-Request-Id`.

### 4.1 Error shape

```json
{
  "message": "human readable",
  "code": "machine_code",
  "request_id": "uuid",
  "details": [
    { "field": "execution_mode", "issue": "immutable after create" }
  ]
}
```

Common codes: `unauthorized`, `forbidden`, `not_found`, `conflict`, `validation_failed`, `approval_required`, `recovery_required`.

### 4.2 Projects

#### `POST /v1/projects`

Create a two-VM project. Mode is fixed for the project lifetime.

Request:

```json
{
  "name": "customer-a-2vm",
  "execution_mode": "GUIDED",
  "source_vm_ids": ["vm-111", "vm-222"],
  "target_region": "us-south",
  "target_zone": "us-south-1"
}
```

Response `201`:

```json
{
  "id": "proj-uuid",
  "tenant_id": "tenant-uuid",
  "status": "CREATED",
  "execution_mode": "GUIDED",
  "project_version": 1,
  "vms": [
    { "id": "pvm-1", "source_vm_id": "vm-111", "state": "SELECTED" },
    { "id": "pvm-2", "source_vm_id": "vm-222", "state": "SELECTED" }
  ]
}
```

#### `GET /v1/projects/{id}`

Returns project status, mode, current stage, aggregate VM readiness.

#### `GET /v1/projects/{id}/vms`

Per-VM migration + validation status.

```json
{
  "vms": [
    {
      "id": "pvm-1",
      "source_vm_id": "vm-111",
      "migration_status": "SUCCEEDED",
      "monitoring_status": "HEALTHY",
      "readiness": "READY"
    },
    {
      "id": "pvm-2",
      "source_vm_id": "vm-222",
      "migration_status": "RUNNING",
      "monitoring_status": "HEALTHY",
      "readiness": "NOT_STARTED"
    }
  ]
}
```

### 4.3 Stages and handoffs

#### `GET /v1/projects/{id}/stages`

Lists all five stages with state, current execution, accepted artifact.

#### `POST /v1/projects/{id}/stages/{stage}/start`

Starts a stage when eligible (`READY`). Used by console/operator; Autonomous path may also be started by Orchestrator internally.

Path `stage` values: `discovery`, `source_design`, `profile_mapping`, `target_design`, `migration_execution`.

#### `POST /v1/projects/{id}/stages/{stage}/approve`

Guided mode only. Approves exact output version.

```json
{
  "artifact_id": "artifact-uuid",
  "artifact_version": 1,
  "artifact_sha256": "hex"
}
```

#### `GET /v1/projects/{id}/handoffs`

Full handoff history between agents.

### 4.4 Action approvals (protected mutations)

#### `POST /v1/projects/{id}/actions/{action}/approve`

`action` values:

| action | Meaning |
|---|---|
| `terraform_apply` | Provision VPC/subnet/SG/2 VSIs |
| `mmm_initiate` | Start migration for one VM |
| `retry` | Controlled retry of a failed attempt |

Request:

```json
{
  "payload_ref": "artifact-uuid",
  "payload_sha256": "hex",
  "resource_scope": ["pvm-1"],
  "comment": "approved after plan review"
}
```

Response includes `approval_id`. Gateway rejects mutation if checksum/scope mismatch.

### 4.5 Tasks / retries

#### `POST /v1/projects/{id}/tasks/{task_id}/retry`

Operator requests a new attempt after diagnosis. No automatic retries for mutations.

### 4.6 History, escalations, reports

| Method | Path | Purpose |
|---|---|---|
| GET | `/v1/projects/{id}/history` | Stages, handoffs, attempts, approvals, audit |
| GET | `/v1/projects/{id}/escalations` | Engineering escalations |
| POST | `/v1/projects/{id}/escalations/{esc_id}/decision` | Engineer resolve / reject / needs info |
| POST | `/v1/projects/{id}/reports` | Build immutable PDF/JSON snapshot report |
| GET | `/v1/projects/{id}/reports/{report_id}` | Download report metadata + links |

### 4.7 Approval centre flow

```mermaid
flowchart LR
  A[Agent output or plan] --> B{Valid?}
  B -->|No| C[FAILED<br/>operator retry]
  B -->|Yes| D{Guided stage?}
  D -->|Yes| E[Stage approval API]
  D -->|No| F[Accept + handoff]
  E --> F
  F --> G{Needs cloud action?}
  G -->|Terraform / MMM| H[Action approval API]
  G -->|No| I[Next stage]
  H --> J[Tool Gateway execute]
```

---

## 5. DB design and schemas (detailed)

**Store:** PostgreSQL only.  
**Isolation:** every tenant row has `tenant_id` + Row-Level Security.  
**Artifacts:** JSONB for structured payloads, BYTEA for binaries (diagrams, Terraform files, PDFs).

### 5.1 Entity relationship (simple)

```mermaid
erDiagram
  TENANTS ||--|| PROJECTS : has
  PROJECTS ||--|{ MIGRATION_VMS : contains
  PROJECTS ||--|{ STAGES : has
  STAGES ||--o{ AGENT_EXECUTIONS : runs
  PROJECTS ||--o{ ARTIFACTS : stores
  PROJECTS ||--o{ HANDOFFS : tracks
  PROJECTS ||--o{ APPROVALS : records
  PROJECTS ||--o{ TASKS : queues
  MIGRATION_VMS ||--o{ MIGRATION_RECORDS : migrates
  MIGRATION_RECORDS ||--o{ MIGRATION_ATTEMPTS : retries
  MIGRATION_ATTEMPTS ||--o{ MIGRATION_OBSERVATIONS : polls
  MIGRATION_VMS ||--o{ VALIDATION_RUNS : validates
  PROJECTS ||--o{ ENGINEERING_ESCALATIONS : escalates
  PROJECTS ||--o{ AUDIT_EVENTS : audits
```

### 5.2 Core tables

#### `tenants`

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| status | TEXT | `ACTIVE` / `FROZEN` |
| policy_version | TEXT | |
| created_at | TIMESTAMPTZ | |

#### `users`, `memberships`, `roles`

Map identity-provider users to tenant roles: `Project Operator`, `Approver`, `Tenant Administrator`, `Engineer`, `Platform Administrator`, `Read-only Auditor`.

#### `projects`

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| tenant_id | UUID FK | RLS key |
| name | TEXT | |
| status | TEXT | see project statuses |
| execution_mode | TEXT | `GUIDED` / `AUTONOMOUS` (immutable) |
| project_version | INT | bumps on business changes |
| source_scope | JSONB | selected Classic VM ids |
| target_scope | JSONB | region/zone |
| created_by | UUID | |
| created_at / updated_at | TIMESTAMPTZ | |

Project status values:

`CREATED` → `IN_PROGRESS` → `BLOCKED_ESCALATION` / `RECOVERY_REQUIRED` → `COMPLETED` / `FAILED`

#### `project_vms`

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| tenant_id | UUID | |
| project_id | UUID | |
| source_vm_id | TEXT | Classic id |
| target_vsi_id | TEXT NULL | filled after provision |
| lifecycle_state | TEXT | `SELECTED` … `READY` / `FAILED` |

#### `stages`

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| project_id | UUID | |
| stage_type | TEXT | one of five stages |
| state | TEXT | see stage states |
| current_execution_id | UUID NULL | |
| accepted_output_artifact_id | UUID NULL | |

Stage states:

`NOT_STARTED` → `READY` → `RUNNING` → `OUTPUT_SUBMITTED` → `VALIDATION_FAILED` / `AWAITING_APPROVAL` / `APPROVED` → `COMPLETED`  
Also: `FAILED`, `BLOCKED_ESCALATION`, `RECOVERY_REQUIRED`

#### `agent_executions`

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | = execution_id |
| project_id / stage_id | UUID | |
| agent_id | TEXT | |
| workflow_type | TEXT | `STAGE` / `DIAGNOSIS` / `VALIDATION` |
| attempt_no | INT | |
| state | TEXT | |
| input_refs | JSONB | |
| output_artifact_id | UUID NULL | |
| output_sha256 | TEXT NULL | |
| error | JSONB NULL | |
| started_at / completed_at | TIMESTAMPTZ | |

#### `artifacts`

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| tenant_id / project_id | UUID | |
| kind | TEXT | e.g. `discovery-output`, `terraform-plan`, `readiness-report` |
| version | INT | immutable versions |
| content_type | TEXT | |
| sha256 | TEXT | |
| schema_name | TEXT | e.g. `discovery-output.v1` |
| payload_json | JSONB NULL | |
| payload_bytes | BYTEA NULL | |
| sensitivity | TEXT | `normal` / `restricted` |
| created_by_execution_id | UUID NULL | |
| created_at | TIMESTAMPTZ | |

#### `handoffs`

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| project_id | UUID | |
| from_stage / to_stage | TEXT | |
| source_execution_id | UUID | |
| artifact_id / version / sha256 | | |
| contract_schema | TEXT | |
| validation_status | TEXT | |
| stage_approval_id | UUID NULL | |
| created_at | TIMESTAMPTZ | |

#### `approvals`

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| tenant_id / project_id | UUID | |
| approval_type | TEXT | `STAGE` / `ACTION` / `RETRY` |
| action | TEXT NULL | `terraform_apply`, `mmm_initiate`, … |
| resource_scope | JSONB | |
| payload_version | INT | |
| payload_sha256 | TEXT | |
| approver_user_id | UUID | |
| status | TEXT | `GRANTED` / `REVOKED` / `CONSUMED` |
| created_at | TIMESTAMPTZ | |

#### `tasks` / `task_attempts`

PostgreSQL-backed queue (`PENDING`, `RUNNING`, `WAITING_EXTERNAL`, `RETRY_PENDING`, `COMPLETED`, `FAILED`, `RECOVERY_REQUIRED`) with lease owner, expiry, fencing token.

#### `migration_records` / `migration_attempts` / `migration_observations`

- One logical migration per VM.
- Each retry = new attempt with its own MMM `job_id`.
- Observations store raw + normalized status (`PENDING`, `RUNNING`, `UNKNOWN`, `SUCCEEDED`, `FAILED`).
- Monitoring health is separate: `HEALTHY` / `DEGRADED`.

#### `validation_runs` / `validation_checks`

Per-VM readiness. Categories: `BOOT`, `CONNECTIVITY`, `SERVICE`, `APPLICATION`.  
Run result: `READY` / `NOT_READY` / `INCONCLUSIVE`.

#### `engineering_escalations`

For unsupported changes (e.g. missing traffic evidence for SG policy).

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| tenant_id / project_id | UUID | |
| source_stage | TEXT | |
| affected_resource_ids | JSONB | |
| category | TEXT | |
| description / reason | TEXT | |
| evidence_refs | JSONB | |
| proposed_resolution | TEXT NULL | |
| assigned_engineering_role | TEXT | |
| status | TEXT | `OPEN` → `ASSIGNED` → `UNDER_REVIEW` → `NEEDS_INFORMATION` / `RESOLVED` / `REJECTED` |
| engineer_decision | TEXT NULL | |
| resolution_artifact_ref | UUID NULL | |

`RESOLVED` does **not** auto-apply infra changes; new artifact versions still need validation/approval.

#### `audit_events`

Append-only: actor, tenant, action, target, decision, reason, approval_id, checksums, correlation ids, timestamp.

#### `report_snapshots` / `report_versions`

Immutable PDF/JSON built from a consistent DB snapshot (`REPEATABLE READ`).

### 5.3 Important JSON schemas (artifacts)

#### Discovery output `discovery-output.v1`

Must include inventory summary **and** communication evidence for later SG policy:

```json
{
  "schema_version": "discovery-output.v1",
  "account_id": "string",
  "selected_vms": ["vm-111", "vm-222"],
  "inventory_hash": "hex",
  "communication_requirements": [
    {
      "from": "vm-111",
      "to": "vm-222",
      "protocol": "tcp",
      "port": 8080,
      "purpose": "app-api",
      "evidence_ref": "ev-1"
    }
  ],
  "warnings": [],
  "blockers": []
}
```

If communication requirements cannot be established → blocker or engineering escalation (no permissive SG guessing).

#### Security-group policy `security-group-policy.v1` (from Target Design)

```json
{
  "schema_version": "security-group-policy.v1",
  "design_artifact_ref": "uuid",
  "default_action": "deny",
  "rules": [
    {
      "direction": "ingress",
      "protocol": "tcp",
      "port": 8080,
      "source": "vsi:vm-111",
      "destination": "vsi:vm-222",
      "reason": "app-api"
    }
  ]
}
```

#### Readiness report `readiness-report.v1`

```json
{
  "schema_version": "readiness-report.v1",
  "project_vm_id": "pvm-1",
  "result": "READY",
  "checks": [
    { "category": "BOOT", "status": "PASS", "evidence_ref": "…" },
    { "category": "CONNECTIVITY", "status": "PASS", "evidence_ref": "…" },
    { "category": "SERVICE", "status": "PASS", "evidence_ref": "…" },
    { "category": "APPLICATION", "status": "PASS", "evidence_ref": "…" }
  ]
}
```

### 5.4 Migration + validation flow

```mermaid
flowchart TD
  A[Terraform approved + applied] --> B[MMM approved per VM]
  B --> C[Poll MMM status]
  C -->|FAILED| D[Diagnosis workflow]
  D --> E[Operator retry approval]
  E --> B
  C -->|SUCCEEDED| F[MEA validation workflow]
  F --> G[Boot / connectivity / app tools]
  G --> H{READY?}
  H -->|Yes| I[VM marked READY]
  H -->|No| D
  I --> J{Both VMs READY?}
  J -->|Yes| K[Project COMPLETED]
  J -->|No| L[Wait for other VM]
```

---

## 6. Agent responsibilities (short)

| Agent | Does | Key outputs |
|---|---|---|
| Discovery | Interpret inventory; collect ports/protocols and VM-to-VM paths | `discovery-output.v1` |
| Source Design | Build source topology | source design artifact |
| Profile Mapping | Map compute profiles | mapping proposals |
| Target Design | VPC design + **author SG policy** from Discovery traffic evidence | design + `security-group-policy.v1` |
| Migration Execution | Coordinate Terraform, MMM, diagnosis, readiness | plan, migration status, readiness reports |

Migration Execution internal workflows (still one agent):

```text
Migration Execution Agent
  ├── Migration workflow
  ├── Diagnosis workflow
  └── Validation workflow
```

---

## 7. Security (brief)

- Credentials stay in IBM/MMM integration services only.
- Never in agent prompts, envelopes, artifacts, logs, or browser responses.
- RBAC enforced at API, Orchestrator, workers, Tool Gateway.
- Mutations fail closed if approval DB is unavailable.
- Unsupported changes → engineering escalation row (no external ticket system required in Phase 1).

Role summary:

| Role | Typical powers |
|---|---|
| Project Operator | Create/monitor, request retry |
| Approver | Stage + action approvals |
| Engineer | Resolve escalations |
| Tenant Admin | Tenant users/roles |
| Platform Admin | Freeze/lift tenant, platform ops |
| Auditor | Read-only history |

---

## 8. Phase 1 acceptance (no cutover)

1. Create tenant project with exactly two VMs and fixed Guided or Autonomous mode.
2. Run all five agents with persisted executions and handoffs.
3. Guided waits for stage approvals; Autonomous advances after valid acceptance.
4. Discovery records communication requirements used by Target Design SG policy.
5. Terraform creates 1 VPC, 1 subnet, 1 SG, 2 VSIs only after action approval.
6. Both VMs migrate independently via MMM with monitoring + controlled retry.
7. MEA readiness checks (tools execute) mark both VMs `READY`.
8. Console shows status, history, approvals, escalations. The five-stage rail names the last stage Migration Execution.
9. Final report includes stage outputs, Terraform, migration status, approvals, validation.

**Done means both VMs READY — not cutover.**

---

## 9. Archify diagram

Phase 1 target system architecture (Archify 3.3.1):

- [orchestration-migration-architecture.html](maas-migration-agent/docs/diagrams/orchestration-migration-architecture.html)
- JSON: [orchestration-migration-architecture.json](maas-migration-agent/docs/diagrams/orchestration-migration-architecture.json)

---

## 10. What changed in v2.0

- Removed all cutover design, APIs, tables, and flows.
- Phase 1 completion = both VMs migrated + readiness `READY`.
- Document restructured around **system design**, **communication protocol**, **API design**, and **DB schemas**.
- Kept diagrams simple (overview, sequence, ER, approval, migration/validation).

---

## 11. Stage agents

### 11.1 Agent design

| Agent | Core logic (existing code) | Entry point |
|---|---|---|
| Discovery | `internal/discovery`, `internal/evidence`, `internal/integrations/classic`, `internal/integrations/ibmcloud` | `Service.Discover` (collection), `Agent.Analyze` (rules) |
| Source Design | `internal/sourcedesign`, `internal/sourcedesign/drawio` | `Agent.Generate` |
| Profile Mapping | `internal/profilemapping`, `profile-mapping/` | `Agent.Generate` |
| Target Design | `internal/targetdesign`, `rules/target_design.yaml` | `Agent.Generate` |

- All four are fixed graph agents with no LLM.
- Agents never call each other. The Orchestrator is the only coordinator.
- Credentials stay in integration services. Agents receive `account_ref` only.
- The `cmd/*` commands remain offline test harnesses.

### 11.2 Agent structure

```mermaid
flowchart LR
  O[Orchestrator] -->|execution envelope| A[Stage agent adapter]
  subgraph graph [Fixed graph]
    L[load_input] --> C[core logic tool]
    C --> K[local_checks]
    K --> B[build_result]
  end
  A --> L
  L -->|tool invoke| G[Tool Gateway]
  C -->|tool invoke| G
  B -->|tool invoke| G
  G --> T[Core and platform tools]
  B -->|result envelope| O
```

| Node | Does | Tools |
|---|---|---|
| `load_input` | Read input and accepted upstream artifacts | `context.get`, `artifact.read` |
| core | Run stage rules | Stage tools (11.4) |
| `local_checks` | Schema and size self-check. Advisory only; the Orchestrator re-validates (section 13) | none |
| `build_result` | Write result artifacts, then build `agent-result.v1` in-process | `artifact.write` |

```go
type StageAgent interface {
    AgentID() string       // e.g. "discovery-agent"
    Stage() string         // e.g. "DISCOVERY"
    ToolProfile() string   // e.g. "discovery-readonly.v1"
    Run(ctx context.Context, env ExecutionEnvelope) (ResultEnvelope, error)
}
```

- `Run` returns `error` only for infrastructure faults. Domain outcomes (blocked, needs input) go in the result envelope.
- Adapters are stateless and hold no DB handle or credentials.
- Deadline and cancellation flow through `ctx`.

### 11.3 Tool Gateway

An in-process Go registry that checks policy and dispatches calls. It does not order stages or hold workflow state.

```go
type ToolSpec struct {
    Name           string
    SideEffect     string        // "READ_ONLY", or "DB_WRITE_SCOPED" for artifact.write only
    Profiles       []string      // profiles (tool profile or platform-stage.v1) that include this tool
    Agents         []string      // per-agent allowlist
    InputSchema    string        // e.g. "classic.collect_inventory.args.v1"
    MaxRuntime     time.Duration
    MaxOutputBytes int
}
```

Check order for every call:

```text
identity (tenant, execution RUNNING, fencing token valid)
  → profile ceiling (tool profile ∪ platform-stage.v1) → per-agent allowlist
  → resource scope (project VMs; artifact refs belong to this project)
  → limits (runtime, size) → dispatch → tool_invocations row + audit
```

- No tool changes cloud or infrastructure state. The only non-read tool is `artifact.write` (`DB_WRITE_SCOPED`), which inserts artifact rows for the current execution only.
- `platform-stage.v1` contains `context.get`, `artifact.read`, and `artifact.write`. Every stage agent gets it in addition to its section 3.7 profile.
- Large inputs use `PayloadRef` and `PayloadSHA256`, not inline `Arguments`.
- Intermediate results (for example raw inventory) are scratch refs held in Gateway memory and are not persisted. Only final outputs become artifacts. A crashed stage re-runs from its input.

### 11.4 Tools and profiles

Each agent's ceiling is its section 3.7 profile plus `platform-stage.v1`. The per-agent allowlist narrows that union. A tool must be in both.

| Tool | Kind | Discovery | Source Design | Profile Mapping | Target Design | Backing code |
|---|---|:-:|:-:|:-:|:-:|---|
| `classic.validate_account` | core, credentialed (integration service) | ✔ | | | | `classic.Client.ValidateAccount` |
| `classic.collect_inventory` | core, credentialed | ✔ | | | | `classic.Client.CollectInventory` |
| `ibmcloud.collect_managed_services` | core, credentialed | ✔ | | | | `ibmcloud.Client` |
| `discovery.analyze_evidence` | core | ✔ | | | | `evidence.Evaluate`, `discovery.Agent.Analyze` |
| `discovery.import_inventory` | core (**new**) | ✔ | | | | Validates and normalizes an `inventory-import` artifact (fallback to live collection). No credentials |
| `discovery.derive_communication` | core (**new**) | ✔ | | | | Builds `communication_requirements` from observed evidence and operator flows. Never guesses |
| `sourcedesign.apply_overlay` | core (**new**) | | ✔ | | | Applies user-added components and corrections to a copy of the inventory |
| `sourcedesign.build_topology` | core | | ✔ | | | `sourcedesign.TopologyBuilder` |
| `sourcedesign.render_diagram` | core | | ✔ | | | `drawio.Renderer` + artifact validation |
| `profilemapping.map_profiles` | core | | | ✔ | | `profilemapping.Agent.Generate`; extended to return `balanced` and `compute` options (`profile-mapping/profile_options.go`) |
| `profilemapping.score_readiness` | core (**new**) | | | ✔ | | Scores OS, disk, boot, and network per VM from a versioned rules file |
| `targetdesign.generate_options` | core | | | | ✔ | `targetdesign.Agent.Generate`; extended to the access × controls option set (12.7) |
| `targetdesign.map_ips` | core (**new**) | | | | ✔ | Maps VLAN IPs to subnet IPs |
| `targetdesign.convert_firewall_rules` | core (**new**) | | | | ✔ | Translates observed firewall rules into security group rules |
| `targetdesign.author_sg_policy` | core (**new**) | | | | ✔ | Builds `security-group-policy.v1` from converted firewall rules and communication requirements |
| `targetdesign.author_acl_policy` | core (**new**) | | | | ✔ | Builds subnet ACL rules for the `SG_AND_ACL` options |
| `context.get` | platform | ✔ | ✔ | ✔ | ✔ | Scoped context snapshot |
| `artifact.read` | platform | ✔ | ✔ | ✔ | ✔ | Accepted artifacts of this project only |
| `artifact.write` | platform | ✔ | ✔ | ✔ | ✔ | Gateway sets execution id, sha256, next version |

Profile ceilings:

| Agent | Tool profile (section 3.7) | Platform profile |
|---|---|---|
| Discovery | `discovery-readonly.v1` | `platform-stage.v1` |
| Source Design | `design-readonly.v1` | `platform-stage.v1` |
| Profile Mapping | `design-readonly.v1` | `platform-stage.v1` |
| Target Design | `design-readonly.v1` | `platform-stage.v1` |
| Migration Execution | `migration-prepare.v1` | `platform-stage.v1` |

Helpers (not Gateway tools):

- `envelope.build_result` (result envelope builder) and the invoke helper are in-process functions. They have no profile entry and write no `tool_invocations` row.
- The invoke helper fills tenant, project, execution, and agent ids from the envelope, computes `PayloadSHA256`, and spills large arguments to `PayloadRef`. Nodes do not build requests by hand.
- The result envelope builder is deterministic and never decides acceptance.
- Credentialed tools resolve `account_ref` inside the integration service. Results pass the existing redaction before they reach the Gateway.

### 11.5 Orchestrator interface per agent

| Agent | Stage / agent id | Input artifacts (accepted) | Result schema | Companion artifacts | Handoff to |
|---|---|---|---|---|---|
| Discovery | `DISCOVERY` / `discovery-agent` | `discovery-input.v1`, `inventory-import.v1` (fallback only) | `discovery-output.v1` | none | Source Design, Target Design |
| Source Design | `SOURCE_DESIGN` / `source-design-agent` | `source-design-input.v1`, `discovery-output.v1` | `source-design-output.v1` | `source-design-diagram` (`.drawio`) | Profile Mapping, Target Design |
| Profile Mapping | `PROFILE_MAPPING` / `profile-mapping-agent` | `profile-mapping-input.v1`, `source-design-output.v1` | `profile-mapping-output.v1` | none | Target Design |
| Target Design | `TARGET_DESIGN` / `target-design-agent` | `target-design-input.v1`, `discovery-output.v1`, `source-design-output.v1`, `profile-mapping-output.v1` | `target-design-output.v1` | `target-design-diagram` (SVG per option), `security-group-policy.v1` | Migration Execution |
| Migration Execution | `MIGRATION_EXECUTION` / `migration-execution-agent` | `migration-execution-input.v1`, `target-design-output.v1` | `migration-execution-output.v1` | none | none |

- The Orchestrator writes one `handoffs` row per producer → consumer pair, pinning artifact id, version, and sha256.
- Target Design reads `communication_requirements` from the accepted Discovery artifact.
- A stage runs only against pinned versions. If a pinned version is superseded, the stage is invalidated (16.5).

---

## 12. Stage records

### 12.1 Records per run

| Record | Stored in | Content |
|---|---|---|
| Stage input | `artifacts` (kind `<stage>-input`) | Exact hashed input |
| Stage output | `agent_executions` columns | Outcome, blockers, warnings, summary, validation verdict |
| Stage result | `artifacts` (kind `<stage>-output`) | Full work product |

```mermaid
flowchart LR
  I[Input artifact] --> E[agent_executions<br/>outcome and blockers]
  E --> R[Result artifact]
  R --> V[stage_validations<br/>verdict]
  V -->|ACCEPTED| S[stages.accepted_output_artifact_id]
```

A result can be stored without being accepted, for example when it is blocked. Only `stages.accepted_output_artifact_id` marks acceptance.

### 12.2 Versioning

| Identifier | Field | Increments when |
|---|---|---|
| Schema version | `schema_version` (for example `discovery-output.v1`) | The JSON shape changes |
| Artifact version | `artifacts.version` | Every new output: first run, retry, re-execution, resume, or edit |
| Attempt number | `agent_executions.attempt_no` | Every new execution, including executions with no output |

- Artifacts are never updated. Each new output creates a new version, and older versions are kept.
- An execution with no output increments `attempt_no` but not the artifact version.
- Provider retries inside one Discovery run are tool-level. They are recorded in the output's `attempts` field and are not new executions.
- Display form: `discovery-output.v1#3` (schema `v1`, artifact version 3).

### 12.3 Input schemas

```json
{
  "schema_version": "discovery-input.v1",
  "project_id": "uuid",
  "account_ref": "credential-ref-uuid",
  "source_vm_ids": ["vm-111", "vm-222"],
  "collection_mode": "LIVE",
  "inventory_import_ref": null,
  "collection": { "include_subnets": true, "timeout_seconds": 600, "provider_timeout_seconds": 30 },
  "communication_inputs": [
    { "from": "vm-111", "to": "vm-222", "protocol": "tcp", "port": 8080, "purpose": "app-api" }
  ],
  "no_communication_confirmed": false,
  "review_mode": "autonomous"
}
```

```json
{
  "schema_version": "source-design-input.v1",
  "discovery_ref": { "artifact_id": "uuid", "version": 3, "sha256": "hex" },
  "selected_vm_ids": ["vm-111", "vm-222"],
  "limits": { "max_resources": 5000, "max_xml_bytes": 10485760, "timeout_seconds": 30 },
  "allow_partial": false,
  "overlay": {
    "added_components": [
      {
        "id": "ovl-1",
        "kind": "network_storage",
        "name": "nas-01",
        "attributes": { "capacity_gb": 500 },
        "relations": [ { "type": "attached_to", "target": "virtual_guest:111" } ],
        "reason": "attachment is not discoverable"
      }
    ],
    "corrections": [
      { "resource_key": "virtual_guest:111", "field": "os_name", "value": "Ubuntu 20.04", "reason": "verified with owner" }
    ]
  }
}
```

```json
{
  "schema_version": "profile-mapping-input.v1",
  "source_design_ref": { "artifact_id": "uuid", "version": 1, "sha256": "hex" },
  "account_id": 123456,
  "selected_vm_ids": ["vm-111", "vm-222"],
  "facts": [
    { "resource_kind": "virtual_guest", "resource_id": "111", "boot_disk_id": "disk-1", "boot_mode": "bios" }
  ],
  "choices": [
    { "resource_id": "111", "intent": "balanced" }
  ]
}
```

```json
{
  "schema_version": "target-design-input.v1",
  "source_design_ref": { "artifact_id": "uuid", "version": 1, "sha256": "hex" },
  "profile_mapping_ref": { "artifact_id": "uuid", "version": 1, "sha256": "hex" },
  "discovery_ref": { "artifact_id": "uuid", "version": 3, "sha256": "hex" },
  "requirements": {
    "name": "customer-a-vpc",
    "access": "outbound_only",
    "placement": { "classic_datacenter": "dal10", "region": "us-south", "zone": "us-south-1" },
    "address_prefix": "10.240.0.0/24",
    "subnet_cidr": "10.240.0.0/26",
    "classic_cidrs": ["10.10.0.0/16"],
    "on_prem_cidrs": [],
    "ranges_reviewed": true,
    "public_workloads": [],
    "controls": "SG_ONLY",
    "ip_overrides": [ { "source_resource_id": "vm-111", "target_ip": "10.240.0.20" } ],
    "accepted_untranslated": []
  }
}
```

Editable fields (the only fields the input-edit API accepts, section 15.3):

| Input | Editable fields | Fixed by the system |
|---|---|---|
| `discovery-input.v1` | `collection.*`, `communication_inputs`, `no_communication_confirmed`; `collection_mode` and `inventory_import_ref` only through the import call (15.8) | `account_ref`, `source_vm_ids`, `review_mode` (from project mode) |
| `source-design-input.v1` | `overlay.*` | `discovery_ref`, `selected_vm_ids`, `limits`, `allow_partial` |
| `profile-mapping-input.v1` | `facts[]` (missing source attributes, boot disk and boot mode; cannot set a target profile), `choices[]` (profile intent per VM) | `account_id`, `selected_vm_ids`, refs |
| `target-design-input.v1` | `requirements.*` | Refs; `requirements.selected` and `account_id` |

- `no_communication_confirmed` is valid only when `communication_inputs` is empty and no flows are observed.
- `overlay` may add components and correct fields in a copy of the inventory used by Source Design. It never changes the Discovery artifact. Allowed `kind` values are the inventory resource kinds. Correctable `field`s are an allowlist (OS name and version, IP addresses, disk capacity, relations). Identity fields (`id`, account) cannot be corrected. Each item needs a `reason`, and the overlay is limited to 200 items.
- `choices[].intent` is `balanced` or `compute`. The default is `balanced`.
- `requirements.controls` is `SG_ONLY` (default) or `SG_AND_ACL`. Together with `access` it picks the recommended option in Autonomous mode.
- `requirements.ip_overrides` sets a specific target IP for a VM. `accepted_untranslated` lists firewall rule refs the operator accepts as not translated (12.7).

Missing required `requirements` produce `NEEDS_INPUT` and a `stage_decisions` row. The system never guesses a value.

### 12.4 Stage output: `stage-output.v1`

The stored form of `agent-result.v1` (section 3.4) plus the validation verdict. It is stored in `agent_executions` columns.

```json
{
  "schema_version": "stage-output.v1",
  "execution_id": "uuid",
  "stage": "DISCOVERY",
  "agent_id": "discovery-agent",
  "attempt_no": 2,
  "trigger": "AUTO_RETRY",
  "outcome": "BLOCKED",
  "failure_category": null,
  "summary": "Inventory collected; 1 blocker",
  "blockers": [
    {
      "code": "datacenter_unknown",
      "severity": "blocker",
      "category": "EVIDENCE_GAP",
      "resource_key": "storage:4455",
      "message": "Datacenter could not be established from provider facts",
      "resolvable_by": "ENGINEER",
      "evidence_ref": "ev-12"
    }
  ],
  "warnings": [],
  "output_schema": "discovery-output.v1",
  "output_artifact_ref": "artifact-uuid",
  "output_sha256": "hex",
  "validation_verdict": "REJECTED",
  "started_at": "2026-12-01T11:00:00Z",
  "completed_at": "2026-12-01T11:05:00Z"
}
```

| `outcome` (agent) | Meaning | Result artifact |
|---|---|---|
| `SUCCEEDED` | Finished with no blockers | Present |
| `BLOCKED` | Finished with blockers | Present, not accepted |
| `NEEDS_INPUT` | Cannot continue without operator facts | Maybe partial |
| `FAILED` | Tool or graph error, or no valid output | Absent |

`validation_verdict` (`ACCEPTED`, `REJECTED`, `NEEDS_INPUT`, `UNSUPPORTED`) is set by the Orchestrator and is the only acceptance signal.

Blocker object:

| Field | Values |
|---|---|
| `code` | Stable code, for example `datacenter_unknown`, `placement_conflict`, `missing_vlan`, `permission_denied` |
| `severity` | `blocker` or `warning` |
| `category` | `DECISION`, `MISSING_INFO`, `EXCEPTION`, `UNSUPPORTED`, `EVIDENCE_GAP` |
| `resource_key` | `kind:id`, optional |
| `message` | Allowlisted text only. No raw provider payloads, inventory values, or secrets |
| `resolvable_by` | `OPERATOR`, `ENGINEER`, or `SYSTEM` |
| `evidence_ref` | Optional |

Existing code mapping:

| Existing code | Category | Resolvable by |
|---|---|---|
| `permission_denied`, `credentials_rejected`, `invalid_api_key`, `identity_link_required` | `EXCEPTION` | `ENGINEER` |
| `provider_unavailable`, `provider_timeout`, `provider_transport_error` | `EXCEPTION` | `SYSTEM` (auto-retry, 17.3) |
| `deadline_exceeded`, `collection_cancelled`, `dependency_unavailable` | `EXCEPTION` | `OPERATOR` |
| `datacenter_unknown`, `missing_vlan`, `placement_conflict`, `storage_location_lookup_failed`, `evidence_incomplete` | `EVIDENCE_GAP` | `ENGINEER` |
| `invalid_inventory`, conflicting identities | `UNSUPPORTED` | `ENGINEER` |
| Missing `requirements`, missing profile `facts`, no communication evidence | `MISSING_INFO` | `OPERATOR` |
| `boot_disk_unknown`, `disk_capacity_unknown`, `network_evidence_missing` (readiness FAIL from missing facts) | `MISSING_INFO` | `OPERATOR` |
| `os_unsupported` (readiness FAIL) | `UNSUPPORTED` | `ENGINEER` |
| `ip_unmappable` (no free address in the subnet, or an invalid override) | `MISSING_INFO` | `OPERATOR` |
| `firewall_rule_untranslatable`, `sg_broad_rule_not_public` | `DECISION` | `OPERATOR` |
| `overlay_conflict` (overlay contradicts a verified identity, or references an unknown resource) | `MISSING_INFO` | `OPERATOR` |
| `inventory_import_invalid` | `MISSING_INFO` | `OPERATOR` |
| Profile `fallback` or access/placement choice | `DECISION` | `OPERATOR` |

### 12.5 Result schemas

| Schema | Content | Stored separately |
|---|---|---|
| `discovery-output.v1` | Section 5.3 fields plus `inventory`, `findings`, `analysis_status`, `rules_engine`, `attempts`, `review`, `collection_source` (`LIVE` or `IMPORT`) | None |
| `source-design-output.v1` | `review`, `input_hash`, `selected_vm_ids`, `topology`, `overlay_applied[]`, `findings`, artifact hashes | Diagram as `source-design-diagram` |
| `profile-mapping-output.v1` | `policy_version`, hashes, `mappings[]` (with `options[]`), `readiness[]`, `excluded_resources`, `findings`, `supplemental_facts` | None |
| `target-design-output.v1` | `status`, hashes, `requirements`, `rules[]`, `options[]`, `option_comparison[]`, `ip_mappings[]`, `recommended_option`, `warnings` | SVG per option as `target-design-diagram`; `security-group-policy.v1` as `security-group-policy` |

- `discovery-output.v1` extends the section 5.3 schema without changing the fields defined there.
- Companion artifacts are referenced by `{artifact_id, sha256}`. The Orchestrator re-hashes them during validation.
- `restricted` sensitivity applies to inventory-bearing artifacts (Discovery output, diagrams).

### 12.6 Storage mapping

| Data | Table | Key columns |
|---|---|---|
| Stage input | `artifacts` | `kind`, `version`, `origin`, `parent_artifact_id` |
| Stage output | `agent_executions` | `outcome`, `blockers`, `warnings`, `summary`, `validation_verdict`, `trigger`, `attempt_no` |
| Stage result and companions | `artifacts` | `kind`, `version`, `schema_name`, `sha256`, `created_by_execution_id` |
| Validation | `stage_validations` | `execution_id`, `artifact_id`, `verdict` |
| Acceptance | `stages` | `accepted_output_artifact_id` |
| Handoff | `handoffs` | Pinned artifact id, version, sha256, `selections` |

### 12.7 Content by agent

#### Discovery

| Collected | Tool | Notes |
|---|---|---|
| Compute: VMs and hardware with CPU, memory, disks, OS name and version | `classic.collect_inventory` | The selected VMs must be present |
| Network: VLANs, subnets, NIC IPs, gateways, routers | `classic.collect_inventory` with `include_subnets = true` | Each subnet must link to a VLAN |
| Firewalls and rules (order, action, protocol, ports, source and destination CIDR, status; up to 1000 per firewall) | `classic.collect_inventory` | Observed metadata, not verified traffic |
| Storage, load balancers, managed services | `classic.collect_inventory`, `ibmcloud.collect_managed_services` | |

Import fallback:

- `inventory-import.v1` holds `account_id`, `exported_at`, and an `inventory` in the same shape as `discovery-output.v1`.
- `discovery.import_inventory` normalizes and redacts it with the same rules as live collection. Analysis then runs unchanged. The output has `collection_source = IMPORT` and the warning `inventory_imported`.
- The import call is the operator's decision. Actor, reason, and sha256 are recorded. No live credential is used.
- An import must match the project's account scope and pass every Discovery invariant (13.2).

#### Source Design

- The topology is built from the Discovery inventory plus the overlay (12.3). Relations: VM to VLAN, VLAN to subnet, VM to IP, storage membership, and overlay relations.
- VM-to-storage attachment is not discoverable. It appears only through the overlay; otherwise the finding `storage_attachment_unverified` is raised.
- Overlay items and corrections are marked `origin: USER` in the topology, drawn with a distinct marker, and listed in `overlay_applied[]` with the resource key, field, before and after hashes, and reason.
- The result carries `selected_vm_ids`. The selected VMs and their VLANs, subnets, IPs, and storage are highlighted. The rest of the inventory stays in the topology.

#### Profile Mapping

Each VM gets a readiness assessment and a set of profile options.

```json
{
  "readiness": [
    {
      "resource_id": "vm-111",
      "score": 82,
      "status": "READY_WITH_WARNINGS",
      "checks": [
        { "category": "OS", "status": "PASS", "code": "os_supported" },
        { "category": "DISK", "status": "WARN", "code": "disk_capacity_unknown" },
        { "category": "BOOT", "status": "PASS", "code": "boot_disk_identified" },
        { "category": "NETWORK", "status": "PASS", "code": "network_evidence_complete" }
      ]
    }
  ],
  "mappings": [
    {
      "resource_id": "vm-111",
      "status": "mapped",
      "options": [
        { "intent": "balanced", "profile": "bx2-4x16", "vcpus": 4, "ram_gb": 16, "family": "Balanced" },
        { "intent": "compute", "profile": "cx2-4x8", "vcpus": 4, "ram_gb": 8, "family": "Compute" }
      ],
      "default_intent": "balanced"
    }
  ]
}
```

| Check | PASS | WARN | FAIL |
|---|---|---|---|
| `OS` | Name and version observed and in the supported-OS list | Observed, support not confirmed | Unknown or unsupported |
| `DISK` | Every disk has identity and capacity | Some capacities unknown | No disk observed |
| `BOOT` | Boot disk and boot mode identified (operator facts `boot_disk_id`, `boot_mode`) | Boot disk known, boot mode unknown | Boot disk unidentified |
| `NETWORK` | NIC with IP, VLAN, and subnet known | Subnet unknown | No NIC or IP |

- Scoring: PASS = 100, WARN = 50, FAIL = 0. Weights are `OS` 30, `DISK` 25, `BOOT` 25, `NETWORK` 20. The score is the weighted sum.
- Status: any FAIL gives `NOT_READY`, otherwise any WARN gives `READY_WITH_WARNINGS`, otherwise `READY`.
- Weights, the supported-OS list, and volume limits live in a versioned `rules/readiness.yaml`. Its hash is part of the input hash. The assessment uses only observed facts, the overlay, and operator facts. Nothing is inferred. The boot disk is never guessed.
- This assessment is the pre-migration check. It is separate from the post-migration `readiness-report.v1` that Migration Execution produces.
- `balanced` is the optimal catalog match (Balanced family). `compute` is the speed-oriented match (Compute family). If the catalog has no compute match for a VM, only `balanced` is listed, with the warning `compute_option_unavailable`.
- The selected intent is the approver's selection (15.9), else `choices[]`, else `default_intent`.

#### Target Design

IP mapping:

```json
{
  "ip_mappings": [
    {
      "source_resource_id": "vm-111",
      "source_ip": "10.10.1.11",
      "vlan_id": "1234",
      "target_workload_id": "vsi-1",
      "target_ip": "10.240.0.11",
      "method": "SEQUENTIAL"
    }
  ]
}
```

- `targetdesign.map_ips` assigns each selected VM a private address in `subnet_cidr`, in resource-id order, skipping the five addresses IBM reserves. `method` is `SEQUENTIAL` or `OVERRIDE` (from `requirements.ip_overrides`).
- Addresses must be unique, IPv4, inside the subnet, and not reserved. Otherwise the blocker is `ip_unmappable`.
- Classic public IPs are not mapped. Public access is planned through floating IPs on `public_workloads`.

Firewall rule conversion (`targetdesign.convert_firewall_rules`). It takes the observed rules of the firewalls attached to the selected VMs' VLANs or gateways:

| Classic rule | Security group result |
|---|---|
| Action allow | Allow rule |
| Action deny | Not translated. Listed in `untranslated[]`, because a security group has no deny rule |
| Protocol tcp, udp, icmp | Same protocol |
| Protocol any | All protocols, marked broad |
| Ports | `port_min` and `port_max` |
| Direction (observed) | `ingress` or `egress`. Unknown direction is not translated |
| Source or destination CIDR | The VM's own IP maps to its target IP through `ip_mappings`. Other CIDRs are kept. `0.0.0.0/0` is marked broad |
| Rule order | Ignored. Security group rules are an unordered allow list |
| Inactive status | Skipped, with a warning |

- Each rule in `security-group-policy.v1` gains `origin` (`FIREWALL_RULE`, `COMMUNICATION_REQUIREMENT`, or `OPERATOR`) and `source_rule_refs[]`. The policy gains `untranslated[]`. Port ranges use `port_min` and `port_max`. Identical rules from different sources are merged and keep every reference.
- `default_action` stays `deny`.
- A broad rule is allowed only for workloads in `public_workloads`. Otherwise the decision `sg_broad_rule_not_public` is opened.
- Untranslated rules need an operator decision. The refs are listed in `requirements.accepted_untranslated`. Otherwise the decision `firewall_rule_untranslatable` is opened.
- With no firewall rules and no communication requirements, the stage returns `MISSING_INFO`. A permissive policy is never written.

Design options:

| Dimension | Values |
|---|---|
| `access` | `outbound_only`: public gateway on the subnet, no floating IPs. `inbound_outbound`: floating IPs on `public_workloads`, gateway for the other workloads |
| `controls` | `SG_ONLY`: security group rules only. `SG_AND_ACL`: the same security group plus subnet ACL rules from `targetdesign.author_acl_policy` |

- Option ids are `<access>_<controls>` in lower case, for example `outbound_only_sg_acl`. `inbound_outbound` options exist only when `public_workloads` is non-empty.
- The security group policy is shared by all options. Only the ACL rules differ. ACL rules are stateless, so each allow rule gets its return-traffic rule, and the ACL ends with a default deny.
- `recommended_option` comes from `requirements.access` and `requirements.controls`.

```json
{
  "option_comparison": [
    {
      "option_id": "outbound_only_sg",
      "access": "outbound_only",
      "controls": "SG_ONLY",
      "public_gateway": true,
      "floating_ip_count": 0,
      "sg_rule_count": 6,
      "acl_rule_count": 0,
      "untranslated_rule_count": 1,
      "warnings": [],
      "recommended": true
    }
  ]
}
```

---

## 13. Output validation

The Orchestrator validates every stage output in both modes.

- Validation is deterministic and reads only database rows. It recomputes facts. Agent-reported review and analysis status are ignored as authority.
- Autonomous mode uses the validation verdict in place of the stage approval.
- Guided mode uses the same verdict, then waits for the stage approval.
- Terraform apply and MMM start always require explicit action approval, in both modes.

### 13.1 Pipeline

| Level | Check | Failure verdict |
|---|---|---|
| `SCHEMA` | Strict JSON for `schema_name`. Unknown fields and trailing data rejected. 64 MiB cap | `REJECTED` |
| `INTEGRITY` | Recompute sha256 of result and companions. Input hashes match pinned refs. Account and VM scope match the project | `REJECTED` |
| `INVARIANTS` | Stage rules (13.2) | `REJECTED`, `NEEDS_INPUT`, or `UNSUPPORTED` |
| `POLICY` | Policy version. Secret scan (no keys, tokens, passwords, Terraform state). `sensitivity` correct | `REJECTED` |

The pipeline stops at the first failing level and records the levels it ran.

### 13.2 Stage invariants

| Stage | Invariants (all required for `ACCEPTED`) |
|---|---|
| Discovery | `inventory_hash` matches a recomputation. All ten categories complete with consistent counts. `analysis_status = completed`. No blocker findings. `selected_vms` equals the project's `source_vm_ids`, and each VM exists with CPU, memory, disk, OS, VLAN, and IP facts. Subnets are collected and each links to a VLAN. Firewalls attached to the selected VMs' VLANs or gateways are present with their rules, or the warning `no_firewall_observed` is recorded. `communication_requirements` is non-empty and each item has an `evidence_ref`; otherwise `NEEDS_INPUT`. A partial inventory is never accepted. An import (`collection_source = IMPORT`) must pass the same checks, match the project's account scope, and carry the warning `inventory_imported`. |
| Source Design | `input_hash` equals the pinned Discovery hash. Diagram sha256 matches. Both pages present with all expected resource views. Each relationship appears exactly once. `review.artifact_hash` equals the artifact hash. Size within limits. No blocker findings. `selected_vm_ids` equals the project's, and each selected VM appears with its VLAN, subnet, IP, and storage membership. Every overlay item and correction is in `overlay_applied[]` and marked `origin: USER`, none changes an identity field, and the overlay hash is part of `input_hash`. |
| Profile Mapping | Pinned Source Design hash, `policy_version`, and `catalog_hash` match. Every selected VM has a mapping. `mapped` accepted. `fallback` accepted with a carried warning. `unresolved` gives `NEEDS_INPUT`. No blocker findings. Every selected VM has a readiness assessment, and the `readiness.yaml` hash matches. `NOT_READY` caused by missing facts gives `NEEDS_INPUT`; `os_unsupported` gives `UNSUPPORTED`. Every mapped VM has a `balanced` option, and its selected intent exists in `options[]`. `choices[]` reference only selected VMs. |
| Target Design | Pinned hashes match. `status` not blocked. `options[]` holds every `access` × `controls` combination the inputs allow, each passing its rules, with one `option_comparison[]` row per option. `recommended_option` exists in `options[]` and is recorded as `selected_option` unless an approver selects another (15.9). Each selected VM's workload profile equals the profile of its selected intent. `ip_mappings[]` has a valid entry for every selected VM. Plan shape is 1 VPC, 1 subnet, 1 SG, 2 VSIs. `ranges_reviewed = true`. CIDRs do not overlap each other or the declared Classic or on-prem CIDRs. `security-group-policy.v1` is `default_action = deny`. Every rule has an `origin` and `source_rule_refs`, and its source and destination are a selected VM, a declared CIDR, or (broad rules only) a public workload. Every Discovery `communication_requirement` is covered by a rule. Every untranslated firewall rule is in `untranslated[]` and in `requirements.accepted_untranslated`; otherwise `NEEDS_INPUT`. |

Failure precedence when several apply: `REJECTED` > `UNSUPPORTED` > `NEEDS_INPUT` > `ACCEPTED`.

| Failure type | Verdict |
|---|---|
| Malformed output, hash or scope mismatch, secret found | `REJECTED` |
| Missing operator facts or a required operator decision | `NEEDS_INPUT` |
| Conflicting identities or placement, or an evidence gap an operator cannot fix | `UNSUPPORTED` |

### 13.3 Verdict actions

| Verdict | Stage state | Next step |
|---|---|---|
| `ACCEPTED`, Autonomous | `OUTPUT_SUBMITTED` → `COMPLETED` | Set `accepted_output_artifact_id`, write handoffs with `stage_approval_id = null`, start next stage |
| `ACCEPTED`, Guided | `OUTPUT_SUBMITTED` → `AWAITING_APPROVAL` | Wait for approval of the exact version and sha256 |
| `REJECTED` | `VALIDATION_FAILED` → `FAILED` | Diagnosis and controlled retry (17.3). No self-fix |
| `NEEDS_INPUT` | `AWAITING_INPUT` | Open `stage_decisions`, pause (17.2) |
| `UNSUPPORTED` | `BLOCKED_ESCALATION` | Open escalation (17.4) |

Every transition writes an `audit_events` row in the same transaction.

### 13.4 Validation report: `stage-validation-report.v1`

```json
{
  "schema_version": "stage-validation-report.v1",
  "validation_id": "uuid",
  "execution_id": "uuid",
  "stage": "TARGET_DESIGN",
  "artifact_id": "uuid",
  "artifact_version": 2,
  "artifact_sha256": "hex",
  "validator_version": "stage-validator.v1",
  "policy_version": "stage-validation-policy.v1",
  "execution_mode": "AUTONOMOUS",
  "levels": [
    { "level": "SCHEMA", "status": "PASS" },
    { "level": "INTEGRITY", "status": "PASS" },
    {
      "level": "INVARIANTS",
      "status": "FAIL",
      "checks": [
        { "id": "td.sg.default_deny", "status": "PASS" },
        { "id": "td.sg.matches_communication", "status": "FAIL", "blocker_code": "sg_rule_without_evidence" }
      ]
    }
  ],
  "verdict": "REJECTED",
  "acceptance": "NONE",
  "created_at": "2026-12-01T11:06:00Z"
}
```

- `acceptance` is `SYSTEM` (Autonomous accepted), `PENDING_APPROVAL` (Guided), or `NONE`.
- Check ids use the prefixes `disc.`, `sd.`, `pm.`, `td.`.

### 13.5 Mode comparison

| Step | Guided | Autonomous |
|---|---|---|
| Run, store result, validate | Yes | Yes |
| Stage approval | Required | Replaced by `ACCEPTED` verdict |
| Handoff `stage_approval_id` | Set | `null` |
| Pause on missing info, decision, or exception | Yes | Yes |
| Escalation on unsupported cases | Yes | Yes |
| Profile intent per VM | Approver selects with the approval, else `choices[]`, else `balanced` | `choices[]`, else `balanced` |
| Target Design option | Approver selects with the approval, else `recommended_option` | `recommended_option` |
| Selections recorded in | `handoffs.selections` (`source`: `APPROVER`, `INPUT`, or `DEFAULT`) | `handoffs.selections` (`source`: `INPUT` or `DEFAULT`) |
| Terraform and MMM action approvals | Required | Required |

---

## 14. Database

Follows section 5 conventions: `tenant_id` with RLS on every new row, JSONB for structured data.

### 14.1 New tables

#### `stage_validations`

One row per validation of one execution's result. Append-only.

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | Validation id |
| tenant_id / project_id | UUID | RLS |
| stage_id / execution_id | UUID FK | |
| artifact_id | UUID FK | Validated result |
| artifact_sha256 | TEXT | Validated hash |
| validator_version / policy_version | TEXT | |
| verdict | TEXT | `ACCEPTED` / `REJECTED` / `NEEDS_INPUT` / `UNSUPPORTED` |
| acceptance | TEXT | `SYSTEM` / `PENDING_APPROVAL` / `NONE` |
| report | JSONB | `stage-validation-report.v1` |
| created_at | TIMESTAMPTZ | |

#### `stage_decisions`

Open questions that pause a stage.

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | |
| tenant_id / project_id | UUID | RLS |
| stage_id / execution_id | UUID | Execution that raised it |
| kind | TEXT | `DECISION` / `MISSING_INFO` / `EXCEPTION` |
| code | TEXT | Blocker code |
| prompt | TEXT | Operator text, no secrets |
| answer_schema | JSONB | Schema the answer must satisfy |
| resolvable_by | TEXT | `OPERATOR` / `ENGINEER` |
| status | TEXT | `OPEN` → `ANSWERED` / `CANCELLED` / `SUPERSEDED` |
| answer_artifact_id | UUID NULL | Input version created by the answer |
| answered_by / answered_at | UUID / TIMESTAMPTZ NULL | |
| created_at | TIMESTAMPTZ | |

#### `tool_invocations`

One row per Gateway call.

| Column | Type | Notes |
|---|---|---|
| id | UUID PK | Invocation id |
| tenant_id / project_id | UUID | RLS |
| execution_id | UUID FK | |
| agent_id / tool_name / profile | TEXT | |
| status | TEXT | `SUCCEEDED` / `FAILED` / `REJECTED` |
| payload_sha256 | TEXT | |
| payload_ref / result_ref | TEXT NULL | |
| error_code | TEXT NULL | Safe code only |
| duration_ms | INT | |
| started_at | TIMESTAMPTZ | |

### 14.2 Additive columns on existing tables

| Table | Column | Type | Notes |
|---|---|---|---|
| `agent_executions` | trigger | TEXT | `INITIAL` / `AUTO_RETRY` / `RETRY` / `RE_EXECUTION` / `EDIT` / `RESUME` |
| | outcome | TEXT NULL | `SUCCEEDED` / `BLOCKED` / `NEEDS_INPUT` / `FAILED` |
| | output_schema | TEXT NULL | |
| | blockers, warnings | JSONB | Blocker objects (12.4) |
| | summary | TEXT NULL | |
| | failure_category | TEXT NULL | Safe category |
| | validation_verdict | TEXT NULL | Copied from `stage_validations` |
| | supersedes_execution_id | UUID NULL | |
| | task_id | UUID NULL | |
| | fencing_token | BIGINT | Token held by the worker |
| `artifacts` | origin | TEXT | `AGENT` / `USER_EDIT` / `ENGINEER_RESOLUTION` |
| | parent_artifact_id | UUID NULL | Previous version |
| `stages` | state_version | INT | Optimistic concurrency |
| | pause_reason | TEXT NULL | `DECISION` / `MISSING_INFO` / `EXCEPTION` |
| `handoffs` | status | TEXT | `ACTIVE` / `SUPERSEDED` |
| | superseded_by_handoff_id | UUID NULL | |
| | selections | JSONB NULL | Selected profile intents and `selected_option`, with `source` (`APPROVER` / `INPUT` / `DEFAULT`) |

New state values: stage `AWAITING_INPUT`; execution `INTERRUPTED` (17.5).

### 14.3 Constraints

| Rule | Enforced by |
|---|---|
| Artifact versions unique per kind | `UNIQUE (project_id, kind, version)`, next version taken in the insert transaction |
| Artifacts immutable | No `UPDATE` or `DELETE` grant to the application role on artifact payloads |
| One running execution per stage | Partial unique index on `agent_executions (stage_id) WHERE state = 'RUNNING'` |
| Attempt numbers unique per stage | `UNIQUE (stage_id, attempt_no)` |
| Stale workers cannot write | `fencing_token` checked on `artifact.write` and state transitions |
| One accepted artifact per stage | `stages.accepted_output_artifact_id` |
| No lost updates | `UPDATE … WHERE id = ? AND state_version = ?` |
| One active handoff per producer → consumer | Partial unique index on `handoffs (project_id, from_stage, to_stage) WHERE status = 'ACTIVE'` |

### 14.4 ER extension

```mermaid
erDiagram
  STAGES ||--o{ AGENT_EXECUTIONS : runs
  AGENT_EXECUTIONS ||--o{ STAGE_VALIDATIONS : validated_by
  AGENT_EXECUTIONS ||--o{ TOOL_INVOCATIONS : calls
  AGENT_EXECUTIONS ||--o{ STAGE_DECISIONS : raises
  STAGES ||--o{ STAGE_DECISIONS : pauses
  ARTIFACTS ||--o{ STAGE_VALIDATIONS : subject
  ARTIFACTS ||--o| ARTIFACTS : parent_version
  STAGES }o--o| ARTIFACTS : accepted_output
  HANDOFFS }o--|| ARTIFACTS : pins
```

### 14.5 Artifact kinds

| Kind | Schema | Written by |
|---|---|---|
| `<stage>-input` (four stages) | `<stage>-input.v1` | Orchestrator, edit API |
| `inventory-import` | `inventory-import.v1` | Import API (15.8) |
| `discovery-output`, `source-design-output`, `profile-mapping-output`, `target-design-output` | `<stage>-output.v1` | Agent via `artifact.write` |
| `source-design-diagram` | `.drawio` (BYTEA) | Agent |
| `target-design-diagram` | SVG per option (BYTEA) | Agent |
| `security-group-policy` | `security-group-policy.v1` | Target Design agent |
| `failure-diagnosis` | `failure-diagnosis.v1` | Failure router |
| `engineer-handoff` | `engineer-handoff.v1` | Orchestrator |

---

## 15. API

All endpoints are under `/v1` and follow section 4 (JWT, JSON, `X-Request-Id`, error shape). `{stage}` is `discovery`, `source_design`, `profile_mapping`, `target_design`, or `migration_execution`.

### 15.1 Conventions

- Mutating calls accept `Idempotency-Key`. Same key with a different body returns `conflict`.
- Mutating stage calls carry `expected_stage_version` (`stages.state_version`). A mismatch returns `409 conflict` with issue `stage_version_mismatch`.
- Guided `POST …/approve` requires the latest verdict for that exact version to be `ACCEPTED`. Otherwise `409 conflict`. The body may carry `selections` (15.9).
- Autonomous `POST …/approve` returns `409 conflict` with issue `not_applicable_in_autonomous_mode`.
- Responses never contain credentials, tokens, or Terraform state.

### 15.2 Read endpoints

| Method | Path | Returns |
|---|---|---|
| GET | `/v1/projects/{id}/stages/{stage}` | State, `state_version`, current execution, accepted artifact, open blockers and decisions, latest and accepted input versions |
| GET | `/v1/projects/{id}/stages/{stage}/executions` | Executions: `attempt_no`, `trigger`, `outcome`, `validation_verdict`, times |
| GET | `/v1/projects/{id}/stages/{stage}/executions/{eid}` | `stage-output.v1` record |
| GET | `/v1/projects/{id}/stages/{stage}/executions/{eid}/result` | Result artifact (`?companion=diagram` or `?companion=sg-policy` for companions) |
| GET | `/v1/projects/{id}/stages/{stage}/validation` | Latest `stage-validation-report.v1` (`?execution_id=` for earlier) |
| GET | `/v1/projects/{id}/stages/{stage}/artifacts` | Input and result versions with `origin`, `parent_artifact_id`, sha256 |

### 15.3 Edit stage input

#### `PUT /v1/projects/{id}/stages/{stage}/input`

Creates a new input version. Does not start the stage.

Request:

```json
{
  "expected_stage_version": 7,
  "base_artifact_version": 2,
  "patch": {
    "communication_inputs": [
      { "from": "vm-111", "to": "vm-222", "protocol": "tcp", "port": 8080, "purpose": "app-api" }
    ]
  },
  "reason": "traffic confirmed with application owner",
  "then_rerun": false
}
```

Response `201`:

```json
{
  "artifact_id": "artifact-uuid",
  "version": 3,
  "sha256": "hex",
  "origin": "USER_EDIT",
  "parent_artifact_id": "artifact-uuid-v2",
  "stage_state": "AWAITING_INPUT",
  "state_version": 8
}
```

Rules:

- `patch` is merged onto `base_artifact_version`. Only editable fields (12.3) are accepted. Anything else returns `validation_failed`.
- Allowed when the stage is `READY`, `AWAITING_INPUT`, `AWAITING_APPROVAL`, `VALIDATION_FAILED`, `FAILED`, or `COMPLETED`. Not allowed while `RUNNING` or `OUTPUT_SUBMITTED`.
- Editing a `COMPLETED` stage leaves its accepted result unchanged until a re-execution. Until then, `latest_input_version` differs from `accepted_input_version`.
- `then_rerun = true` performs the edit and the re-execution in one transaction.
- Each edit writes an audit row with actor, reason, changed field names, and before and after hashes.
- If a `terraform_apply` approval is `GRANTED` or `CONSUMED`, the call returns `409 recovery_required` and an escalation is opened.
- Not supported in Phase 1 (escalate instead): overriding a target profile, changing the VM list, editing a result artifact or diagram directly. Corrections to discovered facts go through the Source Design `overlay` (12.3).

### 15.4 Re-execute a stage

#### `POST /v1/projects/{id}/stages/{stage}/rerun`

Request:

```json
{
  "expected_stage_version": 8,
  "input_artifact_version": 3,
  "reason": "operator added traffic evidence"
}
```

Response `202`:

```json
{
  "execution_id": "exec-uuid",
  "attempt_no": 4,
  "trigger": "RE_EXECUTION",
  "input_artifact_version": 3,
  "invalidated_stages": ["SOURCE_DESIGN", "PROFILE_MAPPING", "TARGET_DESIGN"]
}
```

- `input_artifact_version` defaults to the latest version.
- Allowed from `READY`, `COMPLETED`, `AWAITING_APPROVAL`, `VALIDATION_FAILED`, or `FAILED`. Not from `RUNNING`.
- Old executions and artifacts are kept.
- Downstream invalidation follows 16.5. In Autonomous mode, invalidated stages advance again after acceptance. In Guided mode, each waits for approval.
- The `terraform_apply` restriction in 15.3 applies here too.

Retries of failed executions use `POST …/tasks/{task_id}/retry` (section 4.5) and the rules in 16.4.

### 15.5 Decisions

| Method | Path | Purpose |
|---|---|---|
| GET | `/v1/projects/{id}/decisions?status=OPEN` | Open decisions with `answer_schema` |
| GET | `/v1/projects/{id}/decisions/{decision_id}` | One decision |
| POST | `/v1/projects/{id}/decisions/{decision_id}/answer` | Answer |

Request:

```json
{
  "expected_stage_version": 7,
  "answer": { "no_communication_confirmed": true },
  "comment": "confirmed with application owner"
}
```

- `DECISION` and `MISSING_INFO` answers are input edits. The server creates a new input version (`origin = USER_EDIT`) and links it in `answer_artifact_id`.
- `EXCEPTION` answers are `{ "action": "RETRY" }`, `{ "action": "ESCALATE" }`, or (Discovery only) `{ "action": "IMPORT", "import_artifact_id": "uuid" }`. `RETRY` records a `retry` action approval (Approver role). `ESCALATE` opens an escalation (17.4). `IMPORT` uses an artifact created by the import call (15.8) and re-runs Discovery in `IMPORT` mode.
- When the last open decision of a stage is answered, the stage resumes automatically (`trigger = EDIT`).
- `ENGINEER` decisions are answered only through the escalation decision endpoint (section 4.6). Answering them here returns `403 forbidden`.

### 15.6 Resume

#### `POST /v1/projects/{id}/resume`

Manual recovery. The Orchestrator also resumes automatically after a restart (17.5).

Dry run: `POST /v1/projects/{id}/resume?plan=true`

```json
{
  "resume_from_stage": "PROFILE_MAPPING",
  "actions": [
    { "stage": "DISCOVERY", "action": "VERIFY_DIGEST", "status": "OK" },
    { "stage": "SOURCE_DESIGN", "action": "VERIFY_DIGEST", "status": "OK" },
    { "stage": "PROFILE_MAPPING", "action": "REVALIDATE_STORED_OUTPUT", "execution_id": "exec-uuid" }
  ],
  "blocked_by": []
}
```

Action values: `VERIFY_DIGEST`, `REVALIDATE_STORED_OUTPUT`, `RERUN_STAGE`, `WAIT_DECISION`, `WAIT_APPROVAL`, `WAIT_ESCALATION`. A digest mismatch returns `409 recovery_required` and moves the project to `RECOVERY_REQUIRED`.

### 15.7 RBAC

| Endpoint group | Project Operator | Approver | Engineer | Tenant Admin | Auditor |
|---|:-:|:-:|:-:|:-:|:-:|
| Read stage, executions, validation metadata | Yes | Yes | Yes | Yes | Yes |
| Read `restricted` result payloads | Yes | Yes | Yes | No | No (metadata and hashes only) |
| `PUT …/input`, `POST …/rerun`, `POST …/resume` | Yes | No | Yes | No | No |
| Answer `DECISION` / `MISSING_INFO` | Yes | No | Yes | No | No |
| Answer `EXCEPTION` with `RETRY` | No | Yes | No | No | No |
| Answer `EXCEPTION` with `IMPORT`; `POST …/import` | Yes | No | Yes | No | No |
| `POST …/approve` (Guided) | No | Yes | No | No | No |
| Escalation decisions (section 4.6) | No | No | Yes | No | No |

Frozen tenants (`FROZEN`) reject all mutating calls.

### 15.8 Import inventory (Discovery fallback)

#### `POST /v1/projects/{id}/stages/discovery/import`

Request:

```json
{
  "expected_stage_version": 5,
  "inventory_import": {
    "schema_version": "inventory-import.v1",
    "account_id": 123456,
    "exported_at": "2026-12-01T09:00:00Z",
    "inventory": { }
  },
  "reason": "live collection blocked by permissions",
  "then_rerun": true
}
```

Response `201`:

```json
{
  "import_artifact_id": "artifact-uuid",
  "import_version": 1,
  "sha256": "hex",
  "input_artifact_version": 4,
  "stage_state": "READY",
  "state_version": 6
}
```

- The call creates an `inventory-import` artifact and a new `discovery-input` version with `collection_mode = IMPORT` and `inventory_import_ref` set. `then_rerun = true` also starts Discovery.
- Same schema, size, and redaction rules as live collection. `account_id` must match the project's account scope, otherwise `validation_failed`.
- Allowed in the same stage states as an input edit (15.3), with the same `terraform_apply` restriction.
- A switch back to live collection is an input edit that sets `collection_mode = LIVE`.

### 15.9 Approve with selections (Guided)

`POST /v1/projects/{id}/stages/{stage}/approve` (section 4.3) accepts an optional `selections` object for Profile Mapping and Target Design:

```json
{
  "artifact_id": "artifact-uuid",
  "artifact_version": 2,
  "artifact_sha256": "hex",
  "selections": {
    "profile_intents": [
      { "resource_id": "vm-111", "intent": "compute" },
      { "resource_id": "vm-222", "intent": "balanced" }
    ],
    "selected_option": "inbound_outbound_sg_acl"
  }
}
```

- `profile_intents` applies to Profile Mapping and `selected_option` to Target Design. Each value must exist in the approved artifact's `options[]`, otherwise `validation_failed`.
- The approved artifact is unchanged. The Orchestrator copies `selections` into `handoffs.selections` with `source = APPROVER`, and the audit row `STAGE_APPROVED` records them.
- Omitted fields fall back to `choices[]` or `requirements`, then to the defaults (`balanced`, `recommended_option`).
- Downstream stages read the selection from the handoff. Target Design sizes each VSI from the selected intent, and Migration Execution reads `selected_option` from the Target Design handoff.
- In Autonomous mode there is no approval. The Orchestrator writes the handoff with `source = INPUT` or `DEFAULT`.

---

## 16. Execution protocol

### 16.1 Execution sequence

```mermaid
sequenceDiagram
  participant O as Orchestrator
  participant DB as PostgreSQL
  participant A as Stage agent
  participant G as Tool Gateway
  participant T as Core or platform tool
  participant V as Stage validator

  O->>DB: claim task, create execution (attempt_no, trigger, fencing_token), stage RUNNING
  O->>A: Run(execution envelope)
  A->>G: context.get, artifact.read (accepted refs)
  A->>G: core tool calls
  G->>DB: tool_invocations row
  G->>T: deterministic call
  T-->>G: result (scratch ref)
  G-->>A: ToolResult
  A->>G: artifact.write (companions, then result)
  G->>DB: insert artifact (next version, sha256, fencing check)
  A-->>O: result envelope
  O->>DB: store stage output, stage OUTPUT_SUBMITTED
  O->>V: validate
  V->>DB: insert stage_validations
  alt ACCEPTED, Autonomous
    O->>DB: set accepted artifact, write handoffs, stage COMPLETED
    O->>O: start next stage
  else ACCEPTED, Guided
    O->>DB: stage AWAITING_APPROVAL
  else NEEDS_INPUT, UNSUPPORTED, REJECTED
    O->>DB: AWAITING_INPUT, BLOCKED_ESCALATION, or VALIDATION_FAILED
  end
```

### 16.2 Stage state machine

```mermaid
stateDiagram-v2
  [*] --> NOT_STARTED
  NOT_STARTED --> READY: upstream accepted
  READY --> RUNNING: start
  RUNNING --> OUTPUT_SUBMITTED: result stored
  RUNNING --> FAILED: agent or tool error
  RUNNING --> AWAITING_INPUT: agent needs input
  RUNNING --> RECOVERY_REQUIRED: digest or lease conflict
  OUTPUT_SUBMITTED --> COMPLETED: ACCEPTED, Autonomous
  OUTPUT_SUBMITTED --> AWAITING_APPROVAL: ACCEPTED, Guided
  OUTPUT_SUBMITTED --> VALIDATION_FAILED: REJECTED
  OUTPUT_SUBMITTED --> AWAITING_INPUT: NEEDS_INPUT
  OUTPUT_SUBMITTED --> BLOCKED_ESCALATION: UNSUPPORTED
  AWAITING_APPROVAL --> APPROVED: approve
  APPROVED --> COMPLETED
  AWAITING_INPUT --> RUNNING: decisions answered
  FAILED --> READY: retry approved
  VALIDATION_FAILED --> READY: retry approved
  BLOCKED_ESCALATION --> READY: resolved with new input
  RECOVERY_REQUIRED --> READY: recovered
  COMPLETED --> READY: invalidated or re-executed
```

A stage starts only when every upstream stage it consumes is `COMPLETED` and none of them is running, paused, awaiting approval, or being re-executed.

### 16.3 Envelope fields

Optional fields added to `agent-execution.v1` (existing fields unchanged):

| Field | Use |
|---|---|
| `trigger` | `INITIAL`, `AUTO_RETRY`, `RETRY`, `RE_EXECUTION`, `EDIT`, or `RESUME` |
| `fencing_token` | Sent with every Gateway call. A stale worker is rejected |
| `input_artifact_version` | Exact pinned input |
| `supersedes_execution_id` | Execution this one replaces |

Result status set by the result-envelope builder:

| Condition | `status` | Stored `outcome` |
|---|---|---|
| Result written, no blockers | `COMPLETED` | `SUCCEEDED` |
| Result written, blocker category `EVIDENCE_GAP`, `UNSUPPORTED`, or `EXCEPTION` | `COMPLETED` | `BLOCKED` |
| Blocker category `DECISION` or `MISSING_INFO` | `COMPLETED` | `NEEDS_INPUT` |
| Tool or graph error, no valid result | `FAILED` | `FAILED` |

- The Orchestrator's runner extends the task lease while `Run` is active.
- Deadlines: Discovery 10 minutes (provider request 30 s), Source Design 30 s, other stages from tenant policy.
- On timeout or cancel, the execution is `FAILED` with `failure_category` `TIMEOUT` or `CANCELLED`. Facts already collected are kept as a result artifact with safe diagnostics.

### 16.4 Triggers

| Event | `trigger` | Started by | Input version | Downstream effect |
|---|---|---|---|---|
| First run | `INITIAL` | Orchestrator (Autonomous) or operator start (Guided) | Latest | None |
| Transient failure | `AUTO_RETRY` | Orchestrator, read-only stages only, max 2 | Same | None |
| Failure after diagnosis | `RETRY` | Operator, with `retry` approval | Same | Invalidate if accepted result changes |
| Operator changes input | `RE_EXECUTION` | Operator (`rerun`) | Chosen | Invalidate if accepted result changes |
| Decision answered | `EDIT` | Orchestrator | New, from the answer | Invalidate if accepted result changes |
| Engineer resolves escalation | `EDIT` | Orchestrator | New, `ENGINEER_RESOLUTION` | Invalidate if accepted result changes |
| Interrupted run recovered | `RESUME` | Orchestrator or operator | Same | None |

- Mutations (Terraform apply, MMM start) never retry automatically.
- If a re-run produces the same sha256 as the accepted artifact, nothing downstream is invalidated.
- Auto-retry limits per failure class and stage come from tenant policy (17.3).

### 16.5 Downstream invalidation

Consumers: Source Design ← Discovery; Profile Mapping ← Source Design; Target Design ← Discovery, Source Design, Profile Mapping; Migration Execution ← Target Design.

When a new accepted result for stage S has a different sha256, one transaction:

1. Marks handoffs from S, and transitively from affected stages, `SUPERSEDED`.
2. For each affected consumer: clears `accepted_output_artifact_id`, sets `READY` if all its upstream stages are `COMPLETED` (otherwise `NOT_STARTED`).
3. Cancels any running execution of the consumer and bumps its fencing token.
4. Marks its `OPEN` decisions `SUPERSEDED`.
5. Marks its granted stage approvals `REVOKED`.
6. Supersedes unapplied Migration Execution outputs (for example a `terraform-plan`) and revokes their action approvals.
7. Writes one audit row per change.

Old artifacts, validations, and executions are kept. If `terraform_apply` is `GRANTED` or `CONSUMED`, invalidation is not attempted; the request returns `recovery_required` (15.3).

### 16.6 Node sequences per agent

| Agent | Tool calls in order | Writes |
|---|---|---|
| Discovery, `LIVE` | `artifact.read` → `classic.validate_account` → `classic.collect_inventory` → `ibmcloud.collect_managed_services` → `discovery.analyze_evidence` → `discovery.derive_communication` → `artifact.write` | `discovery-output` |
| Discovery, `IMPORT` | `artifact.read` (input, `inventory-import`) → `discovery.import_inventory` → `discovery.analyze_evidence` → `discovery.derive_communication` → `artifact.write` | `discovery-output` |
| Source Design | `artifact.read` → `sourcedesign.apply_overlay` → `sourcedesign.build_topology` → `sourcedesign.render_diagram` → `artifact.write` ×2 | `source-design-diagram`, `source-design-output` |
| Profile Mapping | `artifact.read` → `profilemapping.map_profiles` → `profilemapping.score_readiness` → `artifact.write` | `profile-mapping-output` |
| Target Design | `artifact.read` ×4 → `targetdesign.map_ips` → `targetdesign.convert_firewall_rules` → `targetdesign.author_sg_policy` → `targetdesign.generate_options` → `targetdesign.author_acl_policy` → `artifact.write` ×3 or more | `target-design-diagram`, `security-group-policy`, `target-design-output` |

- Companion artifacts are written before the result, so the result can reference their ids and hashes.
- The result envelope is built in-process after the last `artifact.write`.
- Discovery saves facts collected before a failure, marks the run failed or blocked, and never accepts it.
- `discovery.derive_communication` uses only observed evidence and operator `communication_inputs`. With neither, it returns no requirements and a `MISSING_INFO` blocker.
- `targetdesign.author_sg_policy` produces `default_action = deny` with the converted firewall rules plus one rule per communication requirement (12.7). With neither, it raises a blocker instead of writing a permissive policy.
- `targetdesign.generate_options` builds one option per `access` × `controls` combination. `targetdesign.author_acl_policy` fills the ACL rules of the `SG_AND_ACL` options from the shared security group policy.
- `sourcedesign.apply_overlay` works on a copy of the Discovery inventory. The Discovery artifact is never modified.

---

## 17. Orchestration Layer duties

| Duty | Mechanism | Section |
|---|---|---|
| Record every approval, output, and change | Audit row in the same transaction as each change | 17.1 |
| Pause on decisions, missing information, exceptions | `AWAITING_INPUT` and `stage_decisions` | 17.2 |
| Route failures for diagnosis and controlled retry | Failure router and `failure-diagnosis.v1` | 17.3 |
| Hand unsupported cases to engineers | `engineering_escalations` and `engineer-handoff.v1` | 17.4 |
| Resume from the correct stage | Lease sweeper, resume plan, digest checks | 17.5 |

### 17.1 Records

| What | Record |
|---|---|
| Approvals | `approvals` row and audit row |
| Stage output | `agent_executions` columns and result artifact |
| Validation | `stage_validations` row |
| Input changes (edit, decision answer, engineer resolution) | New `<stage>-input` version with `origin`, `parent_artifact_id`, and audit row |
| Handoffs and supersession | `handoffs` rows and audit row |
| Tool calls and rejections | `tool_invocations` row; rejections also audited |
| Stage and project state changes | Audit row with before and after state |

| Event type | When |
|---|---|
| `EXECUTION_STARTED`, `EXECUTION_COMPLETED`, `EXECUTION_FAILED` | Run lifecycle |
| `OUTPUT_SUBMITTED`, `VALIDATION_RECORDED` | Result stored and validated |
| `STAGE_AUTO_ACCEPTED` | Autonomous `ACCEPTED` |
| `STAGE_APPROVED`, `STAGE_APPROVAL_REVOKED` | Guided approval and revocation |
| `HANDOFF_CREATED`, `HANDOFF_SUPERSEDED` | Handoff history |
| `INPUT_EDITED` | Edit or decision answer, with field names and before and after hashes |
| `DECISION_OPENED`, `DECISION_ANSWERED` | Pause and answer |
| `STAGE_PAUSED`, `STAGE_RESUMED` | `AWAITING_INPUT` entry and exit |
| `AUTO_RETRY_SCHEDULED`, `RETRY_APPROVED` | Retry path |
| `FAILURE_DIAGNOSED` | Failure router result |
| `ESCALATION_OPENED`, `ESCALATION_RESOLVED` | Engineer path |
| `EXECUTION_INTERRUPTED`, `RUN_RESUMED`, `DIGEST_MISMATCH` | Recovery |
| `TOOL_REJECTED` | Gateway denied a call |

- Audit rows are append-only and hold hashes, ids, and field names only.
- `GET /v1/projects/{id}/history` returns these events.

### 17.2 Pause

| Pause kind | Trigger | Resolved by | Resume |
|---|---|---|---|
| `DECISION` | Operator choice needed | Operator | Answer creates input version and new execution (`EDIT`) |
| `MISSING_INFO` | Required fields or facts absent | Operator | Same as `DECISION` |
| `EXCEPTION` | Failure retry alone will not fix, or auto-retries exhausted | Approver (retry) or escalation | `RETRY` answer creates new execution; `ESCALATE` goes to 17.4; Discovery only: `IMPORT` runs Discovery on an uploaded inventory (15.8) |

- An `NEEDS_INPUT` verdict or `EXCEPTION` class sets the stage to `AWAITING_INPUT` with `pause_reason`.
- One `stage_decisions` row is opened per blocker, each with an `answer_schema` limited to editable fields.
- Downstream stages do not start. The project stays `IN_PROGRESS`.
- The stage resumes only when all its decisions are `ANSWERED` or `SUPERSEDED`.
- No time limit and no default answer in Phase 1.

### 17.3 Failure routing

A deterministic failure router in the Orchestrator classifies each failed or rejected execution. It uses no LLM and no tool calls. Output is a `failure-diagnosis.v1` artifact:

```json
{
  "schema_version": "failure-diagnosis.v1",
  "execution_id": "uuid",
  "stage": "DISCOVERY",
  "failure_class": "TRANSIENT",
  "codes": ["provider_timeout"],
  "recommended_action": "AUTO_RETRY",
  "history": [ { "attempt_no": 1, "trigger": "INITIAL", "failure_category": "provider_timeout" } ],
  "evidence_refs": [],
  "created_at": "2026-12-01T11:06:00Z"
}
```

| Class | Codes | Auto retry | Routed to |
|---|---|---|---|
| `TRANSIENT` | `provider_unavailable`, `provider_timeout`, `provider_transport_error` | Yes, max 2 | `EXCEPTION` pause after limit |
| `ACCESS` | `invalid_api_key`, `credentials_rejected`, `identity_link_required`, `permission_denied` | Never | `EXCEPTION` pause |
| `DEADLINE` | `deadline_exceeded`, `collection_cancelled`, `dependency_unavailable` | Never | `EXCEPTION` pause |
| `LIMIT` | `collection_limit` | Never | Escalate |
| `INVALID_DATA` | `invalid_input`, `evidence_invalid`, conflicting identities | Never | Escalate |
| `ANALYSIS` | `analysis_failed`, or any unclassified failure | Never | Escalate |
| `INVALID_OUTPUT` | Verdict `REJECTED` | Never | Engineer review, then `RETRY` |

- Auto retry applies only to `TRANSIENT` failures on the four read-only stages, with the same input version and tenant-policy backoff. It is recorded as `AUTO_RETRY` with an audit row. It is not an approval.
- The auto-retry counter is separate from provider retries inside one Discovery run.
- All other retries need an operator `retry` approval that pins the execution id and input version.
- Mutations never retry automatically.
- No automatic fix of invalid output.

### 17.4 Escalation

1. Open an `engineering_escalations` row (section 5.2) with `source_stage`, `affected_resource_ids` from blocker `resource_key`s, `category`, `description`, `evidence_refs` (result, validation report, diagnosis), and `assigned_engineering_role`.
2. Write `engineer-handoff.v1`:

```json
{
  "schema_version": "engineer-handoff.v1",
  "project_id": "uuid",
  "stage": "DISCOVERY",
  "status": "BLOCKED_ESCALATION",
  "reason": "datacenter_unknown on 2 storage resources",
  "next_step": "Provide verified placement or confirm exclusion; submit a new input version",
  "artifact_refs": ["result-uuid", "validation-uuid", "diagnosis-uuid"],
  "escalation_id": "uuid"
}
```

3. Set the stage and project to `BLOCKED_ESCALATION`. Downstream stages stay closed.

Engineer decisions (section 4.6):

| Decision | Effect |
|---|---|
| `RESOLVE` | Requires a new input version (`ENGINEER_RESOLUTION`). The stage re-runs (`EDIT`) and the result is validated |
| `NEEDS_INFORMATION` | Opens an operator `stage_decisions` row; stage returns to `AWAITING_INPUT` |
| `REJECT` | Stage and project `FAILED`; a new project is needed |

### 17.5 Resume after interruption

Covers process crash, worker loss, and database failover.

- A recovery sweeper runs at Orchestrator start and periodically. It finds `tasks` with expired leases, bumps the fencing token, marks the execution `INTERRUPTED`, and queues the project for resume.
- The resume plan walks stages in order and stops at the first stage that is not `COMPLETED`:

| Stage situation | Action | Agent re-runs |
|---|---|---|
| `COMPLETED` | `VERIFY_DIGEST` on the accepted artifact, companions, and handoff pin | No |
| Result stored but not validated | `REVALIDATE_STORED_OUTPUT`, matched by `created_by_execution_id` and sha256 | No |
| `RUNNING` or `INTERRUPTED`, no result | `RERUN_STAGE` with `trigger = RESUME`, same input | Yes, once |
| `AWAITING_INPUT`, `AWAITING_APPROVAL`, `BLOCKED_ESCALATION` | Wait action | No |
| Digest mismatch | Project `RECOVERY_REQUIRED`, escalation opened | No |

- Re-running is safe because the four stages are read-only and deterministic.
- A `COMPLETED` stage is never re-run.
- Consumed approvals are never replayed.
- Autonomous mode continues advancing after resume. Guided mode waits where an approval is needed.
- Migration Execution recovery (Terraform, MMM) follows the existing task, attempt, and reconciliation rules.

---

## 18. Observability with Fluent Bit

**Status:** Local orchestration wiring is implemented under `deploy/observability/` and `internal/orchestrator/observability/`. Production IBM Cloud Logs shipping remains deferred.

Fluent Bit is the host telemetry collector for logs, metrics, and traces. Backends for this slice are **Prometheus** (metrics), **Loki** (logs), **OpenTelemetry** (traces/metrics path), and **Grafana** (engineering/ops dashboards — not the operator approval console). PostgreSQL remains the durable store for project state, approvals, history, and audit.

### 18.1 Role

| Channel | Owner | Purpose |
|---|---|---|
| PostgreSQL `audit_events`, executions, observations | Orchestrator / Gateway | Operator history, approvals, recovery, diagnosis |
| Application JSON logs | Orchestrator, Gateway, integrations | Runtime troubleshooting |
| Fluent Bit | One process per host, or one sidecar per service container | Collect, redact, buffer, and route telemetry |
| Metrics | Prometheus (+ Grafana) | Latency, failure rate, stage duration, provider calls |
| Logs | Loki (+ Grafana) | Structured correlated service logs |
| Traces | OpenTelemetry via Fluent Bit OTLP | API → stage → tool call spans |

- Diagnosis continues to read persisted observations and artifacts.
- `GET /v1/projects/{id}/history` continues to read PostgreSQL.
- The five agents run in-process, so they share the host collector.

### 18.2 Placement

```mermaid
flowchart LR
  subgraph runtime [MaaS runtime]
    API[Operator console API]
    ORCH[Orchestrator]
    AG[Five agents]
    GW[Tool Gateway]
    INT[IBM Terraform MMM tools]
  end

  subgraph durable [Business truth]
    PG[(PostgreSQL)]
  end

  subgraph obs [Observability]
    FB[Fluent Bit]
    Prom[Prometheus]
    Loki[Loki]
    OTel[OpenTelemetry Collector]
    Graf[Grafana]
  end

  API --> ORCH
  ORCH --> AG
  AG --> GW
  GW --> INT
  ORCH --> PG
  GW --> PG

  API -->|JSON slog plus request_id| FB
  ORCH -->|JSON slog plus trace_id| FB
  GW -->|tool invoke outcome| FB
  INT -->|bounded provider timing| FB
  API -->|optional OTLP traces metrics| FB
  API -->|scrape /metrics| Prom
  FB --> Loki
  FB --> OTel
  Prom --> Graf
  Loki --> Graf
```

Processes write JSON logs to stdout or a dedicated log file. Fluent Bit tails that stream. Application code does not wait on Fluent Bit.

### 18.3 Application log contract

Each log line is one JSON object. Correlation fields reuse the existing envelopes and API:

```json
{
  "ts": "2026-12-07T04:50:00Z",
  "level": "info",
  "msg": "stage_started",
  "service": "maas-orchestrator",
  "event": "EXECUTION_STARTED",
  "tenant_id": "…",
  "project_id": "…",
  "stage": "DISCOVERY",
  "execution_id": "…",
  "attempt": 1,
  "trace_id": "…",
  "request_id": "…",
  "outcome": "STARTED"
}
```

- Carry the same `trace_id` from the HTTP request through the agent envelope and Tool Gateway call.
- Carry `request_id` from `X-Request-Id`.
- Keep `msg` and `event` as bounded codes.
- Record hashes and ids. Leave artifact payloads, tool arguments, Terraform state, and vendor bodies out of the log line.

### 18.4 Fluent Bit pipeline

| Step | Design |
|---|---|
| Input | `tail` on service JSON logs, or `systemd` journal. Optional `opentelemetry` input on `127.0.0.1:4318` for traces and metrics |
| Parse | JSON parser so `level`, `trace_id`, `stage`, and `execution_id` become fields |
| Enrich | Add `service.name`, environment, and host |
| Filter | Drop debug in production. Drop any record that still contains `IBM_API_KEY`, `Authorization`, Terraform state, or PEM material |
| Buffer | `storage.type filesystem` with a dedicated `storage.path` |
| Output | Loki (logs), OpenTelemetry collector (traces/metrics), with Prometheus scraping the app `/metrics`. Local development may also write stdout or a file. IBM Cloud Logs remains a later production option |

Illustrative pipeline, not a production config:

```yaml
service:
  flush: 2
  log_level: info
  storage.path: /var/lib/fluent-bit
  storage.sync: normal
  storage.max_chunks_up: 64

pipeline:
  inputs:
    - name: tail
      path: /var/log/maas/*.jsonl
      parser: json
      tag: maas.app
      storage.type: filesystem
    - name: opentelemetry
      listen: 127.0.0.1
      port: 4318
      tag: maas.otlp

  filters:
    - name: record_modifier
      match: maas.app
      record:
        - service.name maas-migration
        - applicationName maas-migration
        - subsystemName orchestrator

  outputs:
    - name: opentelemetry
      match: "*"
      host: otel-gateway.internal
      port: 4318
      tls: on
      logs_body_key: $msg
      logs_trace_id_message_key: trace_id
```

- Bind Fluent Bit listeners to loopback.
- Give the collector its own credential. Do not reuse the migration `IBM_API_KEY`.
- Local Compose lives in `deploy/observability/`. For production IBM Cloud Logs later, use stock Fluent Bit when the destination is an OpenTelemetry collector (the IBM Logging agent lacks the OpenTelemetry output plugin).

### 18.5 Metrics and traces

Keep metric labels bounded: `service`, `stage`, `tool`, `status`, `workflow_type`.

| Signal | Examples |
|---|---|
| Stage | duration, `FAILED`, `AWAITING_APPROVAL`, auto-retry count |
| Gateway | invoke count, reject reason, runtime vs `MaxRuntime` |
| Integrations | IBM/MMM HTTP status class, timeout, retryable vs terminal |
| Migration | MMM poll health `HEALTHY` / `DEGRADED`, attempt outcome |
| Readiness | per-VM `READY` / `NOT_READY` / `INCONCLUSIVE` |
| Runtime | process up, queue depth, lease expiry, recovery sweeps |

Trace span order: API request → orchestrator transition → agent execution → each Gateway tool call → IBM/MMM request.

### 18.6 Security and failure rules

- Telemetry is best effort. A Fluent Bit or backend outage does not fail a stage, approval, or MMM poll.
- Credentials stay out of logs, matching section 7.
- Application redaction is the first control. Fluent Bit filtering is the second control.
- Inventory, diagrams, Terraform plans, and readiness reports stay in PostgreSQL as business records.
- Exporting telemetry off the host is a new network boundary. Require TLS and an explicit destination allowlist.
- Treat `tenant_id`, `project_id`, and correlation ids as sensitive operational metadata. Restrict who can query the log backend.

### 18.7 Design rollout order

1. JSON logs with `trace_id` and `request_id`, collected by Fluent Bit into Loki.
2. Metrics for stage, Gateway, and provider calls into Prometheus with Grafana dashboards.
3. Traces exported as OTLP to Fluent Bit on `127.0.0.1:4318` and onward through OpenTelemetry.

Local orchestration implementation uses `MAAS_LOG_FILE`, `MAAS_METRICS_ADDR`, `MAAS_TRACING_ENABLED`, and `MAAS_OTLP_ENDPOINT`. Telemetry remains best-effort.
