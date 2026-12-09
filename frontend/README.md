# MaaS operator console

Bun frontend for the Orchestration Layer slice. The console talks JSON to the loopback Orchestrator only. Folder layout follows `D:\MLS-Server\mls-server\frontend`.

## Getting Started

Start PostgreSQL, the Orchestrator, then the console:

```bash
# From maas-migration-agent/ (set MAAS_DATABASE_URL / JWT secret in .env)
go run ./cmd/orchestrator -addr 127.0.0.1:8090

# From frontend/
bun install
bun --bun run dev
```

The console binds to `http://localhost:3000`. The API default is `http://127.0.0.1:8090`.

History shows executions, **approvals**, and audit. When Autonomous stops on `VALIDATION_FAILED`, `FAILED`, or `BLOCKED_ESCALATION`, the dock explains why. **Retry stage** is enabled for `FAILED` / `VALIDATION_FAILED`. Escalation status appears after engineer `NEEDS_INFORMATION` or post-`RESOLVE` ready-to-start.

Operator recovery APIs (Project Operator JWT):

- `POST /v1/projects/{id}/stages/{stage}/retry` — new attempt with `trigger=RETRY`
- `POST /v1/projects/{id}/resume` — body `{"apply":false|true}`; never re-runs `COMPLETED` stages

Migration Execution Terraform (module `ibm-vpc-terraform`):

- Stage run prepares a plan (1 VPC / 1 subnet / 1 SG / 2 VSIs); apply is **not** in the stage agent
- `POST /v1/projects/{id}/actions/terraform_apply/approve` — Approver pins plan artifact sha256 + VM scope
- `POST /v1/projects/{id}/actions/terraform_apply/execute` — Operator provisions via Tool Gateway (mock when `MAAS_TERRAFORM_MODE=mock` or no IBM key; live when credentials + terraform/ibmcloud exist)
- Set `MAAS_TERRAFORM_MODULE_DIR` if the module is not found by walking up from cwd

Copy `.env.example` to `.env` once:

```bash
copy .env.example .env
```

Vite reads `frontend/.env`. The Orchestrator reads `maas-migration-agent/.env`.

## Building For Production

```bash
bun --bun run build
```

## Linting & Formatting

```bash
bun --bun run lint
bun --bun run format
bun --bun run check
```

## Tests

```bash
bun test
```

## Routing

File-based routes live in `src/routes`:

- `/` Orchestration view

Migration Execution is the fifth stage on this Orchestration console.
