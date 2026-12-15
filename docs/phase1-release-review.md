# Phase 1 release review packet

Immutable evidence index for closing Phase 1 (Orchestration + MEA Terraform + Rsync/Echo + readiness + reports). Console stage-rail UI and live IBM/Echo in CI remain out of scope.

## Exit criterion

Both VMs complete `rsync_final_delta` (with `application_stopped`) → cutover confirmed → postcheck/readiness `READY` → project status `COMPLETED`. Verified by `TestPhase1AcceptanceAutonomousTwoVM` and `TestFinalDeltaCutoverAndReadinessCompletesProject`.

## How to run evidence suites

```bash
# Unit (reporting snapshot / PDF / secret rejection)
cd maas-migration-agent
go test ./internal/orchestrator/reporting/ ./internal/orchestrator/ -count=1

# Component (requires MAAS_TEST_DATABASE_URL; mock TF + Rsync)
cd tests/maas-migration-agent
set MAAS_TERRAFORM_MODE=mock
set MAAS_RSYNC_MODE=mock
go test ./component/ -count=1 -timeout 180s
go test ./component/ -run TestPhase1AcceptanceAutonomousTwoVM -count=1
```

Sample report generation (operator JWT, loopback):

```http
POST /v1/projects/{id}/reports
GET  /v1/projects/{id}/reports/{report_id}
GET  /v1/projects/{id}/artifacts
GET  /v1/projects/{id}/stages/{stage}/validation
```

JSON + PDF artifacts are immutable (`project-report`, `project-report-pdf`); download via artifact ids on the report view.

## Acceptance map (v2 §8 / v1 §19.1)

| Acceptance theme | API / surface | Primary test |
|---|---|---|
| Two-VM project + immutable mode | `POST /v1/projects`, `GET /v1/projects/{id}` | `TestPhase1AcceptanceAutonomousTwoVM`, context/gating cases |
| Five stages + handoffs + outputs | `POST …/stages/{stage}/start`, `GET …/history`, `GET …/handoffs` | Phase1 acceptance; `TestDiscoverySavesExecutionHistoryAndArtifact`; workflow Guided/Autonomous |
| Stage validation verdicts | `GET …/stages/{stage}/validation` | Phase1 + `TestCreateReportJSONAndPDFFromCompletedProject` |
| Terraform plan → ACTION → provision | `…/actions/terraform_apply/approve\|execute` | `TestMigrationExecutionProducesPlanAndActionGate` |
| Rsync initial / delta / final ACTION | `…/rsync/prepare`, `…/actions/rsync_*/approve\|execute` | `TestRsyncInitialSyncActionGateBothVMs`, cutover tests |
| Final delta never auto-mutates | execute without approval → denied | `TestFinalDeltaAlwaysNeedsAction`, Phase1 spot-check |
| Diagnosis + controlled retry | `…/actions/retry/*` | `TestRsyncFailureDiagnosisAndRetry` |
| Readiness → project COMPLETED | `POST …/vms/{vm}/readiness` | `TestFinalDeltaCutoverAndReadinessCompletesProject` |
| History: approvals + audit | `GET …/history` | Phase1; history/credentials cases |
| Immutable project report JSON+PDF | `POST\|GET …/reports` | `TestCreateReport*`, Phase1 step 8; reporting unit tests |
| PDF failure retains FAILED version | `CreateReport` + `GetReport` versions | `TestCreateReportPDFFailureRecordsFailedVersion` |
| RBAC / tenant / credentials | JWT roles; no secrets in artifacts/audit | `component/rbac_test.go`, `credentials_test.go` |
| Escalation close-loop | escalations API | `component/escalation_test.go` |
| Observability | `/metrics`, JSON logs | `component/observability*_test.go` |

See also [`component/cases.md`](../../tests/maas-migration-agent/component/cases.md) and [`orchestration-layer.md`](orchestration-layer.md).

## Architecture / schema pointers

- Overview + API table: [`orchestration-layer.md`](orchestration-layer.md)
- Migrations: `migrations/001_orchestration.sql` … `004_reports.sql` (+ `005_reports_created_by_text.sql`)
- Reporting service: `internal/orchestrator/reporting` (deterministic; never calls agents)
- Snapshot schema: `project-report-snapshot.v1` (stage outputs, validations, TF/Rsync/readiness refs, approvals, audit, escalations, migration/observation summaries, artifact index without secret bodies)

## Known limitations (Phase 1)

- CI uses `MAAS_TERRAFORM_MODE=mock` and `MAAS_RSYNC_MODE=mock` (no live IBM VPC / live Echo).
- Operator console stage-rail UI deferred; Phase 1 evidence is History + VMs + reports APIs + this packet.
- PDF is a minimal pure-Go text summary (not print-shop styling).
- Stages 1–4 in `cmd/orchestrator` remain contract fixtures until a later wiring pass with `cmd/orchestration-api`.

## Operational notes

- Loopback-only HTTP (`127.0.0.1`); JWT via `POST /v1/auth/token`.
- Report generation failure does not block the workflow; the attempt is recorded (`SUCCEEDED` / `FAILED` per format).
- Live Echo: set `ECHO_BASE_URL` / `ECHO_BEARER_TOKEN` and `MAAS_RSYNC_MODE=live` outside CI.
- Live Terraform: IBM credentials + `MAAS_TERRAFORM_MODE=live` outside CI.
