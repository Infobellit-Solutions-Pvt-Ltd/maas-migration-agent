package hyperv

import (
	"fmt"
	"math"
	"sort"
)

type nodeCap struct {
	id  string
	cpu int
	mem int
}

// Size applies the versioned policy to a topology. Capacity is deterministic.
func Size(topo Topology, policy Policy, cpuHeadroom, memoryHeadroom, storageHeadroom int) (SizingEvidence, []Placement, []Gap) {
	gaps := append([]Gap(nil), topo.Gaps...)
	ev := SizingEvidence{
		PolicyID: policy.PolicyID, PolicyVersion: policy.PolicyVersion, PolicyHash: policy.Hash,
		CPUHeadroomPercent: cpuHeadroom, MemoryHeadroomPercent: memoryHeadroom,
	}
	if policy.CPUOversubscription <= 0 {
		gaps = append(gaps, Gap{GapID: "policy:oversubscription", Severity: SeverityBlocker, Code: "policy_invalid", Message: "CPU oversubscription must be supplied by the versioned policy"})
		return ev, nil, gaps
	}
	nodes := usableNodes(topo, policy)
	usableCPU, usableMem := 0, 0
	for _, n := range nodes {
		usableCPU += n.cpu
		usableMem += n.mem
	}
	reqCPU, reqMem := 0, 0
	var reqDisk float64
	for _, vm := range topo.VMs {
		reqCPU += vm.VCPUs
		reqMem += vm.MemoryMiB
		reqDisk += vm.DiskGB
	}
	reqCPU = withHeadroom(reqCPU, cpuHeadroom)
	reqMem = withHeadroom(reqMem, memoryHeadroom)
	reqDisk = reqDisk * (1 + float64(storageHeadroom)/100)
	availDisk := topo.Storage.FreeGB
	if availDisk <= 0 {
		availDisk = topo.Storage.CapacityGB
	}
	ev.RequiredVCPUs = reqCPU
	ev.RequiredMemoryMiB = reqMem
	ev.RequiredStorageGB = reqDisk
	ev.AvailableVCPUs = usableCPU
	ev.AvailableMemoryMiB = usableMem
	ev.AvailableStorageGB = availDisk
	if reqCPU > usableCPU || reqMem > usableMem {
		gaps = append(gaps, Gap{GapID: "cluster:capacity", Severity: SeverityBlocker, Code: "insufficient_capacity", Message: "Cluster CPU or memory cannot host the selected VMs with the policy headroom"})
	}
	if reqDisk > availDisk {
		gaps = append(gaps, Gap{GapID: "cluster:storage", Severity: SeverityBlocker, Code: "insufficient_storage", Message: "Storage capacity cannot host the selected VM disks with the policy headroom"})
	}
	if len(topo.Nodes) < policy.MinNodes {
		gaps = append(gaps, Gap{GapID: "cluster:nodes", Severity: SeverityBlocker, Code: "insufficient_nodes", Message: fmt.Sprintf("Failover cluster requires at least %d nodes", policy.MinNodes)})
	}

	placed, placeGaps := placeVMs(inflateTopology(topo, cpuHeadroom, memoryHeadroom), nodes)
	gaps = append(gaps, placeGaps...)
	ev.Fits = true
	if len(topo.Missing) > 0 {
		ev.Fits = false
	}
	for _, g := range gaps {
		if g.Severity == SeverityBlocker {
			ev.Fits = false
			break
		}
	}
	return ev, placed, gaps
}

func usableNodes(topo Topology, policy Policy) []nodeCap {
	nodes := []nodeCap{}
	for _, n := range topo.Nodes {
		cpu := n.LogicalProcessors - n.ReservedCPU
		mem := n.MemoryMiB - n.ReservedMemoryMiB
		if cpu < 0 {
			cpu = 0
		}
		if mem < 0 {
			mem = 0
		}
		cpu = int(math.Floor(float64(cpu) * policy.CPUOversubscription))
		nodes = append(nodes, nodeCap{id: n.ID, cpu: cpu, mem: mem})
	}
	return nodes
}

func inflateTopology(topo Topology, cpuHeadroom, memoryHeadroom int) Topology {
	out := topo
	out.VMs = make([]VM, len(topo.VMs))
	for i, vm := range topo.VMs {
		vm.VCPUs = withHeadroom(vm.VCPUs, cpuHeadroom)
		vm.MemoryMiB = withHeadroom(vm.MemoryMiB, memoryHeadroom)
		out.VMs[i] = vm
	}
	return out
}

func withHeadroom(v, pct int) int {
	if pct <= 0 {
		return v
	}
	return int(math.Ceil(float64(v) * (1 + float64(pct)/100)))
}

func placeVMs(topo Topology, nodes []nodeCap) ([]Placement, []Gap) {
	caps := append([]nodeCap(nil), nodes...)
	vms := append([]VM(nil), topo.VMs...)
	sort.Slice(vms, func(i, j int) bool {
		if vms[i].MemoryMiB == vms[j].MemoryMiB {
			return vms[i].ResourceID < vms[j].ResourceID
		}
		return vms[i].MemoryMiB > vms[j].MemoryMiB
	})
	placed := []Placement{}
	gaps := []Gap{}
	for _, vm := range vms {
		best := -1
		for i, n := range caps {
			if n.cpu >= vm.VCPUs && n.mem >= vm.MemoryMiB {
				if best < 0 || n.mem > caps[best].mem {
					best = i
				}
			}
		}
		if best < 0 {
			gaps = append(gaps, Gap{
				GapID: vm.ResourceID + ":unplaced", ResourceID: vm.ResourceID, Severity: SeverityBlocker,
				Code: "placement_failed", Message: "VM cannot be placed on any remaining node",
			})
			continue
		}
		caps[best].cpu -= vm.VCPUs
		caps[best].mem -= vm.MemoryMiB
		sw := []string{}
		seen := map[string]bool{}
		for _, nic := range vm.NICs {
			if sid := topo.NICSwitch[vm.ResourceID+"/"+nic.ID]; sid != "" && !seen[sid] {
				seen[sid] = true
				sw = append(sw, sid)
			}
		}
		placed = append(placed, Placement{
			ResourceID: vm.ResourceID, NodeID: caps[best].id, VCPUs: vm.VCPUs, MemoryMiB: vm.MemoryMiB, DiskGB: vm.DiskGB, Switches: sw,
		})
	}
	return placed, gaps
}
