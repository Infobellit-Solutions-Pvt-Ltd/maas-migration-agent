package hyperv

import "strings"

// Generate builds Hyper-V cluster alternatives from mapping targets and requirements.
func Generate(req Requirements, vms []VM) (Result, error) {
	policy, err := LoadPolicy()
	if err != nil {
		return Result{}, err
	}
	if req.SizingPolicyID != "" && req.SizingPolicyID != policy.PolicyID {
		return Result{Status: "NEEDS_INPUT", Blockers: []string{"unknown_sizing_policy"}, Policy: policy}, nil
	}
	topo := BuildTopology(req, vms)
	res := Result{Policy: policy, Topology: topo, Gaps: append([]Gap(nil), topo.Gaps...)}
	if len(topo.Missing) > 0 {
		res.Status = "NEEDS_INPUT"
		res.Blockers = append([]string(nil), topo.Missing...)
		return res, nil
	}
	if len(vms) == 0 {
		res.Status = "NEEDS_INPUT"
		res.Blockers = []string{"no_hyperv_mappings"}
		return res, nil
	}

	balanced := buildAlternative(OptionBalanced, "Balanced headroom", topo, policy, policy.CPUHeadroomPercent, policy.MemoryHeadroomPercent, policy.StorageHeadroomPercent,
		"Places VMs with the documented lab headroom and verifies single-node failover.")
	headroom := buildAlternative(OptionHeadroom, "Extra headroom", topo, policy, policy.AlternateCPUHeadroomPercent, policy.AlternateMemoryHeadroomPercent, policy.AlternateStorageHeadroomPercent,
		"Keeps the same cluster facts and raises CPU, memory, and storage headroom for comparison.")
	res.Alternatives = []Alternative{balanced, headroom}
	res.Gaps = mergeGaps(balanced.Gaps, headroom.Gaps)

	recommended := ""
	if balanced.Sizing.Fits && balanced.Failover.Passed && !hasBlocker(balanced.Gaps) {
		recommended = balanced.ID
		res.Alternatives[0].Recommended = true
	} else if headroom.Sizing.Fits && headroom.Failover.Passed && !hasBlocker(headroom.Gaps) {
		recommended = headroom.ID
		res.Alternatives[1].Recommended = true
	}
	res.RecommendedOption = recommended
	if recommended == "" {
		res.Status = "BLOCK"
		res.Blockers = []string{"no_feasible_alternative"}
		return res, nil
	}
	res.Status = "PASS"
	return res, nil
}

func buildAlternative(id, name string, topo Topology, policy Policy, cpu, mem, storage int, rationale string) Alternative {
	sizing, placement, gaps := Size(topo, policy, cpu, mem, storage)
	failover := SimulateFailover(topo, policy, placement, cpu, mem)
	if policy.FailoverNodes > 0 && !failover.Passed {
		gaps = append(gaps, Gap{GapID: id + ":failover", Severity: SeverityBlocker, Code: "failover_failed", Message: "Configured node failure cannot place every VM on the remaining nodes"})
	}
	alt := Alternative{
		ID: id, Name: name, StorageArchitecture: topo.Storage.Architecture, Placement: placement,
		Sizing: sizing, Failover: failover, Gaps: gaps, Rationale: rationale,
		Constraints: []string{"capacity decisions use the versioned sizing policy", "storage architecture is operator-supplied"},
	}
	if !sizing.Fits {
		alt.Risks = append(alt.Risks, "cluster capacity or placement does not fit this headroom")
	}
	if !failover.Passed {
		alt.Risks = append(alt.Risks, "failover simulation failed")
	}
	alt.Diagram, alt.Drawio = renderDiagrams(alt, topo)
	return alt
}

func hasBlocker(gaps []Gap) bool {
	for _, g := range gaps {
		if g.Severity == SeverityBlocker {
			return true
		}
	}
	return false
}

func mergeGaps(sets ...[]Gap) []Gap {
	seen := map[string]bool{}
	out := []Gap{}
	for _, set := range sets {
		for _, g := range set {
			if seen[g.GapID] {
				continue
			}
			seen[g.GapID] = true
			out = append(out, g)
		}
	}
	return out
}

// AcknowledgedBlockers reports whether every blocker gap was acknowledged.
func AcknowledgedBlockers(gaps []Gap, acked []string) bool {
	have := map[string]bool{}
	for _, id := range acked {
		have[strings.TrimSpace(id)] = true
	}
	for _, g := range gaps {
		if g.Severity == SeverityBlocker && !have[g.GapID] {
			return false
		}
	}
	return true
}
