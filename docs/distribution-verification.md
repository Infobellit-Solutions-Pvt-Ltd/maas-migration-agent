# Distribution document evidence and verification

Reviewed 9 November 2026. This ledger supports the customer document; it contains no deployment secrets or live customer inventory. Paths below are relative to the repository root. “Verified” below means source/configuration inspection unless a rendering check is explicitly described.

## Distribution diagram: every arrow

| Arrow | Path and data | Repository evidence |
| --- | --- | --- |
| C1 | Browser → backend; same-origin UI/API; protected operator token and input/review data. Default HTTP loopback; remote HTTPS ingress is a customer requirement. | `internal/config/config.go: load`; `internal/app/app.go: Run`; `internal/api/server.go: NewHandler`; `internal/api/static.go: WithWeb`; `web/src/api.ts`; `web/src/main.ts` |
| C2 | Browser → configured Grafana link; optional navigation, independent Grafana authentication. Default local Grafana HTTP port 3000. | `web/src/pages/lists.ts` monitoring screen; `web/src/pages/common.ts`; `deploy/monitoring/compose.yaml: grafana` |
| C3 | Backend → `https://api.groq.com/openai/v1`, default HTTPS/443; prompt, inventory metadata, tool definitions/results; Groq authentication. | `internal/model/client.go: defaultGroqBaseURL, NewGroqChatModel`; `internal/config/config.go: load`; `internal/agents/discovery.go: newAnalysisGraph, prepare, pre, post` |
| C4 | Backend → `https://api.softlayer.com/rest/v3.1`, default HTTPS/443; account and inventory reads; Basic authentication uses literal `apikey` username and IBM Cloud IAM key. | `internal/integrations/classic/discovery.go: NewClient, get, ValidateAccount, CollectInventory`; `internal/api/server.go: registerClassic` |
| C5 | Backend → configured PostgreSQL host/port; state, reviews, metadata, encrypted secrets and checkpoints. TLS follows customer connection configuration. | `internal/app/app.go: Run`; `internal/postgres/store.go: CreateConnection, saveSecret, SaveDiscovery, SaveCloudUser, Get, Set`; `migrations/001_initial.sql` |
| C6 | Backend → configured HTTPS MMM endpoint; appliance login/session and cloud-user add/show. Creation includes registration name, region, IBM API key and fixed provider. Conditional on explicit registration/verification; current start-workflow UI does not call MMM. | `internal/integrations/mmm/client.go: NewClient, sessionToken, CreateCloudUser, post`; `internal/integrations/mmm/cloud_user.go: ShowCloudUser`; `internal/clouduser/service.go`; `web/src/pages/start.ts` |
| C7 | Backend → local journal and, when configured, Tempo HTTP OTLP receiver on loopback 4318; safe log/span metadata. Local journal → Alloy → Loki is internal to monitoring box. | `deploy/systemd/migration-agent.service.example`; `internal/observability/{logging,tracing}.go`; `deploy/monitoring/{tempo.yaml,config.alloy,loki.yaml}` |
| C8 | Prometheus → backend; loopback HTTP 9091 metrics scrape. This arrow points toward the application because Prometheus initiates the request. | `deploy/monitoring/prometheus.yaml`; `internal/config/config.go`; `internal/observability/tracing.go: Validate`; `internal/observability/storage.go: Monitor` |
| C9 | Dashed install/update dependency path. Offline artifacts are an intended release requirement, not a runtime framework call. | `go.mod`, `go.sum`, `web/package.json`, `web/package-lock.json`, `deploy/monitoring/compose.yaml`; absent `vendor/`; scaffold-only `deploy/debian/` |

## Credential diagram: every arrow

| Arrow | Path and data | Repository evidence |
| --- | --- | --- |
| L1 | Operator → authenticated API; input key/registration fields and operator token. | `internal/api/{server,cloud_user}.go`; `web/src/api.ts`; `web/src/pages/{start,lists}.ts` |
| L2 | Service → encrypted rows; Classic connection saved after validation; MMM encrypted pending intent saved before one creation submission. | `internal/migration/service.go: RegisterClassicConnection`; `internal/clouduser/service.go: RegisterCloudUser`; `internal/postgres/store.go: saveSecret, CreateConnection, CreateCloudUser` |
| L3 | Encrypted secret → backend adapter use; external encryption key; plaintext only in backend memory/provider request, not model tools. RackWare login and Groq key are separate backend configuration. | `internal/postgres/store.go: NewStore, ReadSecret`; `internal/migration/service.go: CollectClassicInventory`; `internal/clouduser/service.go: RegisterInput`; `internal/config/config.go` |
| L4 | Classic/MMM adapter → HTTPS provider; IBM authentication, MMM login/session and registration key; read/add/show command payloads. | `internal/integrations/classic/discovery.go: get`; `internal/integrations/mmm/client.go: CreateCloudUser, sessionToken, post`; `internal/integrations/mmm/cloud_user.go` |
| L5 | Classic provider facts → normalized, credential-redacted resource snapshot. No claim of anonymization. | `internal/integrations/classic/discovery.go: normalize, redactResource`; `internal/migration/service.go: CollectClassicInventory`; `internal/workflow/discovery.go: Resource` |
| L6 | Local discovery invocation → Eino; graph input references discovery ID, not a secret. | `internal/workflow/discovery.go: GraphInput`; `internal/agents/discovery.go: Runner.Run, NewDiscoveryGraph` |
| L7 | Eino tools → saved snapshot, scope supplied by graph; no external MCP server or direct provider mutation. Returned facts can enter later model requests. | `internal/tools/discovery.go: NewDiscoveryTools`; `internal/agents/discovery.go: newAnalysisGraph` |
| L8 | Local graph → Groq; prompt, categories/up to ten initial VMs, tool schemas/results; Groq key used by adapter for request authentication. | `internal/agents/discovery.go: prepare, pre, WithTools`; `internal/model/client.go: NewGroqChatModel` |
| L9 | Groq → graph; proposals/findings/usage, bounded and validated before acceptance. | `internal/agents/discovery.go: post, finish, validateToolArguments, decodeJSON`; `internal/migration/service.go: SaveAnalysis` |
| L10 | Graph → evidence validation and human pause; review state reloaded on resume. | `internal/agents/discovery.go: await_human_review, save_handoff, Runner.Run`; `internal/migration/service.go: ReviewDiscovery, ApproveHandoff` |
| L11 | Review → operator via same-origin API/UI; findings, blockers, two-VM selection and current version/hash. | `internal/api/server.go: selection, review`; `internal/workflow/discovery.go: ValidateSelection`; `web/src/pages/detail.ts` |
| L12 | Dashed future handoff; later agents/migration execution not implemented. | `internal/agents/` contains discovery implementation; `web/src/pages/common.ts` displays later stages unavailable; original `Agentic_AI_Migration_Architecture.docx` describes future design. |

## Additional evidence and qualifications

- `go.mod`: Go 1.26.5, Eino v0.9.22, OpenAI-compatible adapter v0.1.13. Eino is a compiled dependency today. Vendored source is still required for the intended release build; no `vendor/` was added.
- `internal/postgres/store.go`: AES-256-GCM with random nonce and record-bound associated data for credential rows; checkpoint bytes and metadata are not application-encrypted. No full-database encryption claim.
- `internal/config/config.go`: no current environment switch for local inference. MMM settings remain required at startup even when discovery-only UI bypasses registration.
- `internal/clouduser/service.go`: matching identity/region/provider and `CLOUDUSER_STATE_READY` are required; registration time is local first confirmed-ready time; uncertain outcomes retain ID; verification does not replay creation.
- `internal/observability/`: safe fixed categories and bounded labels; no prompt/response/tool-argument telemetry. Correlation identifiers remain sensitive operational metadata and need access controls.
- `deploy/monitoring/compose.yaml`, `tempo.yaml`, `loki.yaml`, `config.alloy`, and Grafana provisioning: local listeners/datasources, persistent volumes, explicit image tags, disabled reporting/update/plugin fetch features as configured. Remote HTTPS trace export remains configurable.
- The repository’s reference application folders (`models/`, `services/`, `handlers/`, `rmm/`) are not used as evidence of active backend capabilities and were unchanged.
- The original architecture DOCX describes five stages and broader future operations. Current source controls the claims in this customer document. No LangSmith dependency is claimed.
- Application telemetry sanitization is not a guarantee about customer proxies, host agents, the database, provider logs, or third-party infrastructure.
- Default application/network destinations are not a complete packet-level egress inventory. OS DNS/time/update traffic, proxy traffic and provider-side calls require customer validation. No provider retention/residency guarantee was researched or asserted.

## Official references

Links were opened using web research while preparing the document (8–9 November 2026). Facts about this pinned implementation use repository evidence; newer documentation does not establish features present in the pinned source.

1. [Go modules: vendoring](https://go.dev/ref/mod#vendoring).
2. [Eino BaseChatModel, pinned v0.9.22](https://github.com/cloudwego/eino/blob/v0.9.22/components/model/interface.go); [Eino overview](https://www.cloudwego.io/docs/eino/overview/).
3. [Groq OpenAI compatibility](https://console.groq.com/docs/openai).
4. [IBM SoftLayer authentication](https://sldn.softlayer.com/article/authenticating-softlayer-api/), including the distinction between IBM Cloud IAM keys and legacy Classic keys.
5. [Red Hat security update policy](https://access.redhat.com/security/lifecycle-security-update-policy).
6. [Red Hat Enterprise Linux lifecycle](https://access.redhat.com/support/policy/updates/errata).

Red Hat is a presentation reference for component inventory, responsibility, updates and lifecycle; no policy language or support period is adopted as a MaaS commitment.

## Document verification

- Generated DOCX using python-docx; exported SVG/PNG diagrams from local editable diagram source.
- Rendered Word document to PDF using LibreOffice 24.2; verified **10 A4 pages**.
- Inspected a full ten-page contact sheet and individual page renders, including the connectivity table and both diagram pages. Corrected overly wide diagram layout and overlapping labels before final export.
- Checked DOCX hyperlink/image relationships, final PDF page headings/text boundaries, and existence of cited repository paths.
- Checked documentation content for accidental deployment-specific values. Only public provider domains, loopback addresses, configuration names, and generic placeholders appear; no real configuration or runtime inventory was read into the generator.
- No application source/configuration or services were changed. Authoring tooling ran in a separate disposable Docker container, not in the application environment.
- No application tests were rerun because this change is documentation only. No live IBM, Groq or RackWare requests, packet captures, offline installation, Linux compatibility certification, security assessment or release packaging tests were performed.

## Customer deployment validation still required

Validate egress with customer DNS/proxy/firewall logs; verify endpoint certificates and least privilege; approve model-bound metadata/provider terms; test configured database/monitoring paths; test backups/recovery and update/rollback; verify offline install materials if required. An actual release needs a component/license inventory, integrity metadata, supported-platform matrix and lifecycle commitments before production acceptance.
