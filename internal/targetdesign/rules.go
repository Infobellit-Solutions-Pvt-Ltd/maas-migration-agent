package targetdesign

import (
	"context"
	"slices"
	"strconv"
)

func validateOptions(ctx context.Context, work *designWork) (*designWork, error) {
	req := work.result.Requirements
	if len(work.result.Options) != 2 {
		return nil, ErrGeneration
	}
	for index := range work.result.Options {
		option := &work.result.Options[index]
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if option.ID != "option"+strconv.Itoa(index+1) || option.Name != req.Name || len(option.Workloads) != len(work.selected) || option.SubnetCIDR != req.SubnetCIDR || option.Placement != req.Placement || option.AddressPrefix != req.AddressPrefix || option.NetworkACL != subnetACLID(req) {
			return nil, ErrGeneration
		}
		// Architecture controls do not imply configured or reviewed firewall policy.
		if option.SecurityPolicyStatus != "deferred" || len(option.ACL) > 0 || len(option.SecurityGroups) > 0 || option.DefaultACLAction != "" || option.DefaultSGAction != "" {
			return nil, ErrGeneration
		}
		needsGateway := index == 0
		seen := map[string]bool{}
		for _, vm := range option.Workloads {
			expectedFIP := index == 1 && slices.Contains(req.PublicWorkloads, vm.SourceKey)
			if seen[vm.SourceKey] || !slices.Contains(req.Selected, vm.SourceKey) || vm.FloatingIP != expectedFIP || vm.ID != plannedID(vm.SourceKey) || vm.NIC != vm.ID+"-nic" || vm.SecurityGroup != vm.ID+"-sg" {
				return nil, ErrGeneration
			}
			mapped := work.mappings[vm.SourceKey].Recommendation
			if mapped == nil || vm.Profile != mapped.Profile || vm.VCPUs != mapped.VCPUs || vm.RAMGB != mapped.RAMGB {
				return nil, ErrGeneration
			}
			seen[vm.SourceKey] = true
			needsGateway = needsGateway || !vm.FloatingIP
		}
		if option.PublicGateway != needsGateway {
			return nil, ErrGeneration
		}
		option.Rules = slices.Clone(work.result.Rules)
	}
	return work, nil
}

func recommend(ctx context.Context, work *designWork) (*designWork, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	work.result.RecommendedOption = "option1"
	if work.result.Requirements.Access == "inbound_outbound" {
		work.result.RecommendedOption = "option2"
	}
	return work, nil
}
