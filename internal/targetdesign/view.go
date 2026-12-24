package targetdesign

import "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"

const SchemaTargetDesignView = "target-design-view.v1"

// ViewSummary is the top strip for Target Design UI.
type ViewSummary struct {
	OptionCount       int    `json:"option_count"`
	RecommendedOption string `json:"recommended_option"`
	VSICount          int    `json:"vsi_count"`
	SGRuleCount       int    `json:"sg_rule_count"`
	UntranslatedCount int    `json:"untranslated_count"`
	Status            string `json:"status"`
}

// StageView is the parsed frontend-facing DTO for Target Design.
type StageView struct {
	SchemaVersion     string                                       `json:"schema_version"`
	Summary           ViewSummary                                  `json:"summary"`
	Placement         stageagent.TargetDesignPlacement             `json:"placement"`
	VPC               map[string]any                               `json:"vpc"`
	IPMappings        []stageagent.TargetDesignIPMappingDTO        `json:"ip_mappings"`
	Workloads         []stageagent.TargetDesignWorkloadDTO         `json:"workloads"`
	Options           []stageagent.TargetDesignOptionDTO           `json:"options"`
	OptionComparison  []stageagent.TargetDesignOptionComparisonDTO `json:"option_comparison"`
	SecurityGroup     *SecurityGroupPolicy                         `json:"security_group_policy,omitempty"`
	Warnings          []string                                     `json:"warnings,omitempty"`
	Platform          string                                       `json:"platform,omitempty"`
	TargetEnvironment string                                       `json:"target_environment,omitempty"`
	MigrationPath     string                                       `json:"migration_path,omitempty"`
	HyperVGaps        []stageagent.TargetDesignHyperVGapDTO        `json:"hyperv_gaps,omitempty"`
	SizingPolicyID    string                                       `json:"sizing_policy_id,omitempty"`
	SizingPolicyHash  string                                       `json:"sizing_policy_sha256,omitempty"`
}

// BuildView parses target-design-output into a stable UI DTO.
func BuildView(out stageagent.TargetDesignOutput, sg *SecurityGroupPolicy) StageView {
	vsiCount := 0
	workloads := []stageagent.TargetDesignWorkloadDTO{}
	if len(out.Options) > 0 {
		rec := out.RecommendedOption
		for _, o := range out.Options {
			if o.ID == rec || (rec == "" && len(workloads) == 0) {
				workloads = o.Workloads
				vsiCount = len(o.Workloads)
				break
			}
		}
		if len(workloads) == 0 {
			workloads = out.Options[0].Workloads
			vsiCount = len(workloads)
		}
	}
	sgCount, untranslated := 0, 0
	if sg != nil {
		sgCount = len(sg.Rules)
		untranslated = len(sg.Untranslated)
	}
	for _, c := range out.OptionComparison {
		if c.Recommended {
			sgCount = c.SGRuleCount
			untranslated = c.UntranslatedRuleCount
			break
		}
	}
	return StageView{
		SchemaVersion: SchemaTargetDesignView,
		Summary: ViewSummary{
			OptionCount: len(out.Options), RecommendedOption: out.RecommendedOption,
			VSICount: vsiCount, SGRuleCount: sgCount, UntranslatedCount: untranslated, Status: out.Status,
		},
		Placement: out.Requirements.Placement,
		VPC: map[string]any{
			"name":           out.Requirements.Name,
			"address_prefix": out.Requirements.AddressPrefix,
			"subnet_cidr":    out.Requirements.SubnetCIDR,
			"access":         out.Requirements.Access,
			"controls":       out.Requirements.Controls,
			"region":         out.Requirements.Placement.Region,
			"zone":           out.Requirements.Placement.Zone,
		},
		IPMappings: out.IPMappings, Workloads: workloads, Options: out.Options,
		OptionComparison: out.OptionComparison, SecurityGroup: sg, Warnings: out.Warnings,
		Platform: out.Platform, TargetEnvironment: out.TargetEnvironment, MigrationPath: out.MigrationPath,
		HyperVGaps: out.HyperVGaps, SizingPolicyID: out.SizingPolicyID, SizingPolicyHash: out.SizingPolicyHash,
	}
}
