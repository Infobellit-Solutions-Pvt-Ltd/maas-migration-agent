// Package vmware builds an editable VMware source topology from canonical inventory.
package vmware

import (
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

const Platform = "vmware"

// Kinds of VMware topology resources.
const (
	KindVCenter    = "vcenter"
	KindDatacenter = "datacenter"
	KindCluster    = "cluster"
	KindHost       = "host"
	KindVM         = "vm"
	KindDisk       = "disk"
	KindDatastore  = "datastore"
	KindSwitch     = "switch"
	KindNetwork    = "network"
	KindNIC        = "nic"
)

// Relationship kinds added for VMware switch wiring.
const (
	RelPortGroupOnSwitch = "PORT_GROUP_ON_SWITCH"
	RelHostUsesSwitch    = "HOST_USES_SWITCH"
	RelVMHasDisk         = "VM_HAS_DISK"
	RelDiskOnDatastore   = "DISK_ON_DATASTORE"
	RelVMHasNIC          = "VM_HAS_NIC"
	RelClusterInDC       = "CLUSTER_IN_DATACENTER"
	RelDCInVCenter       = "DATACENTER_IN_VCENTER"
)

// Entity is one VMware source-design object with the details reviewers edit.
type Entity struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Origin    string `json:"origin,omitempty"`
	Notes     string `json:"notes,omitempty"`
	CPU       *int   `json:"cpu,omitempty"`
	MemoryMiB *int   `json:"memory_mib,omitempty"`
	GuestOS   string `json:"guest_os,omitempty"`
	Firmware  string `json:"firmware,omitempty"`
	// BootDiskSource is "operator" when a boot disk was corrected by overlay.
	BootDiskSource string           `json:"boot_disk_source,omitempty"`
	PowerState     string           `json:"power_state,omitempty"`
	Datacenter     string           `json:"datacenter,omitempty"`
	Cluster        string           `json:"cluster,omitempty"`
	Host           string           `json:"host,omitempty"`
	VLANID         *int             `json:"vlan_id,omitempty"`
	CapacityGB     *float64         `json:"capacity_gb,omitempty"`
	SwitchType     string           `json:"switch_type,omitempty"`
	Network        string           `json:"network,omitempty"`
	ParentVM       string           `json:"parent_vm,omitempty"`
	Datastore      string           `json:"datastore,omitempty"`
	Disks          []inventory.Disk `json:"disks,omitempty"`
	NICs           []inventory.NIC  `json:"nics,omitempty"`
	Aliases        []string         `json:"aliases,omitempty"`

	Template           bool   `json:"template,omitempty"`
	GuestID            string `json:"guest_id,omitempty"`
	Architecture       string `json:"architecture,omitempty"`
	SecureBoot         *bool  `json:"secure_boot,omitempty"`
	SecureBootKnown    bool   `json:"secure_boot_known,omitempty"`
	HardwareVersion    string `json:"hardware_version,omitempty"`
	ToolsStatus        string `json:"tools_status,omitempty"`
	ToolsRunningStatus string `json:"tools_running_status,omitempty"`
	SnapshotCount      *int   `json:"snapshot_count,omitempty"`
	PassthroughDevices *int   `json:"passthrough_devices,omitempty"`
	CoresPerSocket     *int   `json:"cores_per_socket,omitempty"`
	// VMwareFactsKnown is set when VMware compatibility facts were carried
	// from the VMware inventory extension.
	VMwareFactsKnown bool `json:"vmware_facts_known,omitempty"`
}

// Relationship is a typed VMware edge. Endpoints are resource keys (kind:id).
type Relationship struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	Origin string `json:"origin,omitempty"`
}

// Finding is a topology or overlay observation.
type Finding struct {
	Code        string `json:"code"`
	Severity    string `json:"severity,omitempty"`
	ResourceKey string `json:"resource_key,omitempty"`
	Message     string `json:"message"`
}

// ValidationResult is the output of relationship validation.
type ValidationResult struct {
	Valid    bool      `json:"valid"`
	Findings []Finding `json:"findings"`
	Checked  int       `json:"checked_relationships"`
}

// OverlayApplied records one VMware overlay change.
type OverlayApplied struct {
	ResourceKey    string   `json:"resource_key"`
	Field          string   `json:"field,omitempty"`
	BeforeHash     string   `json:"before_hash,omitempty"`
	AfterHash      string   `json:"after_hash,omitempty"`
	Reason         string   `json:"reason"`
	Origin         string   `json:"origin"`
	Action         string   `json:"action"`
	Kind           string   `json:"kind,omitempty"`
	DependencyKeys []string `json:"dependency_keys,omitempty"`
}

// OverlayResult is the cloned inventory after VMware overlay changes.
type OverlayResult struct {
	Inventory      inventory.CanonicalInventory `json:"inventory"`
	OverlayApplied []OverlayApplied             `json:"overlay_applied"`
	OverlayHash    string                       `json:"overlay_hash"`
	Blockers       []stageagent.Blocker         `json:"blockers"`
	Findings       []Finding                    `json:"findings"`
	DependencyKeys []string                     `json:"dependency_keys"`
}

// Topology is the VMware source topology.
type Topology struct {
	Platform        string             `json:"platform"`
	SourceKind      string             `json:"source_kind,omitempty"`
	VCenter         string             `json:"vcenter,omitempty"`
	Entities        []Entity           `json:"entities"`
	Resources       []classic.Resource `json:"resources"`
	Categories      []classic.Category `json:"categories"`
	Relationships   []Relationship     `json:"relationships"`
	Findings        []Finding          `json:"findings"`
	SelectedVMIDs   []string           `json:"selected_vm_ids,omitempty"`
	Validation      ValidationResult   `json:"relationship_validation"`
	DependencyKeys  []string           `json:"dependency_keys,omitempty"`
	DiagramCoverage []string           `json:"diagram_coverage,omitempty"`
}
