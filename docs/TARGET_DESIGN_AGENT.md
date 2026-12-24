# Target Design agent

Offline fourth stage: architecture drafts only. Classic path uses policy
`target-design-v4`. Hyper-V Failover Cluster path uses policy
`hyperv-target-design-v1`. No LLM, Terraform, or provisioning. Capacity
decisions are deterministic. Rules and skill are embedded under
`internal/targetdesign/rules/` (Profile Mapping pattern). Hyper-V sizing
policy is embedded under `internal/targetdesign/hyperv/policy/`.

## Graph

Classic: LoadSelection → ValidateRequirements → AuthorSecurity → BuildBothOptions →
ValidateOptions → Recommend → RenderDiagrams → Report.

AuthorSecurity runs map_ips → convert_firewall_rules → author_sg_policy.
`SG_AND_ACL` options also get ACL rules from the shared SG policy.

Hyper-V: cluster topology → versioned size → failover simulate → generate
alternatives. Missing node capacity, storage architecture, or network roles
pause for operator input. The agent does not invent a cluster or assume S2D.

## Topology (Tasks 18–22)

Classic: One VPC, one zone, one subnet by default, VSIs for selected workloads.
VLAN private IPs map to unique subnet IPs (sequential or override). Options are
the access × controls matrix (`outbound_only` / `inbound_outbound` × `SG_ONLY` /
`SG_AND_ACL`). Multi-subnet requirements place workloads by explicit assignment
or source VLAN and author per-subnet NACLs plus security groups. One-subnet
projects remain valid.

Hyper-V: Failover Cluster with operator-supplied nodes, storage architecture
(`CSV` | `S2D` | `OTHER`), explicit network roles, and virtual switches.
Alternatives compare balanced and extra headroom. Selected path is approved
with `selected_option` and pinned on the Target Design handoff.

## Security

Shared `security-group-policy.v1` is default-deny, authored from Classic firewall
allows and Discovery communication requirements. Untranslated denies are listed.
Broad `0.0.0.0/0` only for `public_workloads`.

## Artifacts

Per option: SVG + Draw.io companions. Classic diagrams use IBM stencil icons.
Hyper-V diagrams show cluster nodes, switches, storage, and VM placement. Output always
`requires_review`.

## Diagram conventions (Tasks topology)

Classic one-subnet SVG and Draw.io render the **same** single-VPC story (not
multi-region / TGW):

- **Public network** rail (Client → Internet) plus nested **IBM Cloud → Region → VPC → Zone → Subnet**.
- Each VSI sits in a **dashed Security Group** with profile, vCPU/RAM, and **Private IP**.
- **Controls:** `SG_ONLY` labels “SG-only · default ACL”; `SG_AND_ACL` shows Network ACL icon + ACL id/rule count.
- **Access:** `outbound_only_*` shows Public gateway + outbound edge; `inbound_outbound_*` shows Floating IP on public workloads + ingress note.
- Draw.io uses IBM swimlanes / `mxgraph.ibm.box` styles and path-escaped SVG data URIs for icons.
- Diagram title / page name includes `option.ID` so selected and approved designs stay identifiable.

When requirements include multiple subnets, each subnet is a nested container
with its workloads, security groups, and NACL.

Multi-region and Transit Gateway layouts remain out of Tasks scope (follow-on).

## Orchestration

Stage APIs under `/v1/projects/{id}/stages/target_design/...` include run, approve
(`selected_option`), input edit, view, and companions. Decisions resume via
`POST /v1/projects/{id}/decisions/{id}/answer`. Project resume includes
`TARGET_DESIGN`. Requirements edits, alternative selection, Profile Mapping fact
edits, and routed failed checks record plan revisions. A failed revision write
fails the operator action.
