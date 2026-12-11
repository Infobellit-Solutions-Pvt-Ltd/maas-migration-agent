# MaaS migration design stages

Discovery and Source Design use deterministic Go rules and fixed Eino Compose graphs. Discovery reads IBM Classic network/compute/storage inventory and IAM-visible IBM Cloud service-instance metadata; Source Design generates a Draw.io diagram locally. Profile Mapping proposes compute targets from the local workbook catalogs. Target Design compares two VPC networking drafts and produces local SVG diagrams. None of these stages calls an LLM. Go **1.26.5**, Eino **v0.9.22**, and the existing module pins remain unchanged.

The Phase-1 **orchestration API** (`cmd/orchestration-api`) persists Discovery executions, artifacts, validations, and audit rows in **PostgreSQL** when `DATABASE_URL` is set (see below). The optional local chat workspace (see [Chat workspace](#chat-workspace)) is a loopback-only UI over the same stages. Optional guided CLI capture records local design confirmation and landing-zone inputs. Explicit `-provision` mode authenticates IBM CLI and prepares a Terraform plan; a separate exact-plan confirmation is required to create a closed network skeleton. The RackWare MMM client, standalone Groq connector, and reusable inventory tools remain separate libraries. Existing distribution documentation under [docs/](docs/README.md) is historical.

## Orchestration API (Discovery persistence)

```powershell
docker compose up -d
copy .env.example .env   # set DATABASE_URL / IBM_API_KEY in .env
go run ./cmd/orchestration-api -addr 127.0.0.1:8080   # loads .env from repo root
# Escape hatch without DB: go run ./cmd/orchestration-api -store memory -addr 127.0.0.1:8080
```

Migrations embed under `internal/store/migrations/` and apply on startup. Inspect Discovery outcomes:

```text
GET /v1/projects/{id}/stages/discovery/executions
GET /v1/projects/{id}/stages/discovery/executions/{eid}
GET /v1/projects/{id}/stages/discovery/executions/{eid}/result
GET /v1/projects/{id}/stages/discovery/validation
GET /v1/projects/{id}/stages/discovery/artifacts
GET /v1/projects/{id}/history
```

SQL (optional): `SELECT attempt_no, state, outcome, failure_category, output_artifact_id FROM agent_executions;`

## Run the stages

Run from the repository root. Load your environment file explicitly; the Go constructors and commands do not load `.env` themselves.

```bash
cp -n .env.example .env  # Preserve an existing .env
chmod 600 .env
# Edit .env with your IBM Cloud API key.
set -a
source .env
set +a

go run ./cmd/discovery -output discovery.json
```

Only `IBM_API_KEY` is required. The Classic client uses Basic authentication with literal username `apikey`. The managed-service client exchanges that same key at `https://iam.cloud.ibm.com/identity/token` and uses the resulting bearer token at `https://resource-controller.cloud.ibm.com/v2/resource_instances`. Classic discovery connects to `https://api.softlayer.com/rest/v3.1`. Credentials and tokens are never command-line flags or graph inputs. These three HTTPS destinations need outbound access. Eino executes in the backend process; no hosted orchestration service or Groq request is used.

Discovery flags:

| Flag | Default | Purpose |
|---|---|---|
| `-mode` | `autonomous` | Temporary test default; `assisted` also supported |
| `-timeout` | `10m` | Overall deadline |
| `-provider-timeout` | `30s` | Provider request timeout |
| `-output` | `discovery.json` | New full result JSON |
| `-include-subnets` | `false` | Also collect read-only Classic subnet records and mark the snapshot subnet-scoped |

Both timeouts must be positive. Provider pagination and response-size limits remain bounded. Removed model/tool/token budget flags are rejected. Transient provider failures (IBM rate limits and 5xx responses, timeouts, and transport errors) are retried up to three attempts with a 2-second, then 4-second backoff, all within the overall `-timeout`; each attempt is recorded in `discovery.json`. Credential, permission, identity-link, limit, invalid-input, and other HTTP-status failures are never retried. Discovery never calls MMM or starts Source Design.

Run Source Design separately:

```bash
go run ./cmd/source-design \
  -input discovery.json \
  -output source-design.json \
  -diagram source-design.drawio
```

Source Design requires no provider configuration or internet access. Its defaults are `-mode autonomous`, `-timeout 30s`, `-max-resources 5000`, and `-max-xml-bytes 10485760`. All limits must be positive. Input must be strict JSON in a regular file no larger than 64 MiB; unknown fields and trailing JSON are rejected.

Discovery and Source Design support `-h`. Use `-mode assisted` for results pending operator review. This mode saves a result; it does not collect a human approval or start another stage.

## Chat workspace

```bash
go run ./cmd/workspace            # http://127.0.0.1:8080
```

A local chat UI runs Discovery → VM selection → Source Design → Profile Mapping → Target Design → landing-zone capture in order. Type `start`, or for example `I want to move 2 VMs`; the chat lists the discovered VMs and requires exactly that many to be ticked. The selection becomes Target Design's `selected` requirement. Source Design and Profile Mapping still run on the full inventory; the chat shows mappings for the selected VMs only.

Discovery runs live when `IBM_API_KEY` is set in the server environment; otherwise it loads `-discovery` (default `discovery.json`). The key never reaches the browser or an artifact. Each run saves `0600` artifacts under `-runs/<timestamp>/` (default `out/runs`). The server binds only to loopback addresses, rejects non-local `Host` headers and non-JSON posts, and runs one stage at a time. Approving a target option in the UI is local design confirmation only and captures the landing-zone request.

Each completed stage records its progress and artifact SHA-256 digests in `run-state.json`, written atomically. After an interruption, `go run ./cmd/workspace -resume out/runs/<timestamp>` reopens the run at its last completed stage after verifying every recorded digest, so completed work is not repeated. A plan or apply that was already attempted is never replayed. If discovery fails permanently, or a required inventory category is incomplete, the run stops for an engineer: `failure.json`, `engineer-handoff.json` and `engineer-handoff.md` are written to its folder, no run stays active, and the UI reports `needs_engineer`. A stopped run cannot be resumed; fix the cause and start a new discovery.

When `IBM_API_KEY` is set, a **Provision** step follows, the same flow as `cmd/landing-zone -provision`:
- It asks for an existing resource group and the CIDRs, then runs IBM CLI login and Terraform init, validate and plan in `<run>/terraform/`.
- It shows the plan and applies only after you type the exact phrase `apply <plan sha256>`.
- Apply runs on the server context, not the browser request, so closing the tab does not interrupt it. Ctrl+C on the server does cancel it.
- Each run plans once and applies once. An uncertain apply (`reconciliation_required`) locks the run: check IBM Cloud manually and do not retry.
- Terraform state is never served to the browser. Destroy is not available from the UI.

Flags: `-terraform-dir` (default `vsi-landing-zone-2`) and `-operation-timeout` (default `10m`). `-resume <run-dir>` reopens a saved run under `-runs` instead of starting a new one.

## Network and managed-service collection

| Category | Read-only provider source | Observed facts |
|---|---|---|
| Routers | `SoftLayer_Account.getRouters` | Identity, hostname, datacenter, reported owner; provider infrastructure is labeled separately |
| Gateways | `SoftLayer_Account.getNetworkGateways` | Public/private VLAN references, inside VLANs, hardware members, associated firewall |
| Firewalls | VLAN `networkVlanFirewall` and gateway `networkFirewall` | Identity, location, VLANs, gateway, and observed rule metadata (order, action, protocol, ports, source/destination CIDR, status); no rule notes, credentials, or management data |
| Application delivery controllers | `SoftLayer_Account.getApplicationDeliveryControllers` | Identity, location, management IP and VLAN |
| Classic load balancers | `SoftLayer_Network_LBaaS_LoadBalancer.getAllObjects` | Identity, location, hostname/address, operating status and reported backend endpoints |
| Managed services | Resource Controller `GET /v2/resource_instances?type=service_instance` | Instance GUID/CRN, name, cloud account, region, catalog service/plan, group and state |

Sources: [SoftLayer Go SDK](https://github.com/softlayer/softlayer-go/blob/master/services/account.go), [VLAN relationships](https://sldn.softlayer.com/reference/datatypes/SoftLayer_Network_Vlan/), [gateway relationships](https://sldn.softlayer.com/reference/datatypes/SoftLayer_Network_Gateway/), [Classic load-balancer listing](https://sldn.softlayer.com/reference/services/SoftLayer_Network_LBaaS_LoadBalancer/getAllObjects/), [IAM exchange](https://cloud.ibm.com/docs/iam?topic=iam-iamtoken_from_apikey), and [Resource Controller](https://cloud.ibm.com/apidocs/resource-controller/resource-controller).

The API key needs Classic read access and permission for `resource-controller.instance.retrieve`. Results contain only what that identity can see; a successful empty response does not prove there are no services elsewhere in the account. A denied collection is recorded as incomplete and cannot automatically pass the test policy. IAM tokens live only within one collection. Service parameters, resource keys, credentials, free-form descriptions, certificates and deprecated binding APIs are not collected. Pagination stays on the configured Resource Controller endpoint and fixed instance-list path; redirects, duplicate IDs, repeated cursors, oversized responses and page-limit exhaustion fail safely while retaining prior results.

Classic numeric account IDs and IBM Cloud account IDs remain separate. Region values such as `global` or `us-south` are not converted into datacenters. Gateway/firewall/ADC placement may be derived only from consistent explicit collected references and is recomputed on every normalization. VLAN-router, VLAN-gateway, firewall and gateway-member links remain observed relationships; no verified traffic is claimed. Load-balancer backend addresses remain reported endpoints, without guessing their workload identity.

Managed-service discovery inventories the Resource Controller registration. It does not yet enumerate Kubernetes cluster internals, COS buckets, database endpoints, or each service's application/network attachments. These need service-specific read APIs; `service_attachments_unverified` keeps that limitation visible. A deployment CRN identifies a provisioning target, not a network attachment. No cross-account equivalence is inferred from the Classic account number.

Rerun Discovery to collect the new categories, using a new output filename:

```bash
go run ./cmd/discovery -output discovery-services.json
jq '.inventory.categories' discovery-services.json
jq '.inventory.resources[] | select(.kind == "router" or .kind == "gateway" or .kind == "firewall" or .kind == "managed_service")' discovery-services.json
```

## Test acceptance and missing evidence

**Autonomous-by-default is temporary test behavior. Automatic acceptance is never authorization to prepare, provision, migrate, or change infrastructure.**

The versioned policy is `inventory-design-test-v6`. It records mode, status, policy version, and canonical input hash. Source Design also binds its result review to the validated artifact hash. Status is one of:

| Status | Meaning |
|---|---|
| `automatically_accepted` | Autonomous checks found no stage blockers |
| `blocked` | Autonomous checks found missing or conflicting required evidence |
| `pending` | Assisted result awaits operator review |

`requires_review` is derived from this status; it is false only for automatic test acceptance. `analysis_status: completed` means deterministic rules finished, independently of acceptance. `rules_engine` identifies `deterministic-go-v6`.

Acceptance requires all ten inventory categories (VMs, hardware, VLANs, storage, routers, gateways, firewalls, ADCs, load balancers, and managed services) complete with consistent counts, valid identities and values, known Classic datacenters or managed-service deployment regions, and resolved nonconflicting references. Compute needs OS/version and observed VLAN membership. An empty inventory cannot be automatically accepted.

Workload access, application dependencies, routing/traffic, and storage attachment verification remain **warnings for later stages**. Inventory collection does not establish them. Findings have `blocker` or `warning` severity.

Placement comes from provider facts. VLANs request datacenters explicitly. Classic subnet collection is off by default. With `-include-subnets`, Discovery reads `SoftLayer_Account.getSubnets` read-only and keeps subnet records for Source Design; each subnet must link to a VLAN, and its routing is reported as unverified. Without the flag, subnet records are excluded, including when reading older snapshots. Firewall rules are observed metadata only (at most 1000 per firewall) and are never converted into VPC security groups or ACLs. Storage collection requests both `serviceResource.datacenter[id,name]` and `billingItem.location[id,name]`, plus the storage type and explicit `iscsiLuns[id]` references. Billing-location IDs count only if they match `SoftLayer_Location/getDatacenters`; the catalogue is requested once per storage collection, only when there is billing-location evidence to check. The request uses the configured HTTPS endpoint and deadlines, an 8-MiB response limit and a 10,000-entry bound; there are no retries. No billing amounts, passwords or credentials are requested.

`placement_evidence` retains the verified source and datacenter. Matching service-resource/billing observations agree; service-resource provenance is preferred when both agree. Disagreement produces `placement_conflict`, leaves the datacenter unresolved, and blocks acceptance. Container `storage_volume_ids` reference the separately collected storage LUNs. A container can derive placement only when **all** referenced concrete LUNs are present, belong to the same account, and agree on a datacenter. Each derived `placement_evidence` entry records `source: iscsi_lun` and its `resource_id`. Unknown children, containers referencing containers, cycles, and conflicting observations never establish placement. Saved derived observations are discarded and recomputed from the current referenced facts. The topology draws `storage_volume_membership` edges, not VM attachments.

A failed required catalogue lookup preserves collected storage, marks its category incomplete, and reports `storage_location_lookup_failed`. A non-datacenter billing location does not establish placement. `NAS` and `NAS_CONTAINER` are never exempted solely by name or type. Storage with no verified placement remains unknown. No names or IP ranges are used to invent placement, routers, routes, or attachments.

Classic discovery calls the subnet list only with `-include-subnets`; it never calls routing or subnet IP-address APIs. It keeps workload IP addresses and observed VLAN membership. Older JSON files remain readable; their subnet records and references are excluded before stage evaluation and diagram generation.

Autonomous blockers return exit code `1` **after saving valid results**. The CLI prints bounded blocker-code counts, such as `datacenter_unknown=10, missing_vlan=1`, without resource values. Inspect the saved review, category diagnostics, and findings:

```bash
jq '{analysis_status, rules_engine, review, categories: .inventory.categories}' discovery.json
jq '.findings[] | select(.severity == "blocker")' discovery.json
```

If collection fails after account validation, retained facts are saved with safe diagnostics and the command exits unsuccessfully. A failed account validation produces no output. Do not blindly repeat the command: inspect the evidence and choose a new output filename for an explicit rerun.

Source Design normally requires all ten collection categories complete. To draft from valid partial collection:

```bash
go run ./cmd/source-design -input discovery.json -allow-partial \
  -output partial-source-design.json -diagram partial-source-design.drawio
```

Incomplete collection cannot receive automatic acceptance. Assisted mode can save a pending partial draft. Malformed facts or conflicting identities still fail validation and produce no successful artifact.

Old saved discoveries remain readable, including files with failed model analysis. Source Design ignores saved findings/acceptance as authority, normalizes facts and recomputes the policy. Old snapshots without the new categories require `-allow-partial` for a blocked, review-required draft. Old snapshots may also lack placement that the new IBM masks collect; rerun discovery explicitly to obtain those facts. Editing a saved `review` or `requires_review` field cannot bypass checks.

## Output files and diagrams

The discovery JSON contains account identity, normalized inventory, category completeness and safe errors, deterministic findings, execution status, and review metadata. The Draw.io file contains **Classic Architecture** and **Managed Services** pages. Classic uses datacenter containers, public/private VLAN colors, compact IBM icons, and orthogonal links. Network bands are context, not discovered routes. VM and hardware views repeat only for known observed VLAN memberships, with an explicit same-resource label. JSON retains one canonical resource. Membership links select their matching VLAN view; other links select the first canonical view. Managed services group separately by cloud account and region.

The diagram omits the findings/evidence panel. Findings remain in JSON for inspection and review decisions. Source Design JSON contains topology, findings, input hash, full XML, XML hash, rules hash, renderer version, and review metadata.

Sort order and hashes depend on facts, not timestamps, resource ordering, model findings, or saved acceptance metadata. Identical canonical facts and the same mode/rules/renderer produce identical XML. Changing mode can change the status banner and artifact hash without changing the inventory hash.

Resource cards embed supplied IBM architecture SVGs: server for VMs, bare metal for hardware, router for observed routers, gateway for gateways, load balancer for ADCs/load balancers, network for VLANs/firewalls/managed-service metadata, and storage for network storage. Symbols identify categories; a generic managed-service symbol does not classify its product. Assets live in `internal/sourcedesign/drawio/icons/assets/` and are copied unchanged from the reference folder. No external image downloads are needed. Only the exact embedded assets pass artifact validation. Validation also requires both pages, every expected resource view, and each observed relationship exactly once; it rejects invented aliases and cross-page references. Workload view expansion is capped at 20,000 views in addition to the configured resource/XML limits. Resource names never infer router roles.

Renderer v11 uses the clean Classic layout (public/private rails, FCR/BCR lanes, VLAN pods, VRA Associated VLAN only when observed) with a compact review banner: **Awaiting review**, **Test checks passed**, or **Evidence incomplete**. Unknown groups say **Datacenter unknown** or **VLAN unknown**. Links show observed membership, not verified traffic. Open the `.drawio` file in the locally installed Draw.io/diagrams.net desktop application using **File → Open**.

Files are created with `0600` permissions. Output directories must exist. Existing destinations, including symlinks, are refused. Source Design checks both destinations before running and cleans up its newly created files if the pair save fails. This is not a multi-file atomic transaction: use a private directory and allow saving to finish before reading. Abrupt termination or cleanup failures can leave files requiring manual review.

Ctrl+C/SIGTERM cancel execution. Exit codes: `0` success/help or assisted pending output; `1` execution, blocked autonomous acceptance, input-file, or output failure; `2` invalid arguments/configuration. `go run` reports a child failure as its own nonzero status; build executables when scripts need exact exit codes:

```bash
mkdir -p bin
go build -o bin/discovery ./cmd/discovery
go build -o bin/source-design ./cmd/source-design
```

## Composition and package responsibilities

```text
cmd/discovery/                    Environment, Classic/managed-service/agent composition, one run
cmd/source-design/                Strict local input, one design, private outputs
internal/discovery/               Credential-bearing collection service; fixed rules graph
internal/evidence/                Inventory validation, placement, hashing and review checks
internal/sourcedesign/             Fixed design graph, topology and artifact validation
internal/sourcedesign/drawio/      Deterministic layout, XML, reviewed rules and embedded icons
internal/integrations/classic/     API-key validation and bounded inventory reads
internal/integrations/ibmcloud/    IAM exchange and metadata-only service-instance collection
internal/integrations/mmm/         Standalone RackWare authentication/create/lookup client
internal/model/                   Standalone Groq constructor for future agents
internal/tools/                   Reusable inventory tools over an injected InventoryReader
internal/commandio/               Bounded strict input and exclusive private output creation
internal/profilemapping/          Fixed graph, source validation and compute proposals
internal/targetdesign/            Fixed graph, VPC rules, two options and local SVG rendering
internal/landingzone/             Fixed input-validation and capture graph; no cloud operations
internal/landingzonecli/          Shared saved-artifact review and bounded customer-input prompts
internal/landingzoneprovision/    Saved-plan validation, exact approval and execution status
internal/integrations/terraform/  Isolated IBM CLI session and fixed Terraform subprocesses
cmd/landing-zone/                Capture inputs and optionally provision an approved saved plan
cmd/target-design/                Offline Source Design + Profile Mapping → Target Design
skills/vpc-design/               Reviewed local architecture reference (not model middleware)
rules/target_design*              Versioned policy metadata and pinned optional IBM asset map
cmd/profile-mapping/              Offline Source Design → Profile Mapping command
profile-mapping/                  Reused independent module with embedded workbook catalogs
```

Consumer-owned interfaces remain narrow: Discovery consumes `ClassicClient`, `ManagedServiceClient`, and `Analyzer`; Source Design consumes `Builder` and `Renderer`. Pure normalization, hashing, layout and policy functions need no interfaces. The evidence package has no subnet routing/classification rules: it keeps subnet records only for subnet-scoped snapshots (each must link to a VLAN), and checks firewall rule identity, port ranges, and duplicates; current checks cover collection completeness, identities, OS/VLAN evidence, references and placement. The graph receives account identity, copied inventory, and mode; IBM credentials remain outside it. The old discovery-only prompts, skills, snapshot-tool loop and model budgets were removed. Generic tool constructors remain independently testable but are not connected to any current stage.

The complete Discovery composition is:

```go
package example

import (
    "context"
    "time"

    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/ibmcloud"
)

func Discover(ctx context.Context, apiKey string) (discovery.Result, error) {
    client, err := classic.NewClient(classic.Config{Timeout: 30 * time.Second})
    if err != nil {
        return discovery.Result{}, err
    }
    defer client.Close()
    managed, err := ibmcloud.NewClient(ibmcloud.Config{Timeout: 30 * time.Second})
    if err != nil {
        return discovery.Result{}, err
    }
    defer managed.Close()
    agent, err := discovery.NewAgent(ctx)
    if err != nil {
        return discovery.Result{}, err
    }
    service, err := discovery.NewService(discovery.Dependencies{
        Classic: client, ManagedServices: managed, Analyzer: agent,
    }, discovery.ServiceConfig{
        Timeout: 10 * time.Minute,
        Mode: evidence.Autonomous,
    })
    if err != nil {
        return discovery.Result{}, err
    }
    return service.Discover(ctx, apiKey)
}
```

Source Design composition is:

```go
package example

import (
    "context"
    "time"

    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
)

func Design(ctx context.Context, input discovery.Result) (sourcedesign.Result, error) {
    agent, err := sourcedesign.NewAgent(ctx, sourcedesign.AgentDependencies{
        Builder: sourcedesign.NewBuilder(),
        Renderer: drawio.NewRenderer(),
    }, sourcedesign.AgentConfig{
        Mode: evidence.Autonomous,
        Timeout: 30 * time.Second,
        MaxResources: 5000,
        MaxXMLBytes: 10 << 20,
    })
    if err != nil {
        return sourcedesign.Result{}, err
    }
    return agent.Generate(ctx, input)
}
```

Library constructors default an omitted mode to assisted; commands explicitly choose the temporary autonomous test default. Always inspect both result and error. No command automatically launches another stage.

## Profile Mapping

Profile Mapping is deterministic and offline. It consumes **Source Design JSON**, which retains Discovery's normalized inventory; it does not read the diagram as mapping instructions. No LLM, IBM, Groq or MMM calls are made. Its fixed Eino v0.9.22 graph is:

```text
START → validate_source_design → map_profiles → validate_mappings → END
```

```bash
# Expected account is an explicit caller assertion, not authentication.
ACCOUNT_ID=$(jq -r '.account_id' discovery.json)
go run ./cmd/profile-mapping \
  -input source-design.json \
  -account-id "$ACCOUNT_ID" \
  -output profile-mapping.json
```

No credentials are needed. Defaults are `-timeout 30s`, `-max-resources 5000`, `-max-input-bytes 67108864` and `-max-output-bytes 10485760`; all must be positive. Source and supplemental files use bounded strict JSON: unknown fields, malformed data, and trailing values are rejected. The combined serialized input is also bounded. New outputs use `0600` and refuse overwriting; choose a new filename for each run. Ctrl+C/SIGTERM cancels the graph. Exit codes: `0` for a proposal with every compute row resolved (including review-required fallbacks), `1` for execution/output failure or saved unresolved rows, and `2` for invalid arguments. A proposal containing incomplete source evidence still requires review.

The implementation reuses `profile-mapping/` through a local Go module replacement. Keep that folder in source/release builds. Its 94 VSI and 214 bare-metal rows are embedded snapshots, **not a live catalog**. The module's existing pinned YAML dependencies are reused; Go/Eino pins are unchanged. [`CatalogFingerprint`](profile-mapping/fingerprint.go) binds results to the exact validated YAML bytes. No legacy dynamic JSON adapters or profile-option heuristics are wired into the graph.

VSI matching uses an exact Classic preset when supplied and consistent with observed CPU/RAM; otherwise it requires catalog consensus for the CPU/RAM pair. Memory is in MiB and rounded **up** for integer-GiB sizing; an exact preset must agree without rounding. Unsupported combinations remain unresolved. No arbitrary nearest-size fallback is substituted.

Discovery now requests bare-metal `processorCount` and `processors[id,hardwareComponentModel[id,manufacturer,name,version]]` in the existing paginated `getHardware` call. Saved hardware resources retain nullable `processor_count` and a `processors` list with component `id`, `model`, `model_id`, `manufacturer` and `version`. Unknown models/counts remain unknown. Source Design preserves these fields in JSON without changing diagram layout. Profile Mapping consumes them automatically; no `-facts` file is needed when the observations are complete and supported by the catalog.

The processor `model` remains IBM's reported name. An explicit SKU in the name takes precedence; otherwise Profile Mapping uses the version with the explicitly observed Xeon/EPYC family. For example, `model: Xeon-Cascade-Lake` plus `version: 4210` resolves to `XEON4210` for catalog lookup. Conflicting name/version SKUs, mixed processors and unsupported SKU formats stay unresolved. No server is assigned `4210` from its family, cores or RAM. The catalog's `ProcessorIdentity` helper recognizes supported SKU formats, including Intel Xeon E-series names such as `E-2174G`; recommendation tables and matching algorithms are unchanged.

Hardware resources also carry an optional `hardware` object:

| Metadata | Saved fields |
|---|---|
| Server identity | `domain`, `serial_number`, `manufacturer_serial_number` |
| Total RAM | `memory_capacity_gb` (provider GB); existing `memory_mb` remains MiB |
| Memory modules | `memory_modules`: component/model IDs, model, manufacturer, version and both reported capacities |
| RAID | `raid_controllers`: component/model metadata and `raid_mode` |
| Interfaces | `network_interfaces`: ID, name, port, MAC, IP, status, current/maximum Mbps and observed VLAN ID |
| Recorded OS | `os_reference_code`, alongside existing OS name/version; no workload login verification |
| Storage permissions | `allowed_network_storage_ids`; permission does not establish a mounted/attached volume |

Physical disks retain their existing `capacity_gb` from the model and additionally preserve component `reported_capacity`, model ID/name, manufacturer and version. Memory component `capacity`/`model_capacity` and disk `reported_capacity` have unspecified native units; they are not silently converted or substituted for each other. Numeric-string and fractional values are accepted, unknown values remain absent, and contradictory observations remain visible. No boot disk, route, OS state or storage mount is inferred.

All collections use the existing paginated request, response-size limit and timeout. Component IDs, text and numeric values are validated; nested lists are canonically sorted before hashing. New strings are redacted at both collection and service boundaries. Serial numbers, MAC addresses and other inventory remain sensitive metadata in private `0600` outputs. These stages perform no LLM calls. Source Design preserves the metadata in JSON, without adding diagram edges for storage permission or changing its layout.

Older files will not gain processor information automatically. Rerun the three stages separately with new filenames:

```bash
go run ./cmd/discovery -output discovery-hardware-v3.json
go run ./cmd/source-design \
  -input discovery-hardware-v3.json \
  -output source-design-hardware-v3.json \
  -diagram source-design-hardware-v3.drawio
go run ./cmd/profile-mapping \
  -input source-design-hardware-v3.json \
  -account-id "$(jq -r '.account_id' discovery-hardware-v3.json)" \
  -output profile-mapping-hardware-v3.json
```

Inspect each saved result before continuing. Partial inventory still requires Source Design's explicit `-allow-partial` option. Missing processor attributes do not add a Discovery acceptance gate; Profile Mapping keeps incomplete, mixed-model or count-mismatched observations unresolved. Unsupported processors can remain unresolved even after successful collection.

Classic billing presets are still not collected. For older snapshots or genuinely missing processor attributes, supply verified source facts explicitly with `-facts workload-facts.json` when needed:

```json
[
  {"resource_kind":"vm","resource_id":"<discovered-vm-id>","classic_profile":"B1.4x16x100"},
  {"resource_kind":"hardware","resource_id":"<discovered-hardware-id>","processor":"EPYC-7642-2.3GHz","processor_count":2,"category":"equivalent"}
]
```

These are **operator-supplied facts requiring verification**, never target overrides. They must reference known compute IDs and cannot duplicate a resource. Processor facts fill only missing attributes; they cannot override observed models or socket counts. Explicit processor SKUs are compared using the catalog identity parser; model-name assertions without a supported SKU cannot override known identities. Mixed observed models or a component-list/count mismatch cannot be repaired by supplying an override. VM facts accept only `classic_profile`; hardware facts accept `processor`, physical `processor_count`, and optional category. Hardware categories are `equivalent` (default), `downsize`, `significant_downsize`, `upgrade`, `significant_upgrade`, and `bare_metal`. Discovery hardware CPU is total physical cores, not vCPU. Missing models/counts/SKUs, contradictory name/version or supplemental facts, and unsupported catalog combinations stay unresolved with specific safe findings. `source_processor` and `source_processor_count` record the effective source attributes alongside each hardware proposal. Fallbacks and downsizing are flagged explicitly; customer-facing catalog notes are retained, internal notes are excluded. Performance numbers are catalog estimates, not benchmarks of the discovered machine.

Disk identities, unknown capacities and fractional GB values remain observed data. Catalog boot/data-disk defaults are excluded from proposals; the first discovered disk is never assumed to be boot. Mapping does not determine storage attachment, architecture compatibility, licenses, region availability, pricing or capacity. Noncompute resources—including network devices, storage and managed services—remain in Source Design and are listed by ID under `excluded_resources`, without fabricated compute mappings.

Every result has `requires_review: true`. Saved Source Design acceptance flags and narrative findings are not authorization; source blockers are recomputed from facts. The caller's expected Classic account, canonical inventory hash, actual diagram hash, renderer/rules provenance, normalized supplemental facts, mapping policy `classic-profile-mapping-v4`, and catalog fingerprint bind the new `input_hash`. Diagram XML is opaque provenance at this boundary; Source Design owns its full diagram validation. Hashes detect inconsistent snapshots but do not authenticate their author or prove operator-supplied facts. There is no authenticated customer/project boundary, persistence, human-decision record or workflow controller in this CLI foundation. A future API must provide those controls; this stage grants no provisioning, preparation, migration or stage-advancement permission.

Library composition (inside this Go module):

```go
package example

import (
    "context"
    "time"

    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
)

func MapProfiles(ctx context.Context, accountID int64, source sourcedesign.Result,
    facts []profilemapping.WorkloadFacts) (profilemapping.Result, error) {
    agent, err := profilemapping.NewAgent(ctx, profilemapping.AgentConfig{
        Timeout: 30 * time.Second,
        MaxResources: 5000,
        MaxInputBytes: 64 << 20,
        MaxOutputBytes: 10 << 20,
    })
    if err != nil {
        return profilemapping.Result{}, err
    }
    return agent.Generate(ctx, profilemapping.Input{
        AccountID: accountID, SourceDesign: source, Facts: facts,
    })
}
```

`NewAgent` compiles the graph, `Generate` owns its timeout, `prepareInput` validates and canonicalizes facts/provenance, and `mapProfiles`/`mapWorkload` apply the existing catalog rules. Pure rules use concrete functions; the CLI's narrow runner interface is its testing seam. Nothing launches Target Design automatically. Verify the reused module separately with `(cd profile-mapping && go test ./...)`.

## Target Design (design only)

The fourth stage generates Target Design from Source Design and Profile Mapping
without credentials or network requests. By default it creates design artifacts only.
Opt-in `-guided -provision` hands off to the separate landing-zone execution flow
documented below; no migration jobs are implemented.

```bash
cp docs/examples/target-design-requirements.json target-requirements.json
chmod 600 target-requirements.json
# Edit the requirements before running the command below.
mkdir -p out
go run ./cmd/target-design \
  -source-design source-design.json \
  -profile-mapping profile-mapping-all-v2.json \
  -requirements target-requirements.json \
  -comms comms.json \
  -out out/target-001
```

Optional `-comms` is a JSON array of Discovery `communication_requirements` (from/to/protocol/port).
Without firewall rules on selected VLANs or `-comms`, D6 stays `NEEDS_INPUT` and diagrams are not written.

Fill in the expected account, explicit `vm:<id>`/`hardware:<id>` selection, one known
Classic datacenter, and an operator-verified target region/zone mapping. Select
mapped workloads in that datacenter; selection across datacenters blocks D1.
Specify the VPC name, address-prefix CIDR, subnet CIDR, and `public_workloads`—the
nonempty subset of selected workloads that would have public IPs in Option 2.
No TCP/UDP protocols, application ports, client return ports or traffic flows are
required. The template's region/zone and address ranges are illustrative choices,
not discovery facts. Review the source/on-prem ranges before asserting
`ranges_reviewed: true`, even if the reviewed lists are intentionally empty.
Classic subnet ranges are not inferred from workload IPs.

Both architecture options are generated:

- **Option 1:** a subnet public gateway for outbound internet access, without
  workload floating IPs.
- **Option 2:** floating IPs only on `public_workloads`; a public gateway serves
  the remaining private workloads. If all selected workloads are public, no
  gateway is added to this option.

`access: outbound_only` recommends Option 1; `inbound_outbound` recommends Option 2.
A floating IP is a public address associated with a VM network interface. This
stage proposes the association without reserving or assigning an actual address.

SG membership and a subnet Network ACL are shown as proposed controls.
`security_policy_status: deferred` means **no firewall policy has been generated**.
No allow rules or configured default actions are emitted. Detailed security design
is a later step; the diagram is not evidence that traffic is permitted or protected.
D1–D4 validate placement, addressing, usable capacity and architecture relationships;
D5/D6 are `DEFERRED`; D7 validates the explicit public-workload subset; D8 checks
required scope and placement inputs. All target profiles remain catalog proposals,
not guarantees of live regional capacity, images or migration compatibility.

The successful directory contains `design.json`, `diagram-option1.svg`,
`diagram-option2.svg`, and `report.md`. Open SVGs locally in a browser. These remain
SVG files, not native Draw.io diagrams. Each diagram has simple access labels and
one draft note; detailed explanations remain in the report. Every design requires
review and authorizes no cloud operation. BLOCK/NEEDS_INPUT saves only JSON/report
and exits `1`; edit the request and choose a fresh directory to rerun.
Malformed inputs/execution failures save no successful artifacts. Help/success exits
`0`, invalid flags/bounds exit `2`. Files are `0600`, directories `0700`; existing
outputs and symlinked output parents are refused. Parent directories must exist.
New files are cleaned on save failure; multiple-file writes are not atomic.

Defaults are `-timeout 30s`, `-max-resources 5000`, `-max-input-bytes 67108864`,
and `-max-output-bytes 10485760`. These positive bounds cover execution, the combined
input and all output files. IPv4 is currently supported. IBM reserves five subnet
addresses; provider quotas and deployment restrictions still need validation.
The former `-max-rules` flag is accepted as a deprecated positive compatibility
argument; it has no effect because this stage emits no security rules.

Older `ingress`, `egress` and `internal_flows` fields are accepted for saved-file and
Go API compatibility, but their transport policies are **not applied**, and the
report warns about that. Only when `public_workloads` is absent/null are legacy
ingress workload IDs reused, deduplicated and sorted as the public selection.
An explicitly empty public list needs input; it never silently falls back to old
fields. An explicit nonempty list takes precedence. Unknown JSON fields remain
rejected. The old policy-result fields/types are retained for Go compatibility,
but empty policy/default-action fields are omitted from new JSON output.

Run from the project root, or set `-app-dir` to the reviewed reference root. Local
rules metadata and `skills/vpc-design/SKILL.md` describe the architecture boundaries;
Go owns validation. Source and profile provenance are checked and mappings
recomputed. Hashes bind the canonical inputs and references; saved review flags
never approve a target. Version `target-design-v3` records the architecture-only
behavior and simplified diagrams.

Diagrams follow [IBM's placement and membership conventions](https://github.com/IBM-Cloud/architecture-icons#tools--conventions):
nested Cloud/Region/VPC/Zone/Subnet placement, dashed SG overlays, boundary ACLs and
labeled connectivity. The default build bundles the reviewed official IBM SVGs, so
`IBM_ICON_DIR` is **not required**. No runtime downloads occur. The manifest in
`rules/target_design_icons.json` pins 12 icon roles (11 original SVGs) to revision
`32d9c311b0dadb95f0fe4fa88b27f3af41c1dbc5`, with SHA256 validation. Region and zone
use IBM's generic location glyph with distinct labels; SG uses the security-group
glyph. Originals and provenance live under `internal/targetdesign/assets/`.

Optional `IBM_ICON_DIR=/path/to/architecture-icons` overrides the bundled assets
with a local checkout matching the manifest. Missing, changed or unsafe override
assets use labeled fallbacks with warnings; they are not silently replaced by the
bundle. The loader still enforces file containment, size limits and self-contained
SVG geometry, rejecting scripts, CSS, external references and cyclic local references.
Keep asset provenance/revision pinned when editing the map. IBM marks its SVG
catalog as being updated; these assets do not claim to be the latest Draw.io stencils.
The bundled-icon behavior introduced in v2 remains available in v3.

Library composition (inside this module):

```go
package example

import (
    "context"
    "time"

    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

func DesignTarget(ctx context.Context, input targetdesign.Input) (targetdesign.Result, error) {
    agent, err := targetdesign.NewAgent(ctx, targetdesign.AgentConfig{
        Timeout: 30 * time.Second,
        MaxResources: 5000,
        MaxInputBytes: 64 << 20,
        MaxOutputBytes: 10 << 20,
        AppDir: ".",
    })
    if err != nil {
        return targetdesign.Result{}, err
    }
    return agent.Generate(ctx, input)
}
```

`NewAgent` loads local references and compiles the fixed Compose graph. `Generate`
owns its deadline; `prepareInput` validates source/profile provenance;
`validateRequirements` gates both architecture options; `validateOptions` checks
placement, control identities and public-IP associations; `recommend` selects by access intent; `renderSVG` renders local artifacts;
`finish` generates the report and checks combined output size. Failed requirements
branch directly to the report. No command starts another stage automatically.
See [Target Design architecture](docs/TARGET_DESIGN_AGENT.md).

## Guided landing-zone input capture

On Linux, after generating Target Design, add `-guided` to review an option and enter the
customer's landing-zone inputs:

```bash
mkdir -p out
go run ./cmd/target-design \
  -source-design source-design.json \
  -profile-mapping profile-mapping-all-v2.json \
  -requirements target-requirements.json \
  -out out/target-guided-001 \
  -guided
```

The original command stays noninteractive when `-guided` is absent. An incomplete
or blocked design cannot start capture. Existing output directories are refused.
The guided flow displays the two saved diagram paths, asks for `1` or `2`, and
requires explicit `yes` or `no` for local design approval. Blank input is not an
approval. Declining ends normally with the design artifacts preserved.

To collect against an already saved design without generating diagrams again:

```bash
go run ./cmd/landing-zone \
  -design out/target-006/design.json \
  -out out/landing-zone-001
```

Both commands call the same capture agent in-process. Supply the seven fields in
this order; the Toronto values below are examples, not defaults derived from the
diagram:

| Prompt | Example | Default |
|---|---|---|
| Target Type | `Autoprovision` | `Autoprovision` (only supported type) |
| Region | `ca-tor` | Required |
| Zone | `ca-tor-1` | Required |
| VPC name | `tor-lz-vpc` | Required |
| Subnet name | `tor-lz-windows-1` | Required |
| Security Group name | `tor-lz-windows-sg` | Required |
| Public IP | `NO` | `NO`; accepts `YES` or `NO` |

Names must be 1–63 lowercase letters/digits/hyphens, start with a letter and end
with a letter/digit. Zone syntax must match the supplied region with a positive
numeric zone suffix. Invalid fields can be corrected without echoing their values.
These checks establish syntax only; they do not prove account availability or
resource existence. Inputs may differ from the reviewed design: synchronization
is explicitly **not checked** in this phase. No source design values or credentials
are automatically copied into the form.

The resulting `landing-zone-request.json` includes the proposed request, selected
option, exact design-JSON and selected-SVG SHA256 hashes, original design input hash
and policy version, local OS UID identity, and UTC approval timestamp. The design
and diagrams are checked for changes before/after input collection. The record is
`status: captured`, `design_sync_status: not_checked`, and
`execution_status: not_started`. Local unsigned confirmation is **not authentication
or authorization for Terraform execution**. Target Design's original
`requires_review` proposal field is not rewritten.

Guided capture saves the request beside the diagrams; standalone capture creates
a new `0700` directory. Parent directories must exist and outputs must be new. Files are exclusively created with `0600` permissions.
A failed, canceled or EOF-terminated form saves no partial request, and existing
design artifacts remain intact. On Linux, Ctrl+C/SIGTERM releases an owned pollable input handle without changing
the inherited shell input flags. Human
input time does not consume the execution timeout; caller cancellation still applies.
A successful capture or declined approval exits `0`; failure/EOF/cancellation exits
`1`; invalid arguments/configuration exit `2`. With `go run`, the wrapper's exit
status can differ from its child; build the command for scripting.

Standalone defaults: `-timeout 30s` per validation execution,
`-max-design-bytes 67108864` for the design JSON and both SVGs combined,
`-max-input-bytes 65536` for operator input and the agent input,
`-max-output-bytes 65536` for the captured JSON. All bounds must be positive. Lines
are bounded to the 256-byte input buffer. Guided capture uses the same input bounds
and a maximum 64-KiB record within the remaining Target Design output budget.

Without `-provision`, capture makes no IBM API calls, loads no credentials, and runs
no Terraform. `Autoprovision` alone does not trigger creation.

### Opt-in Terraform execution

Install IBM Cloud CLI and Terraform >=1.9.0 and <2 on the Linux host. The IBM provider
is pinned to 1.80.3. No VPC CLI plugin is needed: core CLI commands handle login and
account identification; the Terraform provider creates resources.

Load the environment explicitly (the application never sources `.env`):

```bash
set -a
source .env
set +a
```

`IBM_API_KEY` must be exported. Do not put it in CLI arguments or Terraform variables.
For a previously captured request:

```bash
go run ./cmd/landing-zone \
  -request out/landing-zone-001/landing-zone-request.json \
  -provision
```

To review a saved design, capture inputs, and plan in one session:

```bash
go run ./cmd/landing-zone \
  -design out/target-006/design.json \
  -out out/landing-zone-002 \
  -provision
```

Alternatively append `-guided -provision` to the Target Design command with a **new**
output directory. Both paths ask for an existing resource group (default `Default`),
a canonical IPv4 VPC prefix, and a contained subnet CIDR. Subnet size validation
follows [IBM’s documented /9–/29 range](https://cloud.ibm.com/docs/vpc?topic=vpc-about-subnets-vpc). Select ranges appropriate
to your environment; source-range overlap and design synchronization are not checked.
Public IP must be `NO` for execution. Customer names and the selected zone are retained
exactly. The subnet uses a deny-all ACL; the named default security group has no rules.
No VSI, floating IP, public gateway, Transit Gateway, Classic connection, or migration
is created. The original multi-zone module was replaced with direct IBM resources
in `vsi-landing-zone-2/` to preserve exact customer names and this smaller scope.

The internal sequence is IBM CLI login → account identification → Terraform init →
validate → saved plan → scope checks → operator confirmation → apply saved plan.
Login uses `IBMCLOUD_API_KEY` in an isolated private CLI home; the provider uses
`IC_API_KEY`. The API key is never written to tfvars, the plan inputs, agent state,
or command output. The isolated CLI token cache is removed on normal shutdown;
forced termination may require removing the private temporary session directory.
Keys necessarily exist in child process environments; protect host access.
Your normal IBM CLI session remains untouched.

Review the displayed account, names, ranges and creation list. Creation requires typing
`apply <displayed plan SHA256>` in that session. Any other answer saves the plan only.
This is local operator confirmation, not a multi-user authenticated approval service.
Default `-operation-timeout 10m` bounds each subprocess. `-terraform-dir` defaults to
`vsi-landing-zone-2`; its four configuration files must match the built-in manifest.
Changing the reviewed template requires updating that manifest and rebuilding.

The request directory gets a fresh `terraform/` workspace with private permissions,
`execution-plan.json`, saved `tfplan`, the provider lock, approval record, state and
`terraform-outputs.json`. Read `execution-status.json` for current execution state;
the original capture's `execution_status: not_started` is a capture-time snapshot.
Never commit these deployment artifacts. The workspace cannot be reused by this CLI.
There are no automatic retries, rollback, or destroy commands; the workspace `-resume` flag reopens a saved run but never replays plan or apply. Interrupted
apply is `reconciliation_required`: inspect state and IBM resources before any further
attempt. A completed apply followed by output-export failure may already have created
resources; `applied` status must not be treated as permission to replay creation.

Init downloads the pinned provider unless already supplied offline. Login, account
lookup, plan and apply contact IBM APIs. Local checks exercised fixtures, provider-mocked
plans, init and validate; live IAM permissions, account JSON, regional availability
and real apply remain deployment checks. No live cloud resources were created during
implementation.

Library composition (inside this module):

```go
package example

import (
    "context"
    "time"

    "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
)

func CaptureLandingZone(ctx context.Context, input landingzone.Input) (landingzone.Result, error) {
    agent, err := landingzone.NewAgent(ctx, landingzone.Config{
        Timeout: 30 * time.Second,
        MaxInputBytes: 64 << 10,
        MaxOutputBytes: 64 << 10,
    })
    if err != nil {
        return landingzone.Result{}, err
    }
    return agent.Generate(ctx, input)
}
```

The agent's fixed `validate_request → build_captured_result` graph uses only plain
request/reference/confirmation types. CLI interaction owns prompts, clock, operator
identity and file writes through consumer-owned `Generator` injection and the
shared private-output utilities. No framework objects or credentials enter records.

## Safe diagnostics and retained clients

Category failures include `error_code` and `error_description`. Examples include `provider_response_decode_failed`, `provider_identity_conflict`, `provider_pagination_invalid`, `provider_http_error`, `provider_timeout`, and `provider_transport_error`. Credential, permission, collection-limit, and evidence failures have fixed categories/descriptions too. These describe the failure without serializing raw provider text, HTTP bodies, API keys, authorization headers, prompts, or model conversations. No logging framework is introduced by this change.

Inventory files contain infrastructure metadata such as resource names, IDs, OS details and IP addresses; treat them as sensitive. They are not anonymized. Current stages send no inventory to an LLM. The retained Groq connector requires its own provider configuration only when explicitly composed by a future caller; local Eino execution alone is independent of that connector.

The unchanged MMM client uses configured HTTPS/TLS, cached sessions, `clouduser add`, and read-only `clouduser show`. Creation is not automatically replayed. Durable registration, readiness decisions, and migration authorization belong to a future application. No current command calls MMM.

## Verification

Use Go **1.26.5**, `golangci-lint` v2, and a C compiler for race detection:

```bash
make test
make race
make vet
make lint
make build
```

Without `make`, run:

```bash
go test ./cmd/... ./internal/...
CGO_ENABLED=1 go test -race ./cmd/... ./internal/...
go vet ./cmd/... ./internal/...
golangci-lint run ./cmd/... ./internal/...
go build ./cmd/... ./internal/...
```

Tests use local HTTPS fixtures and fakes, including retained Groq/MMM tests; no live cloud/model calls are required. Uncached dependency builds may download modules. Root `models/`, `services/`, `handlers/`, `rmm/`, and `source design/` remain unchanged reference code. Root-wide `go test ./...` and `go mod tidy` include unrelated reference imports; scope checks to the active packages. Existing dependency pins, real `.env`, original architecture documents, previous outputs and running services are not changed by this implementation.

Profile Mapping verification: active-package tests, race checks, vet, lint, builds and all three README composition examples pass. The reused catalog module passes its tests, race checks, vet and build. Running lint directly inside that reference module also reports four **pre-existing unused private helpers** (`mappingBaseline`, `intentDefaultProfile`, `optionMaps`, `validDesignStrategy`); they are unchanged. Go 1.26.5 `go mod verify` reports a missing zip hash for the local module replacement, which has no downloaded ZIP; downloaded dependencies can be verified separately, while the local catalog is validated by its tests and fingerprint. These local checks do not verify live regional profile availability or capacity.
