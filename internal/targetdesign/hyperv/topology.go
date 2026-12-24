package hyperv

import (
	"fmt"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

var requiredRoles = []string{RoleManagement, RoleCluster, RoleLiveMigration, RoleVMWorkload}

// MissingRequirements reports operator facts the cluster design cannot invent.
func MissingRequirements(req Requirements) []string {
	missing := []string{}
	if strings.TrimSpace(req.ClusterName) == "" {
		missing = append(missing, "cluster_name")
	}
	if len(req.Nodes) < 1 {
		missing = append(missing, "nodes")
	}
	for i, n := range req.Nodes {
		if strings.TrimSpace(n.ID) == "" || n.LogicalProcessors <= 0 || n.MemoryMiB <= 0 {
			missing = append(missing, fmt.Sprintf("node_capacity_%d", i+1))
		}
	}
	arch := strings.ToUpper(strings.TrimSpace(req.Storage.Architecture))
	if arch == "" || arch == StorageUnspecified {
		missing = append(missing, "storage_architecture")
	}
	if req.Storage.CapacityGB <= 0 && req.Storage.FreeGB <= 0 {
		missing = append(missing, "storage_capacity")
	}
	have := map[string]bool{}
	for _, n := range req.Networks {
		have[strings.ToLower(strings.TrimSpace(n.Role))] = true
	}
	for _, role := range requiredRoles {
		if !have[role] {
			missing = append(missing, "network_role_"+role)
		}
	}
	if len(req.Switches) == 0 {
		missing = append(missing, "virtual_switches")
	}
	return missing
}

// BuildTopology constructs the cluster model. It never invents nodes, storage, or roles.
func BuildTopology(req Requirements, vms []VM) Topology {
	topo := Topology{
		ClusterName: req.ClusterName,
		Nodes:       append([]stageagent.TargetDesignHyperVNode(nil), req.Nodes...),
		Storage:     req.Storage,
		Networks:    append([]stageagent.TargetDesignHyperVNetwork(nil), req.Networks...),
		Switches:    append([]stageagent.TargetDesignHyperVSwitch(nil), req.Switches...),
		VMs:         append([]VM(nil), vms...),
		NICSwitch:   map[string]string{},
		Gaps:        []Gap{},
		Missing:     MissingRequirements(req),
	}
	arch := strings.ToUpper(strings.TrimSpace(req.Storage.Architecture))
	switch arch {
	case StorageCSV, StorageS2D, StorageOther:
		topo.Storage.Architecture = arch
	case "", StorageUnspecified:
		topo.Storage.Architecture = StorageUnspecified
	default:
		topo.Gaps = append(topo.Gaps, Gap{
			GapID: "storage:architecture", Severity: SeverityBlocker, Code: "storage_architecture_unsupported",
			Message: "Storage architecture must be CSV, S2D, or OTHER",
		})
	}
	switches := map[string]stageagent.TargetDesignHyperVSwitch{}
	for _, sw := range req.Switches {
		switches[sw.ID] = sw
	}
	explicit := map[string]string{}
	for _, m := range req.NICMappings {
		explicit[m.ResourceID+"/"+m.NICID] = m.SwitchID
	}
	workloadSwitches := []stageagent.TargetDesignHyperVSwitch{}
	for _, sw := range req.Switches {
		workloadSwitches = append(workloadSwitches, sw)
	}
	for _, vm := range vms {
		if vm.VCPUs <= 0 || vm.MemoryMiB <= 0 {
			topo.Gaps = append(topo.Gaps, Gap{
				GapID: vm.ResourceID + ":shape", ResourceID: vm.ResourceID, Severity: SeverityBlocker,
				Code: "vm_shape_missing", Message: "Approved Hyper-V mapping is missing vCPU or memory",
			})
		}
		if vm.BootDiskID == "" {
			topo.Gaps = append(topo.Gaps, Gap{
				GapID: vm.ResourceID + ":boot_disk", ResourceID: vm.ResourceID, Severity: SeverityBlocker,
				Code: "boot_disk_missing", Message: "Boot disk identity must come from the approved mapping",
			})
		}
		for _, nic := range vm.NICs {
			key := vm.ResourceID + "/" + nic.ID
			if sid, ok := explicit[key]; ok {
				if _, exists := switches[sid]; !exists {
					topo.Gaps = append(topo.Gaps, Gap{
						GapID: key + ":switch", ResourceID: vm.ResourceID, Severity: SeverityBlocker,
						Code: "nic_switch_unknown", Message: "NIC mapping references an unknown virtual switch",
					})
					continue
				}
				topo.NICSwitch[key] = sid
				continue
			}
			if sid := matchSwitch(nic, req.Switches); sid != "" {
				topo.NICSwitch[key] = sid
				continue
			}
			if len(workloadSwitches) == 1 {
				topo.NICSwitch[key] = workloadSwitches[0].ID
				continue
			}
			topo.Gaps = append(topo.Gaps, Gap{
				GapID: key + ":unmapped", ResourceID: vm.ResourceID, Severity: SeverityBlocker,
				Code: "nic_unmapped", Message: "NIC could not be mapped to a virtual switch",
			})
		}
	}
	return topo
}

func matchSwitch(nic NIC, switches []stageagent.TargetDesignHyperVSwitch) string {
	if nic.VLANID != nil {
		matched := ""
		for _, sw := range switches {
			if sw.VLANID != nil && *sw.VLANID == *nic.VLANID {
				if matched != "" {
					return ""
				}
				matched = sw.ID
			}
		}
		if matched != "" {
			return matched
		}
	}
	want := strings.ToLower(strings.TrimSpace(nic.SwitchRequirement))
	if want == "" {
		return ""
	}
	for _, sw := range switches {
		if strings.EqualFold(sw.Name, nic.SwitchRequirement) || strings.EqualFold(sw.ID, nic.SwitchRequirement) {
			return sw.ID
		}
	}
	return ""
}

// VMsFromMapping converts approved profile-mapping rows into placement VMs.
func VMsFromMapping(rows []stageagent.ProfileMappingRow) []VM {
	out := []VM{}
	for _, m := range rows {
		if m.HyperVTarget == nil {
			continue
		}
		t := m.HyperVTarget
		vm := VM{
			ResourceID: m.Resource.ID, Name: m.Resource.Name, ProfileID: t.ProfileID,
			Generation: t.Generation, VCPUs: t.VCPUs, MemoryMiB: t.MemoryMiB, BootDiskID: t.BootDiskID,
		}
		for _, d := range t.Disks {
			if d.CapacityGB != nil {
				vm.DiskGB += *d.CapacityGB
			}
		}
		for _, n := range t.NICs {
			vm.NICs = append(vm.NICs, NIC{
				ID: n.SourceNICID, VLANID: n.VLANID, SwitchRequirement: n.SwitchRequirement, Addresses: append([]string(nil), n.Addresses...),
			})
		}
		out = append(out, vm)
	}
	return out
}

// RequirementsFromInput copies the stage Hyper-V requirements block.
func RequirementsFromInput(in *stageagent.TargetDesignHyperVRequirements) Requirements {
	if in == nil {
		return Requirements{}
	}
	return Requirements{
		ClusterName: in.ClusterName, Nodes: append([]stageagent.TargetDesignHyperVNode(nil), in.Nodes...),
		Storage: in.Storage, Networks: append([]stageagent.TargetDesignHyperVNetwork(nil), in.Networks...),
		Switches:       append([]stageagent.TargetDesignHyperVSwitch(nil), in.Switches...),
		NICMappings:    append([]stageagent.TargetDesignHyperVNICMapping(nil), in.NICMappings...),
		SizingPolicyID: in.SizingPolicyID, AcknowledgedGapIDs: append([]string(nil), in.AcknowledgedGapIDs...),
	}
}
