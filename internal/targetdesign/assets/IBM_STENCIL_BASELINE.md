# IBM Cloud architecture stencil baseline

- Source: `https://github.com/IBM-Cloud/architecture-icons`
- Release: `v2.0.0`
- Commit: `1c0f4d8`
- Imported paths (Tasks graph + agentic parity pack):
  - Compute: Virtual Server, bare-metal-vpc, virtual-server-classic
  - Networking: IBM Cloud, ibm-cloud--vpc, Subnet, Network Interface, Public Gateway, floating-ip, Internet
  - Security: group--security, subnet-acl-rules
  - Extra (follow-on / Draw.io): transit-gateway, transit-gateway-vpc, load-balancer, block-storage, file-storage
- Draw.io built-in IBM container shapes: `prType=region`, `prType=vpc`, and
  `prType=classic` from `jgraph/drawio` (`dev`)
- Draw.io IBM VPC node: `TransitGateway.svg` from `jgraph/drawio` (`dev`)
- Runtime policy: assets are embedded in the Go binary; no network fetch occurs

The imported SVG files retain their source markup and are used as deterministic
vector assets by the Draw.io and standalone SVG artifact generators.
