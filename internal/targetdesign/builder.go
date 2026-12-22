package targetdesign

import (
	"context"
	"slices"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
)

func plannedID(key string) string         { return "planned-" + digest([]byte(key))[:16] }
func subnetACLID(req Requirements) string { return plannedID("acl:" + req.Name + ":" + req.SubnetCIDR) }

func optionID(access, controls string) string {
	c := "sg"
	if controls == ControlsSGAndACL {
		c = "sg_acl"
	}
	return strings.ToLower(access) + "_" + c
}

func buildBothOptions(ctx context.Context, work *designWork) (*designWork, error) {
	accesses := []string{AccessOutboundOnly}
	if len(work.result.Requirements.PublicWorkloads) > 0 {
		accesses = append(accesses, AccessInboundOutbound)
	}
	controls := []string{ControlsSGOnly, ControlsSGAndACL}
	aclRules := []ACLRule{}
	if work.sgPolicy != nil {
		aclRules = AuthorACLPolicy(AuthorACLPolicyArgs{Policy: *work.sgPolicy})
	}
	for _, access := range accesses {
		for _, ctrl := range controls {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			work.result.Options = append(work.result.Options, buildOption(work, access, ctrl, aclRules))
		}
	}
	return work, nil
}

func buildOption(work *designWork, access, controls string, aclRules []ACLRule) DesignSpec {
	req := work.result.Requirements
	publicGateway := access == AccessOutboundOnly
	option := DesignSpec{
		ID: optionID(access, controls), Access: access, Controls: controls,
		Name: req.Name, Placement: req.Placement, AddressPrefix: req.AddressPrefix, SubnetCIDR: req.SubnetCIDR,
		PublicGateway: publicGateway, NetworkACL: subnetACLID(req),
		SecurityPolicyStatus: "authored", DefaultSGAction: "deny",
	}
	if controls == ControlsSGAndACL {
		option.DefaultACLAction = "deny"
		option.ACL = slices.Clone(aclRules)
	}
	ipByKey := map[string]string{}
	for _, m := range work.result.IPMappings {
		ipByKey[m.SourceResourceID] = m.TargetIP
	}
	fipCount := 0
	for _, r := range work.selected {
		key := r.Kind + ":" + r.ID
		id := plannedID(key)
		profile, vcpus, ram := resolveProfile(work, key)
		public := access == AccessInboundOutbound && slices.Contains(req.PublicWorkloads, key)
		if public {
			fipCount++
		}
		if access == AccessInboundOutbound && !public {
			option.PublicGateway = true
		}
		option.Workloads = append(option.Workloads, Workload{
			SourceKey: key, ID: id, NIC: id + "-nic", SecurityGroup: id + "-sg",
			Profile: profile, VCPUs: vcpus, RAMGB: ram, TargetIP: ipByKey[key], FloatingIP: public,
		})
	}
	_ = fipCount
	attachMultiSubnet(work, &option, aclRules)
	return option
}

func resolveProfile(work *designWork, key string) (profile string, vcpus, ram int) {
	m := work.mappings[key]
	intent := work.intents[key]
	if intent == "" {
		intent = m.Selection.DefaultIntent
	}
	if intent == "" {
		intent = profilemapping.IntentBalanced
	}
	for _, o := range m.Options {
		if o.Intent == intent {
			return o.Profile, o.VCPUs, o.RAMGB
		}
	}
	if m.Recommendation != nil {
		return m.Recommendation.Profile, m.Recommendation.VCPUs, m.Recommendation.RAMGB
	}
	return "", 0, 0
}

func buildOptionComparison(work *designWork) {
	req := work.result.Requirements
	recommended := optionID(req.Access, effectiveControls(req))
	sgCount := 0
	untranslated := 0
	if work.sgPolicy != nil {
		sgCount = len(work.sgPolicy.Rules)
		untranslated = len(work.sgPolicy.Untranslated)
	}
	out := make([]OptionComparison, 0, len(work.result.Options))
	for _, opt := range work.result.Options {
		fips := 0
		for _, w := range opt.Workloads {
			if w.FloatingIP {
				fips++
			}
		}
		out = append(out, OptionComparison{
			OptionID: opt.ID, Access: opt.Access, Controls: opt.Controls,
			PublicGateway: opt.PublicGateway, FloatingIPCount: fips,
			SGRuleCount: sgCount, ACLRuleCount: len(opt.ACL),
			UntranslatedRuleCount: untranslated,
			Recommended:           opt.ID == recommended,
		})
	}
	work.result.OptionComparison = out
}

func effectiveControls(req Requirements) string {
	if req.Controls == ControlsSGAndACL {
		return ControlsSGAndACL
	}
	return ControlsSGOnly
}
