package hyperv

import "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"

// VM is one approved Hyper-V mapping target used for cluster placement.
type VM struct {
	ResourceID string  `json:"resource_id"`
	Name       string  `json:"name,omitempty"`
	ProfileID  string  `json:"profile_id,omitempty"`
	Generation int     `json:"generation,omitempty"`
	VCPUs      int     `json:"vcpus"`
	MemoryMiB  int     `json:"memory_mib"`
	DiskGB     float64 `json:"disk_gb"`
	BootDiskID string  `json:"boot_disk_id,omitempty"`
	NICs       []NIC   `json:"nics,omitempty"`
}

// NIC is one mapped Hyper-V adapter.
type NIC struct {
	ID                string   `json:"id"`
	VLANID            *int     `json:"vlan_id,omitempty"`
	SwitchRequirement string   `json:"switch_requirement,omitempty"`
	Addresses         []string `json:"addresses,omitempty"`
}

// Requirements is the operator cluster request.
type Requirements struct {
	ClusterName        string                                    `json:"cluster_name"`
	Nodes              []stageagent.TargetDesignHyperVNode       `json:"nodes"`
	Storage            stageagent.TargetDesignHyperVStorage      `json:"storage"`
	Networks           []stageagent.TargetDesignHyperVNetwork    `json:"networks"`
	Switches           []stageagent.TargetDesignHyperVSwitch     `json:"switches"`
	NICMappings        []stageagent.TargetDesignHyperVNICMapping `json:"nic_mappings,omitempty"`
	SizingPolicyID     string                                    `json:"sizing_policy_id,omitempty"`
	AcknowledgedGapIDs []string                                  `json:"acknowledged_gap_ids,omitempty"`
}

// Gap is a flagged design gap.
type Gap struct {
	GapID      string `json:"gap_id"`
	ResourceID string `json:"resource_id,omitempty"`
	Severity   string `json:"severity"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

// Topology is the cluster model built from mapping targets and requirements.
type Topology struct {
	ClusterName string                                 `json:"cluster_name"`
	Nodes       []stageagent.TargetDesignHyperVNode    `json:"nodes"`
	Storage     stageagent.TargetDesignHyperVStorage   `json:"storage"`
	Networks    []stageagent.TargetDesignHyperVNetwork `json:"networks"`
	Switches    []stageagent.TargetDesignHyperVSwitch  `json:"switches"`
	VMs         []VM                                   `json:"vms"`
	NICSwitch   map[string]string                      `json:"nic_switch"`
	Gaps        []Gap                                  `json:"gaps"`
	Missing     []string                               `json:"missing"`
}

// Placement assigns one VM to one node.
type Placement struct {
	ResourceID string   `json:"resource_id"`
	NodeID     string   `json:"node_id"`
	VCPUs      int      `json:"vcpus"`
	MemoryMiB  int      `json:"memory_mib"`
	DiskGB     float64  `json:"disk_gb"`
	Switches   []string `json:"switches,omitempty"`
}

// SizingEvidence is deterministic capacity evidence.
type SizingEvidence struct {
	PolicyID              string  `json:"policy_id"`
	PolicyVersion         string  `json:"policy_version"`
	PolicyHash            string  `json:"policy_hash"`
	RequiredVCPUs         int     `json:"required_vcpus"`
	RequiredMemoryMiB     int     `json:"required_memory_mib"`
	RequiredStorageGB     float64 `json:"required_storage_gb"`
	AvailableVCPUs        int     `json:"available_vcpus"`
	AvailableMemoryMiB    int     `json:"available_memory_mib"`
	AvailableStorageGB    float64 `json:"available_storage_gb"`
	CPUHeadroomPercent    int     `json:"cpu_headroom_percent"`
	MemoryHeadroomPercent int     `json:"memory_headroom_percent"`
	Fits                  bool    `json:"fits"`
}

// FailoverReport records node-failure placement checks.
type FailoverReport struct {
	Tolerance   int      `json:"tolerance"`
	Passed      bool     `json:"passed"`
	FailedNodes []string `json:"failed_nodes,omitempty"`
	UnplacedVMs []string `json:"unplaced_vms,omitempty"`
	Evidence    []string `json:"evidence,omitempty"`
}

// Alternative is one cluster design option.
type Alternative struct {
	ID                  string         `json:"id"`
	Name                string         `json:"name"`
	StorageArchitecture string         `json:"storage_architecture"`
	Placement           []Placement    `json:"placement"`
	Sizing              SizingEvidence `json:"sizing"`
	Failover            FailoverReport `json:"failover"`
	Gaps                []Gap          `json:"gaps,omitempty"`
	Constraints         []string       `json:"constraints,omitempty"`
	Risks               []string       `json:"risks,omitempty"`
	Rationale           string         `json:"rationale,omitempty"`
	Recommended         bool           `json:"recommended"`
	Diagram             string         `json:"diagram,omitempty"`
	Drawio              string         `json:"drawio,omitempty"`
}

// Result is the Hyper-V Target Design generation result.
type Result struct {
	Status            string        `json:"status"`
	Policy            Policy        `json:"policy"`
	Topology          Topology      `json:"topology"`
	Alternatives      []Alternative `json:"alternatives"`
	RecommendedOption string        `json:"recommended_option"`
	Gaps              []Gap         `json:"gaps,omitempty"`
	Warnings          []string      `json:"warnings,omitempty"`
	Blockers          []string      `json:"blockers,omitempty"`
}
