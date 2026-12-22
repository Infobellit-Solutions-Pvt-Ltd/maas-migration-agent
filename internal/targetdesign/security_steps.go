package targetdesign

import "context"

func authorSecurity(ctx context.Context, work *designWork) (*designWork, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if work.result.Status == "BLOCK" || work.result.Status == "NEEDS_INPUT" {
		return work, nil
	}
	mapped := MapIPs(MapIPsArgs{
		SubnetCIDR:  work.result.Requirements.SubnetCIDR,
		Selected:    work.selected,
		Overrides:   work.result.Requirements.IPOverrides,
		SelectedIDs: work.result.Requirements.Selected,
	})
	if len(work.result.Requirements.Subnets) > 0 {
		mapped = MapIPsMultiSubnet(work.result.Requirements, work.selected)
	}
	if len(mapped.Blockers) > 0 {
		work.issue("D3", "NEEDS_INPUT", "Selected workloads could not be mapped to subnet IPs.")
		work.result.Blockers = append(work.result.Blockers, mapped.Blockers...)
		return work, nil
	}
	work.result.IPMappings = mapped.Mappings

	resources := work.sourceResources
	if work.discoveryInventory != nil {
		resources = work.discoveryInventory.Resources
	}
	converted := ConvertFirewallRules(ConvertFirewallArgs{
		Resources: resources, Selected: work.selected, IPMappings: mapped.Mappings,
	})
	sg := AuthorSGPolicy(AuthorSGPolicyArgs{
		ConvertedRules:            converted.Rules,
		Untranslated:              converted.Untranslated,
		CommunicationRequirements: work.communicationRequirements,
		PublicWorkloads:           work.result.Requirements.PublicWorkloads,
		AcceptedUntranslated:      work.result.Requirements.AcceptedUntranslated,
	})
	work.result.Warnings = append(work.result.Warnings, converted.Warnings...)
	if len(sg.Blockers) > 0 {
		work.issue("D6", "NEEDS_INPUT", "Security group policy needs firewall or communication evidence.")
		work.result.Blockers = append(work.result.Blockers, sg.Blockers...)
		return work, nil
	}
	for _, d := range sg.Decisions {
		switch d {
		case "firewall_rule_untranslatable":
			work.issue("D6", "NEEDS_INPUT", "Untranslated firewall rules require operator acceptance.")
			work.result.Blockers = append(work.result.Blockers, d)
		case "sg_broad_rule_not_public":
			work.issue("D6", "NEEDS_INPUT", "Broad security group rules require public workload selection.")
			work.result.Blockers = append(work.result.Blockers, d)
		}
	}
	if work.result.Status == "NEEDS_INPUT" || work.result.Status == "BLOCK" {
		return work, nil
	}
	policy := sg.Policy
	work.sgPolicy = &policy
	work.result.SecurityGroupPolicy = &policy
	work.result.SGPolicyHash = jsonHash(policy)
	return work, nil
}
