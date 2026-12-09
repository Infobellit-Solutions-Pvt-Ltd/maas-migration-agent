# IBM Cloud Classic Source Architecture – Draw.io Generation Rules

## 1. Purpose

Use these rules when generating an **IBM Cloud Classic source-network architecture** from discovery/API data.

The generated diagram must make the IBM Classic network path visually correct and must not imply direct connectivity that does not exist.

Primary source-side flow:

```text
Internet / IBM Public Network
            |
           FCR
            |
   Public Transit VLAN
            |
      Vyatta / VRA
            |
   Private Transit VLAN
            |
           BCR
            |
   Associated Private VLAN
            |
        Workloads
```

> Important: A VRA/gateway appliance controls only VLANs that are associated with that gateway appliance. Associated VLAN subnets are routed toward the VRA by the corresponding Classic router.

---

# 2. IBM Classic Network Concepts

## 2.1 FCR – Front-end Customer Router

Use an **FCR** for the public side.

Naming commonly starts with:

```text
fcr
```

Example:

```text
fcr01a.che01
```

Responsibilities in the diagram:

- Represents the IBM Classic public-side router.
- Sits between the IBM public network and public VLAN/gateway paths.
- Public subnet traffic associated with a VRA is statically routed toward the VRA public VRRP IP.
- Do not label an FCR as the customer's firewall.

Recommended label:

```text
fcr01a.che01
Public Router (FCR)
```

---

## 2.2 BCR – Back-end Customer Router

Use a **BCR** for the private side.

Naming commonly starts with:

```text
bcr
```

Example:

```text
bcr01a.che01
```

Responsibilities in the diagram:

- Represents the IBM Classic private-side router.
- Handles routing for private VLANs.
- Private subnet traffic associated with a VRA is statically routed toward the VRA private VRRP IP.
- Do not represent the BCR itself as the workload VLAN.

Recommended label:

```text
bcr01a.che01
Private Router (BCR)
```

---

# 3. Vyatta / VRA Rules

## 3.1 Correct role

Represent Vyatta as:

```text
Vyatta / Virtual Router Appliance (VRA)
```

Typical functions:

- Routing
- NAT
- Stateful/basic firewalling
- Inter-VLAN connectivity
- VPN/GRE where discovered
- Traffic inspection/filtering

Do not reduce the VRA to only:

```text
Vyatta firewall
```

Preferred label:

```text
Vyatta / VRA
Gateway Appliance
```

Optionally show discovered management/public/private IP information below the name.

---

## 3.2 Gateway appliance fixture

Conceptually, IBM Classic VRA consists of:

1. VRA server/device
2. Gateway appliance fixture

For a high-level source architecture, these may be represented as one logical component:

```text
Vyatta / VRA
Gateway Appliance
```

Do not create a separate fixture box unless the diagram is intended to show IBM control-plane implementation details.

---

## 3.3 VLAN association rule

Only draw:

```text
Vyatta → VLAN
```

when discovery confirms that the VLAN is associated with that gateway appliance.

Never infer VRA association only because:

- the VLAN is in the same data center;
- a server has an IP reachable from Vyatta;
- the BCR/FCR name belongs to the same pod;
- a GRE tunnel exists to a workload.

If association data is unavailable, use:

```text
Association: Unknown
```

or omit the VRA-to-VLAN relationship.

---

# 4. Transit VLAN Rules

A new IBM Classic gateway appliance normally has two non-removable transit VLANs:

```text
Public Transit VLAN
Private Transit VLAN
```

These are distinct from workload VLANs.

## Public side

Represent conceptually as:

```text
IBM Public Network
      |
     FCR
      |
Public Transit VLAN
      |
     VRA
```

## Private side

Represent conceptually as:

```text
     VRA
      |
Private Transit VLAN
      |
     BCR
```

Depending on the level of abstraction, the BCR may visually appear before the private VLAN association relationship. The important semantic rule is:

> private subnet routes for associated VLANs are directed by the BCR toward the VRA private VRRP IP.

Do not label a workload VLAN as a transit VLAN unless the discovery data explicitly identifies it as such.

---

# 5. Public VLAN Rules

A public VLAN is a Classic Layer-2 VLAN containing public-network resources/subnets.

Recommended representation:

```text
Public VLAN <VLAN_ID>
<optional VLAN name>
<optional public subnet>
```

Example:

```text
Public VLAN 700
public-vlan-700
169.x.x.x/28
```

Rules:

- Put public VLANs in the **public network zone/lane**.
- Connect a public VLAN to its FCR.
- If it is associated with the VRA, show the routed/associated relationship through the gateway architecture.
- Do not connect a public workload VLAN directly to a private VLAN.
- Do not use a VPC-style "Public Gateway" icon in the Classic source diagram.

---

# 6. Private VLAN Rules

A private VLAN contains private-addressed Classic workloads.

Example:

```text
Classic VLAN 751
private-vlan-751
10.162.64.0/xx
```

Rules:

- Put servers belonging to that VLAN inside its VLAN container.
- Connect the VLAN to the corresponding BCR.
- If the VLAN is associated with a VRA, visually indicate that the subnet is routed through the VRA.
- If the VLAN is not VRA-associated, leave its normal BCR relationship intact.
- Never show the VLAN itself as a router.

---

# 7. Server / VSI Placement Rules

For every discovered Classic virtual server:

Place it inside:

```text
IBM Cloud Classic
  → Data Center / Zone
    → VLAN
      → VSI
```

Example hierarchy:

```text
IBM Cloud – Classic Infrastructure
└── che01
    └── Private VLAN 751
        ├── che-rocky-db
        └── ubuntu-test-che
```

Recommended server label:

```text
<hostname>
<vCPU> vCPU | <memory> GB
<primary private IP>
```

Example:

```text
che-rocky-db
2 vCPU | 4 GB
10.162.64.51
```

If public IP exists, show separately:

```text
Private: 10.162.64.51
Public: 169.x.x.x
```

Do not imply that a server is directly connected to the Vyatta merely because it is protected/routed by the gateway.

---

# 8. Storage Rules

Storage is not part of the forwarding network path.

For block storage:

```text
VSI ─── Block Storage
```

Use a neutral/different connector from network-routing edges.

Recommended label:

```text
Block Storage
1 volume | 50 GB
```

Rules:

- Keep storage within the same workload/data-center context.
- Do not connect storage to FCR, BCR, transit VLAN, or VRA unless the source data explicitly models a network storage endpoint and the diagram intentionally shows that dependency.

---

# 9. GRE / VPN Rules

GRE is a tunnel/overlay relationship, not the normal VLAN forwarding path.

Draw GRE as:

```text
Vyatta - - - GRE - - - Remote Endpoint
```

Recommended styling:

```text
dashed = 1
strokeWidth = 2
```

Rules:

- Never use a GRE edge as a substitute for a VRA-to-VLAN association.
- Do not draw a solid normal-routing edge from Vyatta directly to a VSI merely because GRE terminates there.
- Label discovered tunnel edges explicitly as `GRE`.
- If the remote endpoint is on-premises, put it outside the IBM Classic boundary.
- If BGP is discovered over GRE, optionally label:

  `GRE + BGP`

---

# 10. Data Center / PoP Grouping Rules

Group Classic resources by their discovered location.

Example:

```text
IBM Cloud – Classic Infrastructure

├── che01
│   ├── fcr01a.che01
│   ├── bcr01a.che01
│   ├── VLAN 751
│   └── workloads
│
└── tor01
    ├── fcr01a.tor01
    ├── bcr01a.tor01
    ├── VLAN 779
    └── workloads
```

Do not draw one VRA across multiple data centers unless discovery explicitly proves that relationship.

---

# 11. Recommended Diagram Layers

Use the following visual order.

## Layer 1 – External network

```text
Internet
IBM Public Network
```

## Layer 2 – Classic public routing

```text
FCR
Public VLAN / Public Transit VLAN
```

## Layer 3 – Security / gateway

```text
Vyatta / VRA
```

## Layer 4 – Classic private routing

```text
Private Transit VLAN
BCR
Private VLANs
```

## Layer 5 – Workloads

```text
VSI
Bare Metal
Load Balancer
Storage
Database
```

This should visually read top-to-bottom or left-to-right.

---

# 12. Recommended High-Level Topology

```text
                         INTERNET
                            |
                   IBM PUBLIC NETWORK
                            |
                           FCR
                            |
                  PUBLIC TRANSIT VLAN
                            |
                    +----------------+
                    |  VYATTA / VRA  |
                    |----------------|
                    | Routing        |
                    | NAT            |
                    | Firewall       |
                    | VPN / GRE      |
                    +--------+-------+
                             |
                  PRIVATE TRANSIT VLAN
                             |
                            BCR
                             |
               +-------------+-------------+
               |                           |
        PRIVATE VLAN 751             PRIVATE VLAN 752
               |                           |
          +----+----+                 +----+----+
          |         |                 |         |
         VSI       VSI               VSI       VSI
```

---

# 13. Edge Semantics

Use different edge types for different meanings.

## Normal network attachment

```text
solid gray
no arrow or subtle arrow
```

Examples:

- VSI → VLAN
- FCR → public network
- BCR → private network

## Routed path

```text
solid
arrow
```

Examples:

- FCR → VRA public side
- BCR → VRA private side
- associated VLAN route → VRA

## Gateway/VLAN association

Preferred:

```text
solid or emphasized
label = "Associated"
```

Example:

```text
VRA ── Associated ── Private VLAN 751
```

## GRE/VPN overlay

```text
dashed
label = GRE / IPsec VPN
```

## Storage dependency

```text
thin neutral line
no routing arrow
```

---

# 14. Draw.io Container Rules

Recommended hierarchy:

```text
root
├── external-public-network
└── classic-infrastructure
    ├── datacenter-che01
    │   ├── routers
    │   ├── gateway
    │   └── vlans
    └── datacenter-tor01
        ├── routers
        ├── gateway
        └── vlans
```

Prefer container IDs that are deterministic.

Examples:

```text
classic-root
dc-che01
fcr-che01
bcr-che01
vra-che01
vlan-private-751
vsi-48480615
```

Avoid position-dependent IDs such as:

```text
c-11
n-17
e-30
```

when generating new diagrams programmatically.

---

# 15. Source-Code Object Model

A recommended internal model is:

```json
{
  "datacenters": [
    {
      "name": "che01",
      "routers": {
        "fcr": [],
        "bcr": []
      },
      "gateway_appliances": [],
      "vlans": [],
      "servers": [],
      "storage": []
    }
  ],
  "connections": []
}
```

For a VLAN:

```json
{
  "id": 751,
  "name": "private-vlan-751",
  "type": "private",
  "router": "bcr01a.che01",
  "gateway_appliance_id": "optional",
  "subnets": []
}
```

For a VRA:

```json
{
  "id": "gateway-id",
  "name": "Vyatta",
  "type": "VRA",
  "location": "che01",
  "public_transit_vlan": "...",
  "private_transit_vlan": "...",
  "associated_vlan_ids": [751],
  "public_vrrp_ip": "...",
  "private_vrrp_ip": "..."
}
```

---

# 16. Rendering Algorithm

Use this order when generating the Draw.io XML.

```text
1. Create IBM Classic root container.

2. Group discovered resources by data center / pod.

3. For each data center:
   a. Create data-center container.
   b. Create discovered FCR.
   c. Create discovered BCR.
   d. Create VRA only if discovered.
   e. Create public/private VLAN containers.
   f. Put servers inside their actual VLAN.
   g. Put attached storage beside the owning server.

4. Add default router relationships:
   Public VLAN  → FCR
   Private VLAN → BCR

5. If a gateway appliance is discovered:
   a. Add public transit VLAN.
   b. Add private transit VLAN.
   c. Place VRA between public and private network domains.

6. For every gateway-associated VLAN:
   a. Determine public/private type.
   b. Connect through the corresponding FCR/BCR route semantics.
   c. Mark the VLAN as gateway-associated.

7. Add GRE/VPN overlays only from explicit discovery data.

8. Add storage dependency edges.

9. Run topology validation.

10. Render labels last to avoid overlaps.
```

---

# 17. Mandatory Topology Validation

Before exporting Draw.io XML, validate these rules.

## Rule CLASSIC-001

Every public VLAN must have an FCR or an explicit reason why no FCR was discovered.

```text
public VLAN -> FCR
```

---

## Rule CLASSIC-002

Every private VLAN must have a BCR or an explicit reason why no BCR was discovered.

```text
private VLAN -> BCR
```

---

## Rule CLASSIC-003

A server must belong to a discovered VLAN.

Invalid:

```text
VSI floating directly inside data center
```

Preferred:

```text
Data Center
└── VLAN
    └── VSI
```

---

## Rule CLASSIC-004

Never infer:

```text
Vyatta -> VSI
```

as the normal routing topology.

Use:

```text
Vyatta -> associated VLAN -> VSI
```

---

## Rule CLASSIC-005

Do not create:

```text
Vyatta -> VLAN
```

unless gateway association is confirmed.

---

## Rule CLASSIC-006

Transit VLANs and workload VLANs must be treated as different concepts.

---

## Rule CLASSIC-007

GRE/VPN edges must not be rendered as normal network attachment edges.

---

## Rule CLASSIC-008

A VRA must not be drawn in a data center where no gateway appliance was discovered.

---

## Rule CLASSIC-009

Do not reuse a VRA from one data center for another data center unless source data explicitly describes that topology.

---

## Rule CLASSIC-010

Do not replace Classic constructs with VPC constructs.

Incorrect source-side objects:

```text
VPC
VPC Subnet
Security Group
Network ACL
Public Gateway
Floating IP service
VPC Routing Table
```

unless the diagram intentionally contains both source and target architectures.

---

# 18. Visual Validation Rules

The resulting diagram should answer these questions without reading source JSON:

1. Which data center is this?
2. Which router is FCR?
3. Which router is BCR?
4. Which VLANs are public?
5. Which VLANs are private?
6. Which VLANs are protected/routed through the VRA?
7. Which workloads belong to each VLAN?
8. Does a server have public and/or private addressing?
9. Which relationships are normal routing?
10. Which relationships are GRE/VPN overlays?

If any answer is visually ambiguous, the diagram should be considered invalid.

---

# 19. Recommended IBM Terminology

Prefer:

```text
IBM Cloud – Classic Infrastructure
Front-end Customer Router (FCR)
Back-end Customer Router (BCR)
Virtual Router Appliance (VRA)
Gateway Appliance
Public Transit VLAN
Private Transit VLAN
Public VLAN
Private VLAN
Classic Virtual Server
Block Storage
```

Avoid ambiguous labels such as:

```text
Public Router
Private Router
Firewall
Network
Subnet box
```

when the actual IBM object type is known.

Short labels can still include the IBM term:

```text
fcr01a.che01
Front-end Router (FCR)
```

---

# 20. Generator Decision Table

| Discovered object | Render as | Parent/container | Required relationship |
|---|---|---|---|
| FCR | Front-end Customer Router | Data center | Public network/public VLAN |
| BCR | Back-end Customer Router | Data center | Private VLAN |
| VRA/Vyatta | Gateway appliance | Data center | Transit VLANs + associated VLANs |
| Public VLAN | Public VLAN container | Data center | FCR |
| Private VLAN | Private VLAN container | Data center | BCR |
| VSI | Classic VSI | VLAN | Member of VLAN |
| Block storage | Storage node | VLAN/data center | Owning VSI |
| GRE | Dashed overlay | Root/network overlay | Explicit endpoints |
| VPN | Dashed overlay | Root/network overlay | Explicit endpoints |

---

# 21. Never-Do Rules

Never generate any of these automatically:

```text
Vyatta directly connected to every VSI
Vyatta connected to every VLAN in the data center
GRE represented as normal VLAN routing
Public and private VLANs merged into one container
FCR connected to a private workload VLAN
BCR presented as an Internet gateway
Transit VLAN represented as a workload subnet
One data-center Vyatta reused in another data center
Invented public subnet/IP/CIDR
Invented VRA association
Invented HA peer
Invented VRRP IP
```

If data is missing, show **Unknown** or omit the element instead of inventing it.

---

# 22. Example Validation Pseudocode

```go
func ValidateClassicTopology(t Topology) []error {
    var errs []error

    for _, vlan := range t.VLANs {
        switch vlan.Type {
        case "public":
            if vlan.FCRID == "" {
                errs = append(errs,
                    fmt.Errorf("public VLAN %d has no FCR", vlan.ID))
            }

        case "private":
            if vlan.BCRID == "" {
                errs = append(errs,
                    fmt.Errorf("private VLAN %d has no BCR", vlan.ID))
            }
        }

        if vlan.GatewayAssociated && vlan.GatewayID == "" {
            errs = append(errs,
                fmt.Errorf(
                    "VLAN %d marked gateway-associated without gateway",
                    vlan.ID,
                ))
        }
    }

    for _, edge := range t.Edges {
        if edge.SourceType == "VRA" &&
            edge.TargetType == "VSI" &&
            edge.Type == "normal-routing" {

            errs = append(errs,
                fmt.Errorf(
                    "invalid direct VRA-to-VSI routing edge: %s",
                    edge.ID,
                ))
        }
    }

    return errs
}
```

---

# 23. Minimal Correct Source Architecture

When discovery data is incomplete, prefer a smaller correct diagram over a detailed guessed diagram.

```text
IBM Cloud Classic
|
+-- Data Center: che01
    |
    +-- IBM Public Network
    |      |
    |     FCR
    |
    +-- Vyatta / VRA
    |
    +-- BCR
           |
           +-- Private VLAN 751
                  |
                  +-- VSI A
                  +-- VSI B
```

Add public/private transit VLANs and VRA association paths only when those relationships are known or when you are intentionally showing the canonical IBM gateway-appliance architecture rather than discovered-state-only topology.

---

# 24. IBM-Documented Principles Used by These Rules

The generator rules above are based on these IBM Classic principles:

- Classic infrastructure uses VLAN-based networking.
- Public routers use the `fcr` naming convention and private routers use `bcr`.
- A gateway appliance can have VLANs associated with it.
- Associating a VLAN causes that VLAN and its subnets to be routed/trunked toward the gateway appliance.
- A gateway appliance has public and private transit VLANs.
- Public associated subnet routes point toward the VRA public VRRP side through the FCR.
- Private associated subnet routes point toward the VRA private VRRP side through the BCR.
- VRA/Vyatta can provide routing, NAT, firewalling and inter-VLAN connectivity.
- GRE is a tunnel/overlay mechanism and must be modeled independently from base VLAN membership.

---

# 25. Implementation Priority

When source data conflicts with visual convenience, use this priority:

```text
1. Discovered IBM resource identity
2. Discovered VLAN membership
3. Discovered gateway/VLAN association
4. IBM Classic routing semantics
5. Discovered GRE/VPN relationships
6. Layout/aesthetics
```

Never change network semantics only to make the Draw.io diagram look cleaner.
