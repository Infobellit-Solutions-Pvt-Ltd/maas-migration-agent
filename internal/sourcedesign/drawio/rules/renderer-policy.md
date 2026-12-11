Collection scope: Classic VMs, hardware, VLANs, storage, routers, gateways, firewalls, ADCs, load balancers, and IBM Cloud service-instance metadata. Subnets and their references are excluded, including from older snapshots.

# Classic source-design rules — version 11

This document records the Go renderer policy. It is embedded for provenance,
not interpreted as executable Markdown or loaded through environment variables.
The source design/ reference module supplied the grouping and network semantics;
this renderer is a new implementation for the current normalized discovery data.

1. Render datacenters, VLAN membership layout groups and observed resources.
   Layout containers are not discovered infrastructure. Show unknown datacenter
   and unknown VLAN placement explicitly. Repeat compute views under their observed VLANs and mark repeated views as
   the same canonical resource. Draw each observed relationship exactly once.
2. Public VLANs require observed FCR relationships, private VLANs require BCR
   relationships, or an explicit missing-evidence finding. Use explicit primary-router and attached-gateway references only; never infer
   FCR/BCR roles from names or draw verified traffic.
3. A missing workload VLAN produces an unknown-placement group and finding,
   never a fabricated VLAN. VLAN IDs are identifiers, not VLAN numbers.
4. Do not draw gateway-to-workload routes or gateway-to-VLAN association without
   evidence. Never infer transit roles, GRE/VPN links or cross-site gateways.
5. Do not replace Classic resources with VPC/subnet/security-group constructs.
   Classic subnets are outside the current stage scope.
6. Draw only observed VLAN membership edges. Do not derive connectivity
   from matching IP ranges, resource names or resource-ID coincidences.
7. Network storage remains unassociated unless attachment evidence is collected.
   Disks already present on a compute record are labeled as observed disks;
   do not identify them as shared storage or infer network-storage attachments.
8. Preserve identifiers, unknown versus zero, fractional capacities, GB capacity
   and MiB memory units. Do not infer missing OS, network space or access.
9. Sort layout inputs, findings and edges; use content-derived IDs. No clock,
   random IDs, model output or runtime file lookup may affect the artifact.
10. Use escaped plain-text XML labels with embedded/local shapes only. Every
    canonical resource is preserved; compute resources may have validated VLAN views; diagrams show assisted pending, autonomous blocked or test-accepted status.
    Automatic acceptance is a local test policy, never migration authorization.

11. Embed the supplied architecture SVGs in resource cards: server for VMs,
    baremetal for hardware, network for Classic VLANs, storage for network
    storage. These are category symbols, not evidence of a router/gateway role.
    Use only reviewed embedded assets; never fetch images from external URLs.
    Keep unknown placement groups as plain layout containers without icons.

12. Billing placement requires a verified datacenter ID; preserve both placement
    observations and show conflicts without choosing a location.

13. Container-to-LUN links are explicit storage-volume memberships, not VM
    attachments. Derive container placement only from all collected referenced
    concrete LUNs. Preserve per-LUN provenance; do not choose between conflicting
    datacenters, recurse through containers, or trust saved derived observations.

Change the fixed renderer version when changing Go policy/layout behavior.

14. Keep provider-managed routers distinct from customer workloads. Render only
    explicit service attachments. Backend addresses do not identify workloads.
    Gateway/firewall placement derives only from consistent explicit references;
    saved derived placement is recomputed. Never infer location from an address.
15. Managed services retain their own cloud account IDs and regions. Regions are
    not Classic datacenters. Deployment CRNs are not network links. Show service
    attachment gaps rather than manufacturing application dependencies.
16. Embed supplied router, gateway and load-balancer category icons locally.
    Credentials, service parameters and raw provider errors never become labels.

17. Keep findings and evidence diagnostics in result JSON only. Do not render a
    findings panel or diagnostic codes/messages in the architecture diagram.

18. Produce exactly two pages: Classic Architecture and Managed Services. Classic
    datacenters contain network devices above VLAN workloads and separate storage.
    Managed services group by cloud account and region, never Classic datacenter.
19. Public/private network bands are visual context without route edges. VLAN
    colors reflect the reported network space only. Use local icons, plain labels,
    stable page/resource/VLAN view IDs and orthogonal observed-relationship links.
20. Every expected compute VLAN view must appear once. Other resources appear
    once. Membership links use the matching VLAN view; other links use the first
    canonical view. Never draw cross-page references or invent resource instances.


21. Classic Architecture page uses the clean IBM Classic layout: public rail above datacenter pods, private rail below, FCR/BCR lanes, VLAN containers with workloads inside, Block Storage beside VMs from local disks, and VRA Associated VLAN edges only from explicit gateway associations. Do not invent routers or associations.

