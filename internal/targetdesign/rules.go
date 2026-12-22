package targetdesign

import (
	"context"
	"slices"
)

func validateOptions(ctx context.Context, work *designWork) (*designWork, error) {
	req := work.result.Requirements
	wantAccess := 1
	if len(req.PublicWorkloads) > 0 {
		wantAccess = 2
	}
	want := wantAccess * 2
	if len(work.result.Options) != want {
		return nil, ErrGeneration
	}
	seen := map[string]bool{}
	for index := range work.result.Options {
		option := &work.result.Options[index]
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		expectedSubnet := req.SubnetCIDR
		expectedACL := subnetACLID(req)
		if len(req.Subnets) > 0 && len(option.Subnets) > 0 {
			expectedSubnet = option.Subnets[0].CIDR
			expectedACL = option.Subnets[0].NetworkACL
		}
		if option.Name != req.Name || len(option.Workloads) != len(work.selected) ||
			option.SubnetCIDR != expectedSubnet || option.Placement != req.Placement ||
			option.AddressPrefix != req.AddressPrefix || option.NetworkACL != expectedACL {
			return nil, ErrGeneration
		}
		if option.ID != optionID(option.Access, option.Controls) || seen[option.ID] {
			return nil, ErrGeneration
		}
		seen[option.ID] = true
		if option.SecurityPolicyStatus != "authored" || option.DefaultSGAction != "deny" {
			return nil, ErrGeneration
		}
		if option.Controls == ControlsSGAndACL {
			if option.DefaultACLAction != "deny" || len(option.ACL) == 0 {
				return nil, ErrGeneration
			}
		} else if len(option.ACL) > 0 {
			return nil, ErrGeneration
		}
		needsGateway := option.Access == AccessOutboundOnly
		wSeen := map[string]bool{}
		for _, vm := range option.Workloads {
			expectedFIP := option.Access == AccessInboundOutbound && slices.Contains(req.PublicWorkloads, vm.SourceKey)
			if wSeen[vm.SourceKey] || !slices.Contains(req.Selected, vm.SourceKey) ||
				vm.FloatingIP != expectedFIP || vm.ID != plannedID(vm.SourceKey) ||
				vm.NIC != vm.ID+"-nic" || vm.SecurityGroup != expectedSecurityGroup(req, vm) {
				return nil, ErrGeneration
			}
			profile, vcpus, ram := resolveProfile(work, vm.SourceKey)
			if vm.Profile != profile || vm.VCPUs != vcpus || vm.RAMGB != ram {
				return nil, ErrGeneration
			}
			wSeen[vm.SourceKey] = true
			needsGateway = needsGateway || !vm.FloatingIP
		}
		if option.PublicGateway != needsGateway {
			return nil, ErrGeneration
		}
		option.Rules = slices.Clone(work.result.Rules)
	}
	buildOptionComparison(work)
	return work, nil
}

func expectedSecurityGroup(req Requirements, vm Workload) string {
	if len(req.Subnets) == 0 && len(req.SecurityGroups) == 0 {
		return vm.ID + "-sg"
	}
	return securityGroupFor(req, vm.SourceKey, vm.SubnetID, len(req.Subnets) > 1)
}

func recommend(ctx context.Context, work *designWork) (*designWork, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req := work.result.Requirements
	id := optionID(req.Access, effectiveControls(req))
	found := false
	for _, o := range work.result.Options {
		if o.ID == id {
			found = true
			break
		}
	}
	if !found && len(work.result.Options) > 0 {
		id = work.result.Options[0].ID
	}
	work.result.RecommendedOption = id
	for i := range work.result.OptionComparison {
		work.result.OptionComparison[i].Recommended = work.result.OptionComparison[i].OptionID == id
	}
	return work, nil
}
