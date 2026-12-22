package targetdesign

import (
	"context"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

// IBM reserves the first four and final IPv4 addresses of a subnet.
// https://cloud.ibm.com/docs/vpc?topic=vpc-about-networking-for-vpc
const reservedSubnetAddresses = 5

var cloudName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,61}[a-z0-9]$|^[a-z]$`)

func prefix(value string) (netip.Prefix, bool) {
	p, err := netip.ParsePrefix(value)
	return p, err == nil && p.Addr().Is4() && p == p.Masked()
}
func noDuplicates(values []string) bool {
	for i := 1; i < len(values); i++ {
		if values[i] == values[i-1] {
			return false
		}
	}
	return true
}

func validateRequirements(ctx context.Context, work *designWork) (*designWork, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req := work.result.Requirements
	if req.AccountID <= 0 || len(req.Selected) == 0 || len(work.selected) == 0 {
		work.issue("D8", "NEEDS_INPUT", "Expected account and explicit workload selection are required.")
	}
	for _, r := range work.selected {
		if req.AccountID > 0 && r.AccountID != req.AccountID {
			work.issue("D8", "BLOCK", "Selected resources do not match the expected account.")
		}
	}
	if req.Name == "" || req.Placement.ClassicDatacenter == "" || req.Placement.Region == "" || req.Placement.Zone == "" || (req.Access != "outbound_only" && req.Access != "inbound_outbound") {
		work.issue("D8", "NEEDS_INPUT", "Name, access mode and explicit Classic/region/zone mapping are required.")
	} else if !cloudName.MatchString(req.Name) || !cloudName.MatchString(req.Placement.Region) || !cloudName.MatchString(req.Placement.Zone) || !strings.HasPrefix(req.Placement.Zone, req.Placement.Region+"-") {
		work.issue("D8", "BLOCK", "Target names or region/zone identifiers are invalid.")
	}
	dc := ""
	for _, r := range work.selected {
		if r.DataCenter == "" {
			work.issue("D1", "NEEDS_INPUT", "Selected workloads need known source datacenters.")
			continue
		}
		if dc != "" && dc != r.DataCenter {
			work.issue("D1", "BLOCK", "Selected workloads span different Classic datacenters.")
		}
		dc = r.DataCenter
		if req.Placement.ClassicDatacenter != "" && r.DataCenter != req.Placement.ClassicDatacenter {
			work.issue("D1", "BLOCK", "Supplied placement does not match observed Classic datacenter.")
		}
	}
	if len(req.Subnets) > 0 && req.SubnetCIDR == "" {
		req.SubnetCIDR = req.Subnets[0].CIDR
		work.result.Requirements.SubnetCIDR = req.SubnetCIDR
	}
	parent, parentOK := prefix(req.AddressPrefix)
	subnet, subnetOK := prefix(req.SubnetCIDR)
	switch {
	case req.AddressPrefix == "" || req.SubnetCIDR == "":
		work.issue("D2", "NEEDS_INPUT", "Explicit target address prefix and subnet CIDR are required.")
	case !parentOK || !subnetOK || parent.Bits() > subnet.Bits() || !parent.Contains(subnet.Addr()):
		work.issue("D2", "BLOCK", "Target IPv4 CIDRs are invalid or subnet is outside the prefix.")
	}
	if !req.RangesReviewed {
		work.issue("D2", "NEEDS_INPUT", "Classic and on-prem ranges must be explicitly reviewed.")
	}
	for _, ranges := range [][]string{req.ClassicCIDRs, req.OnPremCIDRs} {
		for _, value := range ranges {
			p, ok := prefix(value)
			if !ok {
				work.issue("D2", "BLOCK", "Reviewed ranges must contain canonical IPv4 CIDRs.")
				continue
			}
			if parentOK && parent.Overlaps(p) {
				work.issue("D2", "BLOCK", "Target prefix overlaps a reviewed source range.")
			}
		}
	}
	if subnetOK && len(req.Subnets) == 0 {
		capacity := int64(1) << (32 - subnet.Bits())
		if capacity-reservedSubnetAddresses < int64(len(work.selected)) {
			work.issue("D3", "BLOCK", "Subnet lacks usable addresses after IBM reservations.")
		}
	}
	if len(req.Subnets) > 0 {
		for _, problem := range ValidateSubnets(req, work.selected) {
			switch {
			case strings.HasPrefix(problem, "workload_unassigned"), strings.HasPrefix(problem, "assignment_unknown_workload"):
				work.issue("D3", "NEEDS_INPUT", "Every selected workload must be assigned to one subnet: "+problem)
			case strings.HasPrefix(problem, "subnet_capacity"):
				work.issue("D3", "BLOCK", "Subnet lacks usable addresses after IBM reservations: "+problem)
			default:
				work.issue("D2", "BLOCK", "Subnet design is invalid: "+problem)
			}
		}
	}
	seenSG := map[string]bool{}
	for _, g := range req.SecurityGroups {
		for _, w := range g.Workloads {
			key := normalizeWorkloadKey(w)
			if seenSG[key] {
				work.issue("D6", "BLOCK", "Workload is assigned to more than one security group: "+key)
			}
			seenSG[key] = true
		}
	}
	if req.Access == AccessInboundOutbound && len(req.PublicWorkloads) == 0 {
		work.issue("D7", "NEEDS_INPUT", "Select at least one public workload for inbound_outbound access.")
	}
	if !noDuplicates(req.PublicWorkloads) {
		work.issue("D7", "BLOCK", "Public workload selection contains duplicate resources.")
	}
	for _, key := range req.PublicWorkloads {
		if len(req.Selected) > 0 && !slices.Contains(req.Selected, key) {
			work.issue("D7", "BLOCK", "Public workloads must be explicitly selected compute resources.")
		}
	}
	if req.Controls != "" && req.Controls != ControlsSGOnly && req.Controls != ControlsSGAndACL {
		work.issue("D8", "BLOCK", "Controls must be SG_ONLY or SG_AND_ACL.")
	}
	return work, nil
}
