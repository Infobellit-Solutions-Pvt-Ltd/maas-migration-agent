# MaaS operator console

Bun frontend for **Discovery → Target Design** against `cmd/orchestration-api`. The console talks JSON with `X-Tenant-Id` / `X-User-Id` headers. Layout matches `UI_selection` Idea 1 + stage companion pages.

## Getting Started

```bash
# From maas-migration-agent/ — Postgres via docker compose; DATABASE_URL in .env
docker compose up -d postgres
go run ./cmd/orchestration-api -addr 127.0.0.1:8080

# LIVE SoftLayer needs IBM_API_KEY in repo .env; IMPORT uses inventory file upload.

# From frontend/
bun install
copy .env.example .env
bun --bun run dev
```

Console: `http://localhost:3000` · Agents API default: `http://127.0.0.1:8080` (`VITE_AGENTS_API_URL`).

## Operator flow

1. Create project (Guided/Autonomous, LIVE or IMPORT, account ref/id, two VM ids)
2. Start Discovery → open Discovery inventory → Approve
3. Source Design (overlay + diagram) → Profile Mapping → Target Design
4. Migration Execution stays on the rail as **later** (cmd/orchestrator MEA is not wired here)

Stage routes:

- `/` Orchestration
- `/stages/discovery`
- `/stages/source-design`
- `/stages/profile-mapping`
- `/stages/target-design`

## Tests

```bash
bun test
```

## Building

```bash
bun --bun run build
```
