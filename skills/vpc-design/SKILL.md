---
name: vpc-design
description: Local reviewed reference for deterministic target VPC architecture drafts.
---
# VPC design reference v4

## Selection
Use explicitly selected compute resources and recomputed profile recommendations.
Keep account and source-artifact bindings. Never infer account-relative zone mapping.
Size each VSI from the Profile Mapping selected intent (balanced or compute).

## Addressing
Require reviewed source/on-prem ranges, explicit target prefix and subnet, no overlap,
and capacity after five IBM-reserved addresses. Do not infer CIDRs from observed IPs.
Map each selected VM VLAN private IP to a unique subnet IP (sequential or override).

## Connectivity
Compare outbound-only public gateway and explicit public-workload floating-IP designs
across SG_ONLY and SG_AND_ACL controls. Only public_workloads receive floating IPs in
inbound_outbound options. inbound_outbound options exist only when public_workloads is
non-empty. No invented allocated cloud IDs, routes, tiers or dependencies.

## Security
Author a shared security-group policy with default_action deny. Convert observed VLAN
firewall allow rules and cover every Discovery communication_requirement. List
untranslated deny/unknown rules; never invent a permissive policy when evidence is
missing. Broad 0.0.0.0/0 rules are allowed only for public_workloads. For SG_AND_ACL
options, emit stateless ACL allow rules plus return traffic and a default deny.

## Review
Every artifact needs operator review. A design is not deployment authorization.
References: https://cloud.ibm.com/docs/vpc?topic=vpc-about-networking-for-vpc
https://github.com/IBM-Cloud/architecture-icons#tools--conventions
