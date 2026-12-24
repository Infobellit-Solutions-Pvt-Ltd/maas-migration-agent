package stagevalidate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
	"github.com/google/uuid"
)

// TargetDesignInput holds facts the Target Design validator recomputes against.
type TargetDesignInput struct {
	SourceVMIDs           []string
	ExecutionMode         string
	ArtifactID            string
	ArtifactVersion       int
	ArtifactSHA256        string
	ExecutionID           string
	Payload               []byte
	DiscoverySHA256       string
	SourceDesignSHA256    string
	ProfileMappingSHA256  string
	SGPolicySHA256        string
	ExpectedPolicyVersion string
}

// ValidateTargetDesign runs SCHEMA → INTEGRITY → INVARIANTS → POLICY.
func ValidateTargetDesign(ctx context.Context, in TargetDesignInput) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	rep := Report{
		SchemaVersion:    stageagent.SchemaStageValidation,
		ValidationID:     uuid.NewString(),
		ExecutionID:      in.ExecutionID,
		Stage:            stageagent.StageTargetDesign,
		ArtifactID:       in.ArtifactID,
		ArtifactVersion:  in.ArtifactVersion,
		ArtifactSHA256:   in.ArtifactSHA256,
		ValidatorVersion: ValidatorVersion,
		PolicyVersion:    PolicyVersion,
		ExecutionMode:    in.ExecutionMode,
		CreatedAt:        time.Now().UTC(),
		Acceptance:       stageagent.AcceptanceNone,
	}

	var out stageagent.TargetDesignOutput
	if err := json.Unmarshal(in.Payload, &out); err != nil || out.SchemaVersion != stageagent.SchemaTargetDesignOutput {
		rep.Levels = []Level{{Level: "SCHEMA", Status: LevelFail}}
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	if len(in.Payload) > 64<<20 {
		rep.Levels = []Level{{Level: "SCHEMA", Status: LevelFail}}
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "SCHEMA", Status: LevelPass})

	sum := sha256.Sum256(in.Payload)
	if hex.EncodeToString(sum[:]) != in.ArtifactSHA256 {
		rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelFail})
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelPass})

	var checks []Check
	var verdict string
	if isHyperVTargetDesign(out) {
		checks, verdict = hyperVTargetDesignInvariants(out, in)
	} else {
		checks, verdict = targetDesignInvariants(out, in)
	}
	status := LevelPass
	for _, c := range checks {
		if c.Status == LevelFail {
			status = LevelFail
			break
		}
	}
	rep.Levels = append(rep.Levels, Level{Level: "INVARIANTS", Status: status, Checks: checks})
	if status == LevelFail {
		rep.Verdict = verdict
		return rep, nil
	}

	if looksLikeSecret(string(in.Payload)) {
		rep.Levels = append(rep.Levels, Level{Level: "POLICY", Status: LevelFail})
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "POLICY", Status: LevelPass})
	rep.Verdict = stageagent.VerdictAccepted
	if in.ExecutionMode == stageagent.ModeAutonomous {
		rep.Acceptance = stageagent.AcceptanceSystem
	} else {
		rep.Acceptance = stageagent.AcceptancePendingApproval
	}
	return rep, nil
}

func isHyperVTargetDesign(out stageagent.TargetDesignOutput) bool {
	return out.TargetEnvironment == stageagent.TargetEnvironmentHyperV || out.MigrationPath == stageagent.MigrationPathVMwareToHyperV || out.PolicyVersion == "hyperv-target-design-v1" || out.Requirements.HyperV != nil
}

func hyperVTargetDesignInvariants(out stageagent.TargetDesignOutput, in TargetDesignInput) ([]Check, string) {
	checks := []Check{}
	verdict := stageagent.VerdictAccepted
	fail := func(id, code string, v string) {
		checks = append(checks, Check{ID: id, Status: LevelFail, BlockerCode: code})
		if precedence(v) > precedence(verdict) {
			verdict = v
		}
	}
	pass := func(id string) {
		checks = append(checks, Check{ID: id, Status: LevelPass})
	}
	if out.Status == "BLOCK" || out.Status == "NEEDS_INPUT" {
		fail("status_blocked", "status_blocked", stageagent.VerdictNeedsInput)
	} else {
		pass("status_ok")
	}
	wantPolicy := in.ExpectedPolicyVersion
	if wantPolicy == "" {
		wantPolicy = "hyperv-target-design-v1"
	}
	if out.PolicyVersion != wantPolicy {
		fail("policy_version", "policy_version", stageagent.VerdictRejected)
	} else {
		pass("policy_version")
	}
	if in.SourceDesignSHA256 != "" && out.SourceDesignHash != "" && out.SourceDesignHash != in.SourceDesignSHA256 {
		fail("source_hash", "source_hash", stageagent.VerdictRejected)
	} else {
		pass("source_hash")
	}
	if in.ProfileMappingSHA256 != "" && out.ProfileMappingHash != "" && out.ProfileMappingHash != in.ProfileMappingSHA256 {
		fail("profile_hash", "profile_hash", stageagent.VerdictRejected)
	} else {
		pass("profile_hash")
	}
	if out.Requirements.HyperV == nil {
		fail("hyperv_requirements", "hyperv_requirements", stageagent.VerdictNeedsInput)
	} else {
		pass("hyperv_requirements")
		arch := out.Requirements.HyperV.Storage.Architecture
		if arch == "" || arch == "UNSPECIFIED" {
			fail("storage_architecture", "storage_architecture", stageagent.VerdictNeedsInput)
		} else {
			pass("storage_architecture")
		}
	}
	if len(out.Options) < 2 {
		fail("options", "options", stageagent.VerdictRejected)
	} else {
		pass("options")
	}
	if out.RecommendedOption == "" {
		fail("recommended", "recommended", stageagent.VerdictRejected)
	} else {
		found := false
		for _, o := range out.Options {
			if o.ID == out.RecommendedOption {
				found = true
				break
			}
		}
		if !found {
			fail("recommended_exists", "recommended_exists", stageagent.VerdictRejected)
		} else {
			pass("recommended_exists")
		}
	}
	if len(out.OptionComparison) != len(out.Options) {
		fail("option_comparison", "option_comparison", stageagent.VerdictRejected)
	} else {
		pass("option_comparison")
	}
	failoverOK := len(out.Options) > 0
	for _, o := range out.Options {
		if o.HyperV == nil || len(o.HyperV.Failover.Evidence) == 0 {
			failoverOK = false
			break
		}
		if o.ID == out.RecommendedOption && !o.HyperV.Failover.Passed {
			failoverOK = false
		}
	}
	if !failoverOK {
		fail("failover", "failover", stageagent.VerdictRejected)
	} else {
		pass("failover")
	}
	acked := map[string]bool{}
	if out.Requirements.HyperV != nil {
		for _, id := range out.Requirements.HyperV.AcknowledgedGapIDs {
			acked[id] = true
		}
	}
	unacked := false
	for _, g := range out.HyperVGaps {
		if g.Severity == "blocker" && !acked[g.GapID] {
			unacked = true
			break
		}
	}
	if unacked {
		fail("blocker_gaps", "blocker_gaps", stageagent.VerdictRejected)
	} else {
		pass("blocker_gaps")
	}
	if out.SizingPolicyHash == "" {
		fail("sizing_policy", "sizing_policy", stageagent.VerdictRejected)
	} else {
		pass("sizing_policy")
	}
	return checks, verdict
}

func targetDesignInvariants(out stageagent.TargetDesignOutput, in TargetDesignInput) ([]Check, string) {
	checks := []Check{}
	verdict := stageagent.VerdictAccepted
	fail := func(id, code string, v string) {
		checks = append(checks, Check{ID: id, Status: LevelFail, BlockerCode: code})
		if precedence(v) > precedence(verdict) {
			verdict = v
		}
	}
	pass := func(id string) {
		checks = append(checks, Check{ID: id, Status: LevelPass})
	}

	if out.Status == "BLOCK" || out.Status == "NEEDS_INPUT" {
		fail("status_blocked", "status_blocked", stageagent.VerdictNeedsInput)
	} else {
		pass("status_ok")
	}
	if in.ExpectedPolicyVersion != "" && out.PolicyVersion != in.ExpectedPolicyVersion {
		fail("policy_version", "policy_version", stageagent.VerdictRejected)
	} else {
		pass("policy_version")
	}
	if in.SourceDesignSHA256 != "" && out.SourceDesignHash != "" && out.SourceDesignHash != in.SourceDesignSHA256 {
		fail("source_hash", "source_hash", stageagent.VerdictRejected)
	} else {
		pass("source_hash")
	}
	if in.ProfileMappingSHA256 != "" && out.ProfileMappingHash != "" && out.ProfileMappingHash != in.ProfileMappingSHA256 {
		fail("profile_hash", "profile_hash", stageagent.VerdictRejected)
	} else {
		pass("profile_hash")
	}
	if !out.Requirements.RangesReviewed {
		fail("ranges_reviewed", "ranges_reviewed", stageagent.VerdictNeedsInput)
	} else {
		pass("ranges_reviewed")
	}
	if len(out.Options) == 0 {
		fail("options", "options", stageagent.VerdictRejected)
	} else {
		pass("options")
	}
	if out.RecommendedOption == "" {
		fail("recommended", "recommended", stageagent.VerdictRejected)
	} else {
		found := false
		for _, o := range out.Options {
			if o.ID == out.RecommendedOption {
				found = true
				break
			}
		}
		if !found {
			fail("recommended_exists", "recommended_exists", stageagent.VerdictRejected)
		} else {
			pass("recommended_exists")
		}
	}
	if len(out.OptionComparison) != len(out.Options) {
		fail("option_comparison", "option_comparison", stageagent.VerdictRejected)
	} else {
		pass("option_comparison")
	}
	if len(out.IPMappings) == 0 {
		fail("ip_mappings", "ip_mappings", stageagent.VerdictNeedsInput)
	} else {
		pass("ip_mappings")
	}
	for _, o := range out.Options {
		if o.SubnetCIDR == "" || o.AddressPrefix == "" || len(o.Workloads) == 0 {
			fail("plan_shape", "plan_shape", stageagent.VerdictRejected)
			break
		}
		if o.DefaultSGAction != "deny" && o.SecurityPolicyStatus != "authored" {
			fail("sg_status", "sg_status", stageagent.VerdictRejected)
			break
		}
	}
	if !multiSubnetOutputOK(out) {
		fail("multi_subnet", "multi_subnet_invalid", stageagent.VerdictRejected)
	} else {
		pass("multi_subnet")
	}
	if out.SGPolicyHash == "" && out.SecurityGroupPolicyRef == nil {
		fail("sg_policy", "sg_policy", stageagent.VerdictRejected)
	} else {
		pass("sg_policy")
	}
	if in.SGPolicySHA256 != "" && out.SGPolicyHash != "" && out.SGPolicyHash != in.SGPolicySHA256 {
		fail("sg_hash", "sg_hash", stageagent.VerdictRejected)
	}
	_ = targetdesign.ControlsSGOnly
	return checks, verdict
}

func multiSubnetOutputOK(out stageagent.TargetDesignOutput) bool {
	if len(out.Requirements.Subnets) == 0 {
		return true
	}
	parent, err := netip.ParsePrefix(out.Requirements.AddressPrefix)
	if err != nil {
		return false
	}
	prefixes := []netip.Prefix{}
	for _, s := range out.Requirements.Subnets {
		p, err := netip.ParsePrefix(s.CIDR)
		if err != nil || p != p.Masked() || !parent.Contains(p.Addr()) || parent.Bits() > p.Bits() {
			return false
		}
		for _, prev := range prefixes {
			if prev.Overlaps(p) {
				return false
			}
		}
		prefixes = append(prefixes, p)
	}
	for _, o := range out.Options {
		if len(o.Subnets) != len(out.Requirements.Subnets) {
			return false
		}
		assigned := map[string]bool{}
		for _, s := range o.Subnets {
			if s.NetworkACL == "" {
				return false
			}
			if o.Controls == targetdesign.ControlsSGAndACL && s.ACLRuleCount == 0 {
				return false
			}
			for _, w := range s.Workloads {
				assigned[w] = true
			}
		}
		for _, w := range o.Workloads {
			if w.SubnetID == "" || !assigned[w.SourceKey] {
				return false
			}
		}
	}
	for _, m := range out.IPMappings {
		if m.SubnetID == "" {
			return false
		}
	}
	return true
}

func precedence(v string) int {
	switch v {
	case stageagent.VerdictRejected:
		return 3
	case stageagent.VerdictUnsupported:
		return 2
	case stageagent.VerdictNeedsInput:
		return 1
	default:
		return 0
	}
}
