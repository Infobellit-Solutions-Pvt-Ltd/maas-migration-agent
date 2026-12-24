package hyperv

import "fmt"

// SimulateFailover verifies placement on remaining nodes after each eligible failure.
// Aggregate capacity alone is not a pass.
func SimulateFailover(topo Topology, policy Policy, placement []Placement, cpuHeadroom, memoryHeadroom int) FailoverReport {
	rep := FailoverReport{Tolerance: policy.FailoverNodes, Passed: true, Evidence: []string{}}
	if policy.FailoverNodes <= 0 {
		rep.Evidence = append(rep.Evidence, "failover tolerance is zero; node-failure placement was not required")
		return rep
	}
	if len(topo.Nodes) <= policy.FailoverNodes {
		rep.Passed = false
		rep.Evidence = append(rep.Evidence, "cluster does not have enough nodes to survive the configured failure count")
		return rep
	}
	inflated := inflateTopology(topo, cpuHeadroom, memoryHeadroom)
	byVM := map[string]VM{}
	for _, vm := range inflated.VMs {
		byVM[vm.ResourceID] = vm
	}
	nodes := usableNodes(topo, policy)
	for _, failed := range topo.Nodes {
		remaining := []nodeCap{}
		for _, n := range nodes {
			if n.id != failed.ID {
				remaining = append(remaining, n)
			}
		}
		need := Topology{VMs: []VM{}, NICSwitch: topo.NICSwitch}
		for _, p := range placement {
			if vm, ok := byVM[p.ResourceID]; ok {
				need.VMs = append(need.VMs, vm)
			}
		}
		_, gaps := placeVMs(need, remaining)
		if len(gaps) > 0 {
			rep.Passed = false
			rep.FailedNodes = append(rep.FailedNodes, failed.ID)
			for _, g := range gaps {
				rep.UnplacedVMs = append(rep.UnplacedVMs, g.ResourceID)
			}
			rep.Evidence = append(rep.Evidence, fmt.Sprintf("after failure of %s, %d VM(s) could not be placed on remaining nodes", failed.ID, len(gaps)))
			continue
		}
		rep.Evidence = append(rep.Evidence, fmt.Sprintf("after failure of %s, every VM placed on remaining nodes", failed.ID))
	}
	return rep
}
