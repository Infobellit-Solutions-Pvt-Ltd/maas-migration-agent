# Target Design agent

Offline fourth stage: architecture drafts only (policy `target-design-v4`). No LLM,
Terraform, or provisioning. Rules and skill are embedded under
`internal/targetdesign/rules/` (Profile Mapping pattern).

## Graph

LoadSelection → ValidateRequirements → AuthorSecurity → BuildBothOptions →
ValidateOptions → Recommend → RenderDiagrams → Report.

AuthorSecurity runs map_ips → convert_firewall_rules → author_sg_policy.
`SG_AND_ACL` options also get ACL rules from the shared SG policy.

## Topology (Tasks 18–22)

One VPC, one zone, one subnet, VSIs for selected workloads. VLAN private IPs map
to unique subnet IPs (sequential or override). Options are the access × controls
matrix (`outbound_only` / `inbound_outbound` × `SG_ONLY` / `SG_AND_ACL`).

## Security

Shared `security-group-policy.v1` is default-deny, authored from Classic firewall
allows and Discovery communication requirements. Untranslated denies are listed.
Broad `0.0.0.0/0` only for `public_workloads`.

## Artifacts

Per option: SVG + Draw.io companions, IBM stencil icons (Tasks roles + agentic
parity pack for TGW/LB/storage/BM). Output always `requires_review`.

## Diagram conventions (Tasks topology)

Both SVG and Draw.io render the **same** single-VPC story (not multi-region / TGW):

- **Public network** rail (Client → Internet) plus nested **IBM Cloud → Region → VPC → Zone → Subnet**.
- Each VSI sits in a **dashed Security Group** with profile, vCPU/RAM, and **Private IP**.
- **Controls:** `SG_ONLY` labels “SG-only · default ACL”; `SG_AND_ACL` shows Network ACL icon + ACL id/rule count.
- **Access:** `outbound_only_*` shows Public gateway + outbound edge; `inbound_outbound_*` shows Floating IP on public workloads + ingress note.
- Draw.io uses IBM swimlanes / `mxgraph.ibm.box` styles and path-escaped SVG data URIs for icons.
- Diagram title / page name includes `option.ID` so selected and approved designs stay identifiable.

Multi-region and Transit Gateway layouts remain out of Tasks scope (follow-on).

## Orchestration

Stage APIs under `/v1/projects/{id}/stages/target_design/...` include run, approve
(`selected_option`), input edit, view, and companions. Decisions resume via
`POST /v1/projects/{id}/decisions/{id}/answer`. Project resume includes
`TARGET_DESIGN`.
