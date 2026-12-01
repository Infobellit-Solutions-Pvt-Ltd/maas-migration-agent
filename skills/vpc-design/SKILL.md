---
name: vpc-design
description: Local reviewed reference for deterministic target VPC architecture drafts.
---
# VPC design reference v3

## Selection
Use explicitly selected compute resources and recomputed profile recommendations.
Keep account and source-artifact bindings. Never infer account-relative zone mapping.

## Addressing
Require reviewed source/on-prem ranges, explicit target prefix and subnet, no overlap,
and capacity after five IBM-reserved addresses. Do not infer CIDRs from observed IPs.

## Connectivity
Compare outbound-only public gateway and explicit public-workload floating-IP designs.
Only public_workloads receive floating IPs in the second option. A legacy ingress
workload list supplies this selection only when public_workloads is absent.
No invented allocated IPs, cloud IDs, routes, tiers or dependencies.

## Security
Show security-group membership and a subnet ACL as proposed architecture controls.
Detailed firewall policies are deferred: do not emit protocol/port rules, invent
application flows or claim default actions are configured. Legacy transport inputs
are not applied. These drafts describe potential connectivity, not permitted traffic.

## Review
Every artifact needs operator review. A design is not deployment authorization.
References: https://cloud.ibm.com/docs/vpc?topic=vpc-about-networking-for-vpc
https://github.com/IBM-Cloud/architecture-icons#tools--conventions
