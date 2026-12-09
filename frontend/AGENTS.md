# Frontend agent notes

This console is the Idea 1 Guided pipeline UI. Keep one window and a light theme. Migration Execution is the fifth Orchestration stage.

The browser calls `VITE_ORCHESTRATOR_API_URL` only. Do not add IBM, Terraform, or MMM clients here. Action approval stays disabled until the Orchestrator exposes those endpoints.

Local identity uses `X-Tenant-Id` and `X-Actor-Id`. Auth, JWT, and RBAC are later work.
