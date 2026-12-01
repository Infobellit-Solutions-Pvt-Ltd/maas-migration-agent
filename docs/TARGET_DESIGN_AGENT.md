# Target Design agent

The offline fourth stage generates architecture drafts only. Go 1.26.5 and Eino
v0.9.22 remain pinned. No LLM, Terraform, provisioning, landing-zone creation, API,
database, checkpoint runner, or migration operation is added.

## Execution and inputs

`NewAgent` loads bounded local references and compiles a fixed Compose graph:
LoadSelection → ValidateRequirements → BuildBothOptions → ValidateOptions →
Recommend → RenderDiagrams → Report. BLOCK/NEEDS_INPUT branches directly to Report.
`Generate` owns the timeout, validates snapshots and recomputes profile proposals.
Hashes detect inconsistency; they are not authentication or approval.

Select known compute workloads and supply the expected account, VPC name, target
region/zone mapping, address prefix, subnet and reviewed Classic/on-prem ranges.
Use `public_workloads` to identify the nonempty subset shown with public IPs in the
second option. Do not infer target placement or exposure from names, source public
IPs or private address ranges. Physical target profiles remain unsupported; mapped
VMs and hardware may be represented as target virtual servers.

Option 1 uses a public gateway and no workload floating IPs. Option 2 uses floating
IPs on the explicitly public NICs, with a gateway for remaining private workloads.
The access preference determines the recommendation. Neither option allocates an IP.

## Architecture and security boundaries

D1: common observed Classic datacenter. D2: target CIDR containment and no overlap
with reviewed source ranges. D3: capacity after five IBM-reserved addresses.
D4: workload/profile coverage, gateway/FIP associations and SG/ACL control locations.
D5/D6: detailed ACL/SG policies are DEFERRED. D7: explicit public-workload subset.
D8: account, selection, names, access preference and placement are required.

Each option exposes `security_policy_status: deferred` and a planned Network ACL
identity; workload SG identities remain visible. No firewall allow rules or
configured default actions are emitted. Legacy result fields/types remain for Go
compatibility, with empty policy/default-action fields omitted from JSON.

Legacy transport inputs remain readable but are not applied; the report warns
about them. Only absent/null public_workloads is filled from deduplicated legacy
ingress workload IDs. Explicit empty lists require input; explicit lists take
precedence. No ports, protocols or internal application dependencies are invented.

## Artifacts and limits

Version `target-design-v3` records architecture-only generation. Both SVGs retain
IBM icons, placement containers, dashed SG overlays, boundary ACLs and plain access
labels. Only one draft note remains on the diagram; the report explains floating
IPs, gateways, deferred security policy and future validation needs.

Default positive bounds are 30 seconds, 5,000 resources, 64 MiB combined input and
10 MiB combined output. The former max-rules flag remains a deprecated positive
compatibility argument without an effect. Source/target snapshots and outputs are
sensitive: directories are 0700, files 0600, destinations cannot be overwritten,
and newly created files are cleaned on failure. Files are not a multi-file atomic
transaction. Every result requires review and grants no deployment permission.

The default executable bundles unchanged IBM SVGs under assets/svg, with 12 roles
mapped to 11 original files at commit 32d9c311b0dadb95f0fe4fa88b27f3af41c1dbc5.
The reviewed manifest verifies SHA256; provenance is recorded in assets/NOTICE.md.
Region and zone share the IBM location glyph with distinct labels. IBM_ICON_DIR
can override the bundle; bounded, contained reads and SVG safety checks remain.
Missing/unsafe overrides use labeled fallback shapes and warnings. No runtime
asset downloads occur. IBM notes that its SVG catalog is being updated; these
assets do not claim to be the latest Draw.io stencils.

## Sources and verification

- [IBM architecture conventions](https://github.com/IBM-Cloud/architecture-icons#tools--conventions)
- [VPC networking and reserved addresses](https://cloud.ibm.com/docs/vpc?topic=vpc-about-networking-for-vpc)
- [Floating IPs](https://cloud.ibm.com/docs/vpc?topic=vpc-fip-about)
- [Public gateways](https://cloud.ibm.com/docs/vpc?topic=vpc-about-public-gateways)

Offline fixtures cover graph branches, profile/scope tampering, CIDRs, public
selection and legacy precedence, deferred policies, escaping, cancellation, budgets,
private outputs, hashes, concurrency and icon safety. Live availability, account
zone mapping, image/storage compatibility, quotas, routing and effective firewall
policy still require verification before a future provisioning stage.
