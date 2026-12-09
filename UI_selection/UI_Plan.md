# MaaS Operator Console — UI Plan

**Audience:** teammates reviewing the Phase 1 operator console  
**Status:** Idea 1 selected and wired to the Orchestration Layer API.  
**Design baseline:** [MaaS_Orchestration_and_Migration_Execution_Design.md](../MaaS_Orchestration_and_Migration_Execution_Design.md)  
**Live console:** [../frontend](../frontend) on `http://localhost:3000`  
**Static demo:** [idea-1-pipeline-console.html](idea-1-pipeline-console.html)

---

## 1. Purpose

The operator console is the only human surface for a Phase 1 two-VM Classic → VPC migration.

It must show:

- project status
- five-agent progress
- Guided and Autonomous control
- stage approvals
- history
- Migration Execution as the fifth stage: Target Design pin, stage-5 executions, and history

Phase 1 is done when both VMs are `READY`. Cutover is out of scope. This console slice talks to the Orchestrator only. Terraform apply, MMM start, and action-approval APIs are later work, so stage 5 reports the real backend state instead of simulated `READY`.

---

## 2. Decision

**Selected UI:** Idea 1 — Guided pipeline console  
**Selected layout:** Layout A — pipeline plus inspector, Orchestration only

Review changes after the first demos:

| Decision | Result |
|---|---|
| Visual theme | Light console. Dark theme is rejected. |
| Layer presentation | One window. Not two separate browser windows. |
| Navigation | No sidebar. The live console is the Orchestration view only. |
| Fifth stage name | **Migration Execution** on the five-stage rail. |
| Backend | Live Orchestrator API. Static HTML remains a design reference. |

Ideas 2 and 3 remain in this folder as unused alternatives.

---

## 3. One console, Orchestration view

The product is one operator console. Migration Execution is the fifth Orchestration stage, not a second console view.

```text
Operator console
└── Orchestration view
    ├── project name, tenant, mode, status
    ├── five-stage rail, including Migration Execution
    ├── Guided approvals, handoffs, history
    └── stage 5 runs on the same start / approve controls
```

| Surface | Owns in the UI | Does not own |
|---|---|---|
| **Orchestration** | Project intake, five-stage rail, agent output, stage approval, pinned handoffs, Migration Execution as stage 5 | Cloud credentials, IBM, Terraform apply, MMM start |

Rules that stay true after integration:

- The console talks JSON to the Orchestrator only.
- Agents never call each other.
- The browser never calls IBM, Terraform, or MMM.
- Tool Gateway remains the only cloud path.
- Credentials never appear in the UI.

Local identity uses loopback headers `X-Tenant-Id` and `X-Actor-Id`. Auth, JWT, and RBAC are later work.

---

## 4. Layout

Desktop:

```text
┌──────────────────────────────────────────────────────────┐
│ Mast: project identity, mode, status, refresh, new       │
├──────────────────────────────────────────────────────────┤
│ Orchestration view                                       │
│  stage rail: Discovery … Target Design, Migration Execution │
│  current stage + artifact dossier                        │
│  start / approve stage                                   │
│  inspector: handoffs + history                           │
└──────────────────────────────────────────────────────────┘
```

Narrow screens keep the same single Orchestration page. The stage rail may scroll horizontally.

Visual system:

- light background and white cards
- IBM Plex Sans / IBM Plex Mono
- blue for the Orchestration console
- artifact dossier shows id, version, and sha256 pin
- the fifth rail label is the full name Migration Execution

The bun app lives at `maas-migration-agent/frontend` and follows the `mls-server/frontend` layout: `src/routes`, `src/lib`, `src/components`, Vite, React, TanStack Router/Query, Tailwind, Biome.

---

## 5. Operator flow

```text
Create 2 VMs + Guided or Autonomous
  → Discovery
  → Source Design
  → Profile Mapping
  → Target Design
  → Migration Execution records the Target Design pin
```

| Mode | Stage behavior | Cloud actions |
|---|---|---|
| Guided | After every agent, wait for exact artifact approval | Not in this Orchestration slice |
| Autonomous | After valid output, Orchestrator advances all five stages | Not in this Orchestration slice |

Approval pin rule: the Approver sees the exact artifact id, version, and sha256. A pin mismatch is rejected. Autonomous approve returns `409 not_applicable_in_autonomous_mode`.

Until Target Design hands work over, Migration Execution stays `NOT_STARTED` on the same Orchestration rail.

One tenant has one project. **New project** issues a new tenant id.

---

## 6. Screens in the live console

### 6.1 Orchestration view

- Project intake: name, two Classic VMs, region, zone, immutable Guided or Autonomous mode
- Five-stage rail: Discovery, Source Design, Profile Mapping, Target Design, Migration Execution
- Current stage dossier: schema, execution id, validation, summary, artifact pin
- Actions: **Start stage**, **Approve exact artifact**
- Inspector: pinned handoffs and audit history
- Migration Execution uses the same stage controls as the other four agents

### 6.2 Shared chrome

- Project name, tenant, mode, status
- Orchestration chip
- Refresh and New project
- No layer sidebar

---

## 7. Roles the console must serve later

| Role | Console need |
|---|---|
| Project Operator | Create and monitor the two-VM project |
| Approver | Stage approval now; Terraform / MMM action approval later |
| Engineer | Escalations when a case is unsupported |
| Auditor | Read-only history |

Auth, JWT, and RBAC are in the design baseline and are not in this slice.

---

## 8. Files

| File | Use |
|---|---|
| [../frontend](../frontend) | Live bun console |
| [index.html](index.html) | Selection gallery |
| [idea-1-pipeline-console.html](idea-1-pipeline-console.html) | Static Idea 1 reference |
| [idea-1-state.js](idea-1-state.js) | Demo project state in `localStorage` |
| [demo-flow.js](demo-flow.js) | Documented Phase 1 happy path |
| [shared.css](shared.css) | Light visual system |
| [idea-1-execution.html](idea-1-execution.html) | Redirect into the static Migration Execution view |
| [idea-2-approval-centre.html](idea-2-approval-centre.html) | Unused Idea 2 |
| [idea-3-layered-board.html](idea-3-layered-board.html) | Unused Idea 3 |

Open the live console:

```powershell
cd D:\MLS-Server\maas-migration-agent
copy .env.example .env
go run ./cmd/orchestrator -addr 127.0.0.1:8090
```

```powershell
cd D:\MLS-Server\maas-migration-agent\frontend
bun install
bun --bun run dev
```

Then open `http://localhost:3000`.

Walkthrough:

1. Create a Guided two-VM project.
2. Start Discovery. Guided mode stops at `AWAITING_APPROVAL`.
3. Approve the exact Discovery pin. The Orchestrator starts Source Design.
4. Repeat approve through Target Design and Migration Execution.
5. Confirm the fifth rail label is Migration Execution and that the same view shows the stage-5 dossier, pin, and history.
6. New project, choose Autonomous, start Discovery, and confirm all five stages complete with no stage approval.

---

## 9. API bindings

| Console action | API |
|---|---|
| Create project | `POST /v1/projects` |
| Load status | `GET /v1/projects/{id}` |
| Load VMs | `GET /v1/projects/{id}/vms` |
| Load stages | `GET /v1/projects/{id}/stages` |
| Start stage | `POST /v1/projects/{id}/stages/{stage}/start` |
| Guided stage approval | `POST /v1/projects/{id}/stages/{stage}/approve` with artifact id, version, sha256 |
| Handoffs | `GET /v1/projects/{id}/handoffs` |
| History | `GET /v1/projects/{id}/history` |
| Stage executions | `GET /v1/projects/{id}/stages/{stage}/executions` |

Stage path names: `discovery`, `source_design`, `profile_mapping`, `target_design`, `migration_execution`.

The Orchestrator allows CORS from `http://localhost:3000` and `http://127.0.0.1:3000`. The API stays on loopback.

Not bound yet, because the Orchestration slice does not expose them:

- action approval
- Terraform / MMM
- escalations
- reports
- pause / retry / resume

---

## 10. Out of scope for this UI slice

- IBM, Terraform, and MMM calls from the browser
- Cloud action approval
- Cutover, DNS, or load-balancer switch
- Full 13.2 validators
- Reports download
- Pause, retry, resume, and escalation decision UX
- Dark theme
- Separate Orchestration and Execution windows
- Auth, JWT, RBAC

---

## 11. Acceptance for the live console

- One page, light theme, Orchestration only
- The fifth stage is named Migration Execution
- Create, start, Guided approve, handoffs, and history come from the Orchestrator
- Guided path waits after every stage
- Autonomous path advances after valid output
- Migration Execution runs as stage 5 on the Orchestration view
- Cloud action approval stays closed until those APIs exist
- Browser talks only to the Orchestrator
