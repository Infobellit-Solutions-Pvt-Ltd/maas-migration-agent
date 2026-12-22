package failurerouter

import (
	"strings"
)

// RouteInput describes a failed validation or check.
type RouteInput struct {
	FailureID         string
	SourceStage       string
	Codes             []string
	Category          string
	AffectedEntityIDs []string
	EvidenceRefs      []string
	Message           string
}

// RouteDecision identifies the agent responsible for correcting a failed check.
type RouteDecision struct {
	ResponsibleStage   string   `json:"responsible_stage"`
	AffectedEntityIDs  []string `json:"affected_entity_ids"`
	FindingCategory    string   `json:"finding_category"`
	EvidenceRefs       []string `json:"evidence_refs"`
	RequiredCorrection string   `json:"required_correction"`
	SuggestedAction    string   `json:"suggested_action"`
	HumanInputRequired bool     `json:"human_input_required"`
	Escalate           bool     `json:"escalate"`
}

// Route maps failed checks to the responsible stage using the Phase 2 routing table.
func Route(in RouteInput) RouteDecision {
	d := RouteDecision{
		AffectedEntityIDs: append([]string{}, in.AffectedEntityIDs...),
		EvidenceRefs:      append([]string{}, in.EvidenceRefs...),
		FindingCategory:   in.Category,
		HumanInputRequired: true,
		SuggestedAction:   "CORRECT_AND_REAPPROVE",
	}
	if d.AffectedEntityIDs == nil {
		d.AffectedEntityIDs = []string{}
	}
	if d.EvidenceRefs == nil {
		d.EvidenceRefs = []string{}
	}
	text := strings.ToLower(strings.Join(append(append([]string{}, in.Codes...), in.Category, in.Message), " "))

	switch {
	case containsAny(text, "unsupported"):
		d.ResponsibleStage = "ENGINEERING"
		d.Escalate = true
		d.SuggestedAction = ActionEscalate
		d.RequiredCorrection = "Unsupported change requires engineering review"
	case containsAny(text, "terraform", "echo", "starwind", "post_migrate", "post-migrate", "migration_execution"):
		d.ResponsibleStage = "MIGRATION_EXECUTION"
		d.RequiredCorrection = "Correct the migration execution failure and rerun validation"
	case containsAny(text, "landing_zone", "landing zone", "subnet", "nacl", "acl", "security_group", "security group", "sg_", "vsi", "ip_unmappable", "target_design", "hyperv_host", "cluster storage"):
		d.ResponsibleStage = "TARGET_DESIGN"
		d.RequiredCorrection = "Revise the target design: landing zone, subnets, security groups, NACLs, or VSI placement"
	case containsAny(text, "mapping", "profile", "readiness", "compatibility"):
		d.ResponsibleStage = "PROFILE_MAPPING"
		d.RequiredCorrection = "Reevaluate readiness and profile mapping"
	case containsAny(text, "topology", "diagram", "overlay", "relationship", "source_design", "vm_membership"):
		d.ResponsibleStage = "SOURCE_DESIGN"
		d.RequiredCorrection = "Correct source topology facts or the source design diagram"
	case containsAny(text, "inventory", "discovery", "missing_source", "dependency", "rvtools", "collection"):
		d.ResponsibleStage = "DISCOVERY"
		d.RequiredCorrection = "Supply or recollect missing inventory and source facts"
	default:
		switch strings.ToUpper(in.SourceStage) {
		case "DISCOVERY", "SOURCE_DESIGN", "PROFILE_MAPPING", "TARGET_DESIGN", "MIGRATION_EXECUTION":
			d.ResponsibleStage = strings.ToUpper(in.SourceStage)
		default:
			d.ResponsibleStage = "SOURCE_DESIGN"
		}
		d.RequiredCorrection = "Review the failed check and correct the responsible stage"
	}
	if in.Message != "" {
		d.RequiredCorrection += ": " + in.Message
	}
	if d.FindingCategory == "" && len(in.Codes) > 0 {
		d.FindingCategory = in.Codes[0]
	}
	return d
}

func containsAny(text string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(text, n) {
			return true
		}
	}
	return false
}
