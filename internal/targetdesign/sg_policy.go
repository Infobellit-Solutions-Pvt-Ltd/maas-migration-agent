package targetdesign

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// AuthorSGPolicyArgs is the tool input for targetdesign.author_sg_policy.
type AuthorSGPolicyArgs struct {
	ConvertedRules            []PolicyRule                          `json:"converted_rules"`
	Untranslated              []UntranslatedRule                    `json:"untranslated"`
	CommunicationRequirements []stageagent.CommunicationRequirement `json:"communication_requirements"`
	PublicWorkloads           []string                              `json:"public_workloads"`
	AcceptedUntranslated      []string                              `json:"accepted_untranslated"`
}

// AuthorSGPolicyResult is the tool output.
type AuthorSGPolicyResult struct {
	Policy    SecurityGroupPolicy `json:"policy"`
	Blockers  []string            `json:"blockers,omitempty"`
	Decisions []string            `json:"decisions,omitempty"`
}

// AuthorSGPolicy builds security-group-policy.v1 from converted firewall rules and communication requirements.
func AuthorSGPolicy(args AuthorSGPolicyArgs) AuthorSGPolicyResult {
	if len(args.ConvertedRules) == 0 && len(args.CommunicationRequirements) == 0 {
		return AuthorSGPolicyResult{Blockers: []string{"missing_communication_evidence"}}
	}
	public := map[string]bool{}
	for _, k := range args.PublicWorkloads {
		public[k] = true
	}
	accepted := map[string]bool{}
	for _, r := range args.AcceptedUntranslated {
		accepted[r] = true
	}

	rules := make([]PolicyRule, 0, len(args.ConvertedRules)+len(args.CommunicationRequirements))
	decisions := []string{}
	for _, r := range args.ConvertedRules {
		if r.Broad {
			ok := false
			for _, key := range []string{strings.TrimPrefix(r.Source, "vsi:"), strings.TrimPrefix(r.Destination, "vsi:")} {
				if public[key] || public[sourceKeyFromVMRef(key)] {
					ok = true
					break
				}
			}
			if !ok && (r.Source == "0.0.0.0/0" || r.Destination == "0.0.0.0/0") {
				// Broad CIDR without a public workload endpoint.
				for _, key := range args.PublicWorkloads {
					_ = key
				}
				if len(args.PublicWorkloads) == 0 {
					decisions = append(decisions, "sg_broad_rule_not_public")
					continue
				}
			}
		}
		rules = append(rules, r)
	}
	for _, c := range args.CommunicationRequirements {
		from := "vsi:" + normalizeVMRef(c.From)
		to := "vsi:" + normalizeVMRef(c.To)
		proto := strings.ToLower(c.Protocol)
		if proto == "" {
			proto = "tcp"
		}
		rules = append(rules, PolicyRule{
			Direction: "ingress", Protocol: proto, PortMin: c.Port, PortMax: c.Port,
			Source: from, Destination: to, Reason: c.Purpose,
			Origin: OriginCommunicationRequirement, SourceRuleRefs: []string{c.EvidenceRef},
		})
	}
	rules = mergeIdenticalRules(rules)

	for _, u := range args.Untranslated {
		if !accepted[u.Ref] {
			decisions = append(decisions, "firewall_rule_untranslatable")
			break
		}
	}

	return AuthorSGPolicyResult{
		Policy: SecurityGroupPolicy{
			SchemaVersion: "security-group-policy.v1",
			DefaultAction: "deny",
			Rules:         rules,
			Untranslated:  append([]UntranslatedRule(nil), args.Untranslated...),
		},
		Decisions: uniqueStrings(decisions),
	}
}

func normalizeVMRef(ref string) string {
	ref = strings.TrimSpace(ref)
	ref = strings.TrimPrefix(ref, "vsi:")
	ref = strings.TrimPrefix(ref, "virtual_guest:")
	if strings.HasPrefix(ref, "vm-") {
		return "vm:" + strings.TrimPrefix(ref, "vm-")
	}
	if !strings.Contains(ref, ":") {
		return "vm:" + ref
	}
	return ref
}

func mergeIdenticalRules(in []PolicyRule) []PolicyRule {
	type key struct {
		Direction, Protocol, Source, Destination string
		PortMin, PortMax                         int
	}
	idx := map[key]int{}
	out := []PolicyRule{}
	for _, r := range in {
		k := key{r.Direction, r.Protocol, r.Source, r.Destination, r.PortMin, r.PortMax}
		if i, ok := idx[k]; ok {
			out[i].SourceRuleRefs = uniqueStrings(append(out[i].SourceRuleRefs, r.SourceRuleRefs...))
			if r.Origin != "" && !strings.Contains(out[i].Origin, r.Origin) {
				out[i].Origin = out[i].Origin + "," + r.Origin
			}
			out[i].Broad = out[i].Broad || r.Broad
			continue
		}
		idx[k] = len(out)
		cp := r
		cp.SourceRuleRefs = slices.Clone(r.SourceRuleRefs)
		out = append(out, cp)
	}
	return out
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// CommunicationCovered reports whether every communication requirement has a matching SG rule.
func CommunicationCovered(policy SecurityGroupPolicy, reqs []stageagent.CommunicationRequirement) bool {
	for _, c := range reqs {
		from := "vsi:" + normalizeVMRef(c.From)
		to := "vsi:" + normalizeVMRef(c.To)
		found := false
		for _, r := range policy.Rules {
			if r.Source == from && r.Destination == to &&
				strings.EqualFold(r.Protocol, c.Protocol) &&
				r.PortMin <= c.Port && r.PortMax >= c.Port {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func ruleRef(r PolicyRule) string {
	return fmt.Sprintf("%s/%s/%s->%s/%d-%d", r.Origin, r.Direction, r.Source, r.Destination, r.PortMin, r.PortMax)
}
