# Agents Implementation Documentation

Implementation record for the four stage agents and the Orchestration Layer that wraps them. Mapped to [`Tasks.txt`](Tasks.txt) and [`MaaS_Orchestration_and_Migration_Execution_Design_latest.md`](MaaS_Orchestration_and_Migration_Execution_Design_latest.md) (§§11–17). Describes what ships in this repo today, including follow-on edits after each base agent plan.

**Out of scope here:** Migration Execution agent (Terraform, MMM, post-migration readiness). The stage is bootstrapped and receives a Target Design handoff; it has no runner.

---

## 1. Purpose and scope

| Source | Role |
|--------|------|
| `Tasks.txt` | Product bullets for Discovery, Source Design, Profile Mapping, Target Design, and Orchestration duties |
| Design latest §§11–17 | Stage contracts, tools, validation, APIs, handoffs, Orchestrator duties |
| Completed Cursor plans | Execution history for base agents + fidelity/orchestration follow-ups |
| Code under `internal/*` | Source of truth for capabilities, schemas, tools, APIs |

This document is an **implementation record**, not a redesign. Status labels:

- **DONE** — Tasks intent is met in code
- **PARTIAL** — Works for the task, with known design-fidelity gaps

---

## 2. Overall architecture

```mermaid
flowchart LR
  Orch[Orchestrator]
  D[Discovery]
  SD[Source_Design]
  PM[Profile_Mapping]
  TD[Target_Design]
  ME[Migration_Execution_placeholder]
  Orch --> D
  Orch --> SD
  Orch --> PM
  Orch --> TD
  D -->|"handoff discovery-output"| SD
  D -->|"handoff discovery-output"| TD
  SD -->|"handoff source-design-output"| PM
  SD -->|"handoff source-design-output"| TD
  PM -->|"handoff + profile_intents"| TD
  TD -->|"handoff + selected_option"| ME
```

**Rules that ship today**

- The Orchestrator is the only coordinator. Agents do not call each other.
- Agents are read-only design/discovery stages (no credentials in agent code; Tool Gateway resolves `account_ref`).
- Stage runs go through Tool Gateway → StageAgent → validation → Guided approval or Autonomous accept → `handoffs` pin.
- Project bootstrap requires exactly **2** `source_vm_ids`. Stages: `DISCOVERY` (READY) plus `SOURCE_DESIGN`, `PROFILE_MAPPING`, `TARGET_DESIGN`, `MIGRATION_EXECUTION` (NOT_STARTED).
- Modes: `GUIDED` | `AUTONOMOUS`. Autonomous auto-chains **Discovery → Source Design** only; later stages are marked READY and seeded, not auto-run.

**Shared packages**

| Layer | Paths |
|-------|--------|
| Contracts | `internal/stageagent/` |
| Agents | `internal/discovery`, `internal/sourcedesign`, `internal/profilemapping`, `internal/targetdesign` |
| Tools | `internal/toolgateway/` |
| Orchestrator / API | `internal/agentsorch/` (relocated from `internal/orchestrator` on develop dual-entrypoint merge), `internal/api/`, `cmd/orchestration-api` |
| Validate / failures | `internal/stagevalidate/`, `internal/failurerouter/` |
| Store | `internal/store/` (+ `migrations/001_stage_orchestration.sql`) |

**Platform tools (all agents):** `context.get`, `artifact.read`, `artifact.write`

---

## 3. Handoffs (overall)

A handoff is an Orchestrator **pin** of an accepted artifact (id, version, sha256) from producer stage → consumer stage. It is not an agent-to-agent RPC. Rows live in `handoffs` (`ACTIVE` / `SUPERSEDED`; one active row per `(project_id, from_stage, to_stage)`).

| From | To | Pinned artifact | Selections |
|------|-----|-----------------|------------|
| `DISCOVERY` | `SOURCE_DESIGN` | `discovery-output` / `discovery-output.v1` | — |
| `DISCOVERY` | `TARGET_DESIGN` | same discovery output | — |
| `SOURCE_DESIGN` | `PROFILE_MAPPING` | `source-design-output` / `source-design-output.v1` | — |
| `SOURCE_DESIGN` | `TARGET_DESIGN` | same source-design output | — |
| `PROFILE_MAPPING` | `TARGET_DESIGN` | `profile-mapping-output` / `profile-mapping-output.v1` | `profile_intents` (`APPROVER` / `INPUT` / `DEFAULT`) |
| `TARGET_DESIGN` | `MIGRATION_EXECUTION` | `target-design-output` / `target-design-output.v1` | `selected_option` |

Full happy path → **6 active rows**. Re-accepting a stage supersedes prior active handoffs from that `from_stage` and invalidates downstream stages as implemented.

**Not in `handoffs`:** engineer escalations (`engineering_escalations` + optional `engineer-handoff` artifact), approvals (`approvals`), stage READY seeding.

---

## 4. Discovery Agent

**IDs:** stage `DISCOVERY`, agent `discovery-agent`, profile `discovery-readonly.v1`  
**Packages:** `internal/discovery`, `internal/orchestrator/discovery.go`, `internal/api/discovery.go`, `internal/stageagent/discovery_schemas.go`, `internal/toolgateway/discovery_tools.go`, `internal/stagevalidate/discovery.go`  
**CLI:** `cmd/discovery`

### Tasks.txt mapping

| Bullet | Status |
|--------|--------|
| Collect compute, disk, OS for 2 Classic VMs via SoftLayer | DONE |
| Collect VLAN, subnets, IPs, gateway, firewall rules | DONE |
| Accept inventory import as fallback | DONE |
| Save inventory and hand off through Orchestration | DONE |

### Capabilities

- LIVE collection via SoftLayer (`classic.validate_account`, `classic.collect_inventory`) for VMs/hardware, disks, OS, VLANs, optional subnets, IPs, network gateways, firewall rules (bounded, redacted notes)
- Best-effort IBM Cloud managed services (`ibmcloud.collect_managed_services`)
- Evidence analysis (`discovery.analyze_evidence`)
- Communication requirements derivation (`discovery.derive_communication`) or operator `no_communication_confirmed`
- IMPORT mode: JSON API + multipart file (`import` / `import-file`, xlsx/TSV via `internal/inventoryfile`)
- Outcomes: SUCCEEDED / NEEDS_INPUT / BLOCKED / FAILED with typed blockers; ten-category completeness enforced for acceptance

### Inputs / outputs

| Direction | Schema / kind |
|-----------|----------------|
| Input | `discovery-input.v1` / `discovery-input` — LIVE\|IMPORT, `source_vm_ids`, collection options, communication inputs |
| Import companion | `inventory-import.v1` / `inventory-import` |
| Output | `discovery-output.v1` / `discovery-output` — inventory, findings, `communication_requirements`, blockers/warnings, `collection_source` |
| Ops companions | `failure-diagnosis.v1`, `engineer-handoff.v1` (orchestrator paths; Discovery escalate coverage is thinner than PM/TD) |

### Tools

`classic.validate_account`, `classic.collect_inventory`, `ibmcloud.collect_managed_services`, `discovery.analyze_evidence`, `discovery.import_inventory`, `discovery.derive_communication`, plus platform artifact tools.

### Orchestration behavior

- Guided: ACCEPTED → `AWAITING_APPROVAL` → `POST .../stages/discovery/approve` → handoffs
- Autonomous: auto-accept, handoffs, **immediately** `RunSourceDesign`
- Handoffs: `DISCOVERY` → `SOURCE_DESIGN`, `DISCOVERY` → `TARGET_DESIGN`

### APIs / CLI

Common stage routes: `run`, stage GET, executions, result, validation, artifacts, `PUT input`, `rerun`, `approve`.  
Extras: `POST .../import`, `POST .../import-file`.  
CLI: offline/live discovery (`-mode`, `-include-subnets`, `-output`).

### Additional edits (beyond base plan)

From plans `discovery_agent_phase1`, `discovery_postgres_store`, `discovery_import_and_ui`, `close_discovery_and_orchestration_gaps`:

- PostgreSQL store, RLS, Tool Gateway, stage APIs
- Subnet + firewall-rule collection, import UI/API, communication derivation
- Legacy workspace `run-state.json` / engineer file handoff (pre-orchestration path still present under `internal/workspace`)

### Design-fidelity gaps

- Schema validation does not reject unknown JSON fields as strictly as design §13.2
- Import redaction is weaker than live collection redaction
- SoftLayer subnet object mask does not include subnet default-gateway IP (network gateway appliances are collected)

---

## 5. Source Design Agent

**IDs:** stage `SOURCE_DESIGN`, agent `source-design-agent`, profile `design-readonly.v1`  
**Packages:** `internal/sourcedesign` (+ `drawio/`), `internal/orchestrator/source_design.go`, `internal/api/source_design.go`, `internal/stageagent/source_design_schemas.go`, `internal/toolgateway/sourcedesign_tools.go`, `internal/stagevalidate/source_design.go`  
**CLI:** `cmd/source-design`  
**Assets:** `assets/source-design/`

### Tasks.txt mapping

| Bullet | Status |
|--------|--------|
| Build current-environment view of 2 VMs on the VLAN | DONE |
| Show how VMs, VLAN, subnets, IPs, storage relate | PARTIAL |
| Let users add missing components and correct details | DONE |
| Get the source design approved | DONE |

### Capabilities

- Overlay on a **copy** of Discovery inventory (`added_components`, allowlisted `corrections`; never mutates Discovery artifact)
- Topology build with selected-VM neighborhood highlight (`HighlightKeys` / VLAN membership / storage attachment)
- Draw.io two-page diagram (classic source + managed services); IBM Classic renderer rules under `internal/sourcedesign/drawio/rules/`
- Diagram replace API for visual edits; overlay hash + `overlay_applied[]` audit trail
- Re-accept invalidates `PROFILE_MAPPING` and `TARGET_DESIGN`

### Inputs / outputs

| Direction | Schema / kind |
|-----------|----------------|
| Input | `source-design-input.v1` / `source-design-input` — `discovery_ref`, `selected_vm_ids`, limits, `allow_partial`, `overlay` |
| Output | `source-design-output.v1` / `source-design-output` — topology, overlay_applied, findings, diagram hashes |
| Companion | `source-design-diagram` (Draw.io XML) |

Editable fields are overlay-only (design §12.3). Identity fields cannot be corrected.

### Tools

`sourcedesign.apply_overlay`, `sourcedesign.build_topology`, `sourcedesign.render_diagram`, plus platform artifact tools.

### Orchestration behavior

- Guided: approve with pinned artifact id/version/sha
- Autonomous: auto-accept; marks Profile Mapping READY and seeds input (**does not** auto-run PM)
- Handoffs: `SOURCE_DESIGN` → `PROFILE_MAPPING`, `SOURCE_DESIGN` → `TARGET_DESIGN`

### APIs / CLI

Extras: `PUT .../diagram`, `result?companion=diagram`, `.../tools`.  
CLI: `-selected-vm-ids`, `-allow-partial`, `-diagram`, size limits.

### Additional edits (beyond base plan)

From plans `source_design_agent`, `port_clean_classic_layout`, `dynamic_diagram_card_sizing`, `fix_2vm_diagram_scope`, `2vm_pdf_style_fix`, `drawio_edit_ui`:

- Clean Classic layout / PDF-style cards, dynamic card sizing
- Strict 2-VM neighborhood diagram scope
- Draw.io edit UI path and diagram replace wiring

### Design-fidelity gaps

- VM→IP is attribute-on-card, not a first-class topology edge
- Subnets may exist in topology (`SubnetScope`) but renderer policy still treats Classic subnets as secondary / extras-lane
- Stage validator does not re-parse diagram XML for page/view coverage after diagram replace

---

## 6. Profile Mapping Agent

**IDs:** stage `PROFILE_MAPPING`, agent `profile-mapping-agent`, profile `design-readonly.v1`  
**Packages:** `internal/profilemapping`, catalog lib `profile-mapping/`, `internal/orchestrator/profile_mapping.go`, `internal/api/profile_mapping.go`, `internal/stageagent/profile_mapping_schemas.go`, `internal/toolgateway/profilemapping_tools.go`, `internal/stagevalidate/profile_mapping.go`  
**Rules:** `internal/profilemapping/rules/readiness.yaml`  
**CLI:** `cmd/profile-mapping`

### Tasks.txt mapping

| Bullet | Status |
|--------|--------|
| Score readiness per VM (OS, disk, boot, network) | PARTIAL |
| Map each VM to a compatible VSI profile | DONE |
| Get readiness and mapping approved | DONE |

### Capabilities

- Deterministic offline mapping from Source Design inventory via embedded Classic→VPC catalogs
- Options: `balanced` (+ optional `compute` alternative); statuses `mapped` / `fallback` / `unresolved`
- Readiness scoring: OS / DISK / BOOT / NETWORK with weights from `readiness.yaml` → READY / READY_WITH_WARNINGS / NOT_READY
- Operator inputs: supplemental `facts` (e.g. boot disk/mode), `choices` (intents) — not free-form target profile overrides
- Enriched view DTO for UI (compute / network / storage + readiness)
- Task leases on PM runs; failure-diagnosis + engineer-handoff on escalate paths

### Inputs / outputs

| Direction | Schema / kind |
|-----------|----------------|
| Input | `profile-mapping-input.v1` / `profile-mapping-input` — `source_design_ref`, account, `selected_vm_ids`, `facts`, `choices` |
| Output | `profile-mapping-output.v1` / `profile-mapping-output` — mappings with `options[]`, `readiness[]`, findings, catalog metadata |

No diagram companion. Readiness is **embedded** in the stage output (not a separate `readiness-report.v1` — that kind is for Migration Execution post-cutover).

### Tools

`profilemapping.map_profiles`, `profilemapping.score_readiness`, plus platform artifact tools.

### Orchestration behavior

- Guided: approve with optional `profile_intents` stored on handoff `selections`
- Autonomous: DEFAULT intents from output / input choices
- Handoff: `PROFILE_MAPPING` → `TARGET_DESIGN`
- Marks Target Design READY and seeds input from active Discovery + SD + PM handoffs

### APIs / CLI

Extras: `GET .../view`, `.../tools`.  
CLI: offline mapping + `-facts`.

### Additional edits (beyond base plan)

From plans `profile_mapping_agent`, `pm_orchestration_duties`, `pm_lite-enriched_output`:

- Readiness rules + balanced/compute options wired into StageAgent path
- Operator facts/choices/decision-answer/approve intents as first-class resume paths
- Failure diagnosis, engineer handoff, escalation decide API, lease + project resume for PM
- Lite-enriched mapping shape for UI tabs

### Design-fidelity gaps

- DISK PASS checks capacity only (design also wants disk identity)
- `volume_limits` in `readiness.yaml` declared but unused in scoring
- `readiness.yaml` hash is on output / validated later, not folded into `input_hash`
- Validator does not enforce “no blocker findings” the way Discovery/SD do
- NEEDS_INPUT finish path can skip full `ValidateProfileMapping`

---

## 7. Target Design Agent

**IDs:** stage `TARGET_DESIGN`, agent `target-design-agent`, profile `design-readonly.v1`  
**Packages:** `internal/targetdesign`, `internal/orchestrator/target_design.go`, `internal/api/target_design.go`, `internal/stageagent/target_design_schemas.go`, `internal/toolgateway/targetdesign_tools.go`, `internal/stagevalidate/target_design.go`  
**Rules:** `internal/targetdesign/rules/` (`target_design.yaml`, `SKILL.md`)  
**CLI:** `cmd/target-design`  
**Deep dive:** [`docs/TARGET_DESIGN_AGENT.md`](docs/TARGET_DESIGN_AGENT.md)

### Tasks.txt mapping

| Bullet | Status |
|--------|--------|
| Propose VSI sizing for both VMs | DONE |
| Design 1 VPC with 1 subnet; map VLAN IPs → subnet IPs | DONE |
| Convert VLAN firewall rules into a security group | PARTIAL |
| Offer alternatives and get selected design approved | DONE |

### Capabilities

- Offline architecture only (`target-design-v4`); no LLM in the stage path
- VSI sizing from Profile Mapping selected intents
- Topology: **1 VPC / 1 zone / 1 subnet / 2 VSIs** (Tasks scope)
- IP mapping: sequential in `subnet_cidr` or `ip_overrides` (IBM reserved addresses skipped)
- Firewall allow → SG rules; denies → `untranslated[]`; communication requirements authored into policy; default deny
- Options matrix: `outbound_only` \| `inbound_outbound` × `SG_ONLY` \| `SG_AND_ACL` (4 options) + `option_comparison[]` + `recommended_option`
- Per-option SVG + Draw.io companions with IBM stencil icons
- Output always `requires_review`

### Inputs / outputs

| Direction | Schema / kind |
|-----------|----------------|
| Input | `target-design-input.v1` / `target-design-input` — refs to Discovery, Source Design, Profile Mapping; `requirements` (placement, CIDRs, access, IP overrides, `public_workloads`, `accepted_untranslated`); `profile_intents` |
| Output | `target-design-output.v1` / `target-design-output` |
| Companions | `security-group-policy.v1` / `security-group-policy`; `target-design-diagram` (SVG); `target-design-drawio` |

### Tools

`targetdesign.map_ips`, `targetdesign.convert_firewall_rules`, `targetdesign.author_sg_policy`, `targetdesign.author_acl_policy`, `targetdesign.generate_options`, plus platform artifact tools.

Graph (from docs): LoadSelection → ValidateRequirements → AuthorSecurity → BuildBothOptions → ValidateOptions → Recommend → RenderDiagrams → Report.

### Orchestration behavior

- Guided: approve with optional `selected_option`
- Autonomous: accept `recommended_option` as default selection
- Handoff: `TARGET_DESIGN` → `MIGRATION_EXECUTION` with `selections.selected_option`; ME stage set READY
- Failure-diagnosis + engineer-handoff on TD escalate; decisions answerable; included in project resume

### APIs / CLI

Extras: `GET .../view`, `.../tools`, `result?companion=diagram|sg-policy`.  
CLI: offline designer; optional `-guided` / `-provision` landing-zone path is **outside** the orchestrated stage (`landingzone` / Terraform helpers).

### Additional edits (beyond base plan)

From plans `target_design_agent`, `td_orch_layer`, `td_drawio_fidelity`:

- IP map / firewall→SG / ACL / access×controls matrix wired like PM
- Orchestration duties for TD: diagnosis, handoff, auto-retry bound, decision answer, resume API, Idea-1 Open Target Design
- Draw.io export parity, IBM icon pack expansion, docs refresh to v4

### Design-fidelity gaps

- Firewall selection matches VLANIDs (or unbound+rules); **gateway-attached** firewalls not selected via gateway links
- Shared SG **policy** artifact exists, but plan/diagram assign per-workload SG ids (`id+"-sg"`) vs design “1 SG”
- Orchestrator validator is thinner than design §13.2 (matrix completeness, rule origins/coverage, untranslated acceptance set, etc.)
- ACL bodies authored for `SG_AND_ACL` but largely reduced to counts in the stage output DTO
- Broad-rule gating for `public_workloads` incomplete vs design

---

## 8. Orchestration Layer (Tasks.txt 24–31)

Wraps all four agents. Entry: `cmd/orchestration-api` (`-store postgres|memory`).

### Tasks.txt mapping

| Bullet | Status |
|--------|--------|
| Record every approval, stage output and change | PARTIAL |
| Pause autonomous runs on decisions, missing information, exceptions | PARTIAL |
| Route failures for diagnosis and controlled retry | PARTIAL |
| Hand unsupported cases to engineers | PARTIAL |
| Resume interrupted run without losing completed work | PARTIAL |

### What is recorded

| Concern | Where |
|---------|--------|
| Stage outputs / inputs | `artifacts`, `agent_executions`, `stages` |
| Approvals | `approvals` (Guided stage approve); linked on handoff as `stage_approval_id` |
| Handoffs | `handoffs` |
| Validation | `stage_validations` |
| Decisions | `stage_decisions` (`MISSING_INFO` / `EXCEPTION`) |
| Tool calls | `tool_invocations` |
| Audit | `audit_events` (`STAGE_APPROVED`, `STAGE_AUTO_ACCEPTED`, `HANDOFF_CREATED`, `STAGE_PAUSED`, `INPUT_EDITED`, `DECISION_ANSWERED`, …) |
| Escalations | `engineering_escalations` |
| Leases | `tasks` / `task_attempts` (primarily PM/TD) |

History API today returns audit-oriented history (`GET /v1/projects/{id}/history`), not the full design §4.6 bundle.

### Pause / retry / escalate / resume

- **Pause:** `AWAITING_INPUT`, `AWAITING_APPROVAL`, exception pause, `BLOCKED_ESCALATION`
- **Decisions:** `GET/POST .../decisions`, `POST .../decisions/{id}/answer` (EDIT / RETRY / ESCALATE; Discovery also IMPORT)
- **Failure routing:** `internal/failurerouter` → AUTO_RETRY / EXCEPTION_PAUSE / ESCALATE / RETRY_APPROVAL; bounded transient auto-retry
- **Engineer path:** escalation rows; `engineer-handoff.v1` written on PM/TD escalate (Discovery/SD thinner)
- **Resume:** `POST /v1/projects/{id}/resume` (+ `?plan=true`); verifies digests on COMPLETED stages; actively re-runs **PM/TD**; Discovery/SD unfinished often WAIT_UPSTREAM
- **Autonomous advance:** Discovery completion auto-starts Source Design; SD/PM/TD completion set next READY without auto-run

### Shared project APIs

`POST /v1/tenants`, `POST /v1/projects`, decisions, history, handoffs, escalations, resume — plus per-stage routes in sections 4–7.

### Design §17 gaps (summary)

- Formal RETRY approval / action-approve APIs not implemented
- Failure-diagnosis + engineer-handoff incomplete for Discovery and Source Design
- Resume/leases stronger for PM/TD than Discovery/SD
- Audit not proven same-DB-transaction as mutations; Autonomous end-to-end chain incomplete after Discovery→SD

---

## 9. Plan execution index

Completed Cursor plans that shaped this repo’s four agents and orchestration (names as stored under `.cursor/plans`):

| Plan | Area | Outcome |
|------|------|---------|
| `stage_agents_design_addendum` | Design §§11–19 addendum | Completed — contracts for all four agents |
| `discovery_agent_phase1` | Discovery vertical (DB, tools, APIs) | Completed |
| `discovery_postgres_store` | Store / Postgres path | Completed |
| `discovery_import_and_ui` | Import + UI | Completed |
| `close_discovery_and_orchestration_gaps` | Subnets, firewall rules, workspace resume/handoff | Completed |
| `source_design_agent` | Source Design vertical | Completed |
| `port_clean_classic_layout` | Classic Draw.io layout | Completed |
| `dynamic_diagram_card_sizing` | Diagram card sizing | Completed |
| `fix_2vm_diagram_scope` | 2-VM neighborhood scope | Completed |
| `2vm_pdf_style_fix` | PDF-style diagram fidelity | Completed |
| `drawio_edit_ui` | Diagram edit / replace UI | Completed |
| `profile_mapping_agent` | Profile Mapping vertical | Completed |
| `pm_orchestration_duties` | PM Tasks 24–31 + operator intents | Completed |
| `pm_lite-enriched_output` | Enriched PM view/output | Completed |
| `target_design_agent` | Target Design vertical | Completed |
| `td_orch_layer` | TD orch duties + icons + Draw.io | Completed |
| `td_drawio_fidelity` | TD Draw.io fidelity | Completed |

Root design docs also used as baselines: `MaaS_Orchestration_and_Migration_Execution_Design_latest.md`, older `MaaS_Orchestration_and_Migration_Execution_Design.md`, `MaaS_Orchestration_and_Design_1.md`, `Maas_Orchestration_Design.md`.

---

## 10. Not implemented (by design / Tasks scope)

| Item | Notes |
|------|--------|
| Migration Execution agent | Stage shell + TD→ME handoff only; no Terraform/MMM/readiness-report runner in orchestration-api |
| Action approvals for provision/migrate | Design `/actions/{action}/approve` not in `/v1` |
| Full Autonomous multi-stage chain | Only Discovery→Source Design auto-runs |
| Multi-region / TGW / LB / extra storage topologies in Target Design | Explicitly outside Tasks 18–22 (1 VPC / 1 subnet / 2 VSIs) |

---

## 11. Quick reference — packages and entrypoints

| Agent | Domain | StageAgent | Orchestrator | API | CLI |
|-------|--------|------------|--------------|-----|-----|
| Discovery | `internal/discovery` | `stage_agent.go` | `orchestrator/discovery.go` | `api/discovery.go` | `cmd/discovery` |
| Source Design | `internal/sourcedesign` | `stage_agent.go` | `orchestrator/source_design.go` | `api/source_design.go` | `cmd/source-design` |
| Profile Mapping | `internal/profilemapping` | `stage_agent.go` | `orchestrator/profile_mapping.go` | `api/profile_mapping.go` | `cmd/profile-mapping` |
| Target Design | `internal/targetdesign` | `stage_agent.go` | `orchestrator/target_design.go` | `api/target_design.go` | `cmd/target-design` |

Wire-up: `internal/agentsorch/wire.go` → `cmd/orchestration-api/main.go`.
