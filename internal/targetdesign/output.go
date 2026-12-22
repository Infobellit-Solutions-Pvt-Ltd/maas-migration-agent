package targetdesign

import (
	"encoding/json"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func subnetsFromInput(in []stageagent.TargetDesignSubnetRequirement) []SubnetRequirement {
	if len(in) == 0 {
		return nil
	}
	out := make([]SubnetRequirement, 0, len(in))
	for _, s := range in {
		out = append(out, SubnetRequirement{
			ID: s.ID, Name: s.Name, CIDR: s.CIDR, Zone: s.Zone,
			SourceVLANIDs: append([]string(nil), s.SourceVLANIDs...), Workloads: append([]string(nil), s.Workloads...),
		})
	}
	return out
}

func groupsFromInput(in []stageagent.TargetDesignSecurityGroupRequirement) []SecurityGroupRequirement {
	if len(in) == 0 {
		return nil
	}
	out := make([]SecurityGroupRequirement, 0, len(in))
	for _, g := range in {
		out = append(out, SecurityGroupRequirement{Name: g.Name, Workloads: append([]string(nil), g.Workloads...)})
	}
	return out
}

// BuildStageOutput assembles target-design-output.v1 from Generate result + companion refs.
func BuildStageOutput(input stageagent.TargetDesignInput, result Result, sgRef *stageagent.ArtifactRef, diagramRefs, drawioRefs map[string]stageagent.ArtifactRef) stageagent.TargetDesignOutput {
	opts := make([]stageagent.TargetDesignOptionDTO, 0, len(result.Options))
	for _, o := range result.Options {
		wls := make([]stageagent.TargetDesignWorkloadDTO, 0, len(o.Workloads))
		for _, w := range o.Workloads {
			wls = append(wls, stageagent.TargetDesignWorkloadDTO{
				SourceKey: w.SourceKey, ID: w.ID, NIC: w.NIC, SecurityGroup: w.SecurityGroup,
				Profile: w.Profile, VCPUs: w.VCPUs, RAMGB: w.RAMGB, TargetIP: w.TargetIP, FloatingIP: w.FloatingIP,
				SubnetID: w.SubnetID,
			})
		}
		subnets := make([]stageagent.TargetDesignSubnetDTO, 0, len(o.Subnets))
		for _, s := range o.Subnets {
			acl, _ := json.Marshal(s.ACL)
			subnets = append(subnets, stageagent.TargetDesignSubnetDTO{
				ID: s.ID, Name: s.Name, CIDR: s.CIDR, Zone: s.Zone, NetworkACL: s.NetworkACL,
				DefaultACLAction: s.DefaultACLAction, ACLRules: acl, ACLRuleCount: len(s.ACL),
				Workloads: append([]string(nil), s.Workloads...), SourceVLANIDs: append([]string(nil), s.SourceVLANIDs...),
			})
		}
		groups := make([]stageagent.TargetDesignSecurityGroupDTO, 0, len(o.SecurityGroupSet))
		for _, g := range o.SecurityGroupSet {
			groups = append(groups, stageagent.TargetDesignSecurityGroupDTO{ID: g.ID, Name: g.Name, Workloads: append([]string(nil), g.Workloads...)})
		}
		dto := stageagent.TargetDesignOptionDTO{
			ID: o.ID, Access: o.Access, Controls: o.Controls, Name: o.Name,
			Placement: stageagent.TargetDesignPlacement{
				ClassicDatacenter: o.Placement.ClassicDatacenter, Region: o.Placement.Region, Zone: o.Placement.Zone,
			},
			AddressPrefix: o.AddressPrefix, SubnetCIDR: o.SubnetCIDR, PublicGateway: o.PublicGateway,
			NetworkACL: o.NetworkACL, SecurityPolicyStatus: o.SecurityPolicyStatus,
			DefaultACLAction: o.DefaultACLAction, DefaultSGAction: o.DefaultSGAction,
			Workloads: wls, DiagramSHA256: o.DiagramHash, ACLRuleCount: len(o.ACL),
			Subnets: subnets, SecurityGroups: groups,
		}
		if ref, ok := diagramRefs[o.ID]; ok {
			cp := ref
			dto.DiagramRef = &cp
		}
		if ref, ok := drawioRefs[o.ID]; ok {
			cp := ref
			dto.DrawioRef = &cp
		}
		opts = append(opts, dto)
	}
	cmp := make([]stageagent.TargetDesignOptionComparisonDTO, 0, len(result.OptionComparison))
	for _, c := range result.OptionComparison {
		cmp = append(cmp, stageagent.TargetDesignOptionComparisonDTO{
			OptionID: c.OptionID, Access: c.Access, Controls: c.Controls, PublicGateway: c.PublicGateway,
			FloatingIPCount: c.FloatingIPCount, SGRuleCount: c.SGRuleCount, ACLRuleCount: c.ACLRuleCount,
			UntranslatedRuleCount: c.UntranslatedRuleCount, Warnings: append([]string(nil), c.Warnings...),
			Recommended: c.Recommended,
		})
	}
	ips := make([]stageagent.TargetDesignIPMappingDTO, 0, len(result.IPMappings))
	for _, m := range result.IPMappings {
		ips = append(ips, stageagent.TargetDesignIPMappingDTO{
			SourceResourceID: m.SourceResourceID, SourceIP: m.SourceIP, VLANID: m.VLANID,
			TargetWorkloadID: m.TargetWorkloadID, TargetIP: m.TargetIP, Method: m.Method, SubnetID: m.SubnetID,
		})
	}
	rules := make([]stageagent.TargetDesignRuleDTO, 0, len(result.Rules))
	for _, r := range result.Rules {
		rules = append(rules, stageagent.TargetDesignRuleDTO{ID: r.ID, Status: r.Status, Message: r.Message})
	}
	req := input.Requirements
	if req.Name == "" {
		req = stageagent.TargetDesignRequirements{
			Name: result.Requirements.Name, Access: result.Requirements.Access, Controls: result.Requirements.Controls,
			Placement: stageagent.TargetDesignPlacement{
				ClassicDatacenter: result.Requirements.Placement.ClassicDatacenter,
				Region:            result.Requirements.Placement.Region,
				Zone:              result.Requirements.Placement.Zone,
			},
			AddressPrefix: result.Requirements.AddressPrefix, SubnetCIDR: result.Requirements.SubnetCIDR,
			ClassicCIDRs: result.Requirements.ClassicCIDRs, OnPremCIDRs: result.Requirements.OnPremCIDRs,
			RangesReviewed: result.Requirements.RangesReviewed, PublicWorkloads: result.Requirements.PublicWorkloads,
			AcceptedUntranslated: result.Requirements.AcceptedUntranslated,
		}
	}
	out := stageagent.TargetDesignOutput{
		SchemaVersion: stageagent.SchemaTargetDesignOutput, Status: result.Status,
		PolicyVersion: result.PolicyVersion, RulesHash: result.RulesHash, InputHash: result.InputHash,
		SourceDesignHash: result.SourceDesignHash, ProfileMappingHash: result.ProfileMappingHash,
		DiscoveryHash: result.DiscoveryHash, Requirements: req, Rules: rules, Options: opts,
		OptionComparison: cmp, IPMappings: ips, RecommendedOption: result.RecommendedOption,
		Warnings: append([]string(nil), result.Warnings...), SGPolicyHash: result.SGPolicyHash,
		RequiresReview: true, SecurityGroupPolicyRef: sgRef,
	}
	return out
}

// RequirementsFromInput maps stage input requirements into domain Requirements.
func RequirementsFromInput(accountID int64, selected []string, in stageagent.TargetDesignRequirements) Requirements {
	overrides := make([]IPOverride, 0, len(in.IPOverrides))
	for _, o := range in.IPOverrides {
		overrides = append(overrides, IPOverride{SourceResourceID: o.SourceResourceID, TargetIP: o.TargetIP})
	}
	return Requirements{
		AccountID: accountID, Selected: append([]string(nil), selected...), Name: in.Name,
		Access: in.Access, Controls: in.Controls,
		Placement: Placement{ClassicDatacenter: in.Placement.ClassicDatacenter, Region: in.Placement.Region, Zone: in.Placement.Zone},
		AddressPrefix: in.AddressPrefix, SubnetCIDR: in.SubnetCIDR,
		Subnets: subnetsFromInput(in.Subnets), SecurityGroups: groupsFromInput(in.SecurityGroups),
		ClassicCIDRs: append([]string(nil), in.ClassicCIDRs...), OnPremCIDRs: append([]string(nil), in.OnPremCIDRs...),
		RangesReviewed: in.RangesReviewed, PublicWorkloads: append([]string(nil), in.PublicWorkloads...),
		IPOverrides: overrides, AcceptedUntranslated: append([]string(nil), in.AcceptedUntranslated...),
	}
}
