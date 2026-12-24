// Package vmware discovers an on-premises VMware vSphere estate (vCenter or a
// standalone ESXi host) through the vSphere API and converts it into the
// SoftLayer-shaped raw inventory the rest of the pipeline consumes. Every
// converted VM carries sourcePlatform "vmware" plus a "vmware" facts block,
// so later stages can apply on-prem rules without a second inventory schema.
//
// Nothing is installed on the hosts or VMs: the collector only reads
// properties through a read-only vSphere session.
package vmware

// SourcePlatform marks converted VMs as coming from VMware.
const SourcePlatform = "vmware"

// Inventory is one vSphere discovery result.
type Inventory struct {
	About       About       `json:"about"`
	Datacenters []string    `json:"datacenters"`
	Clusters    []Cluster   `json:"clusters"`
	Hosts       []Host      `json:"hosts"`
	Datastores  []Datastore `json:"datastores"`
	Networks    []Network   `json:"networks"`
	VMs         []VM        `json:"vms"`
	// Warnings are non-fatal problems such as an inaccessible VM.
	Warnings []string `json:"warnings,omitempty"`
	// Method is how the inventory was obtained: MethodVSphereAPI or MethodRVTools.
	Method string `json:"method,omitempty"`
	// Partial is set when part of the inventory could not be read.
	Partial bool `json:"partial,omitempty"`
}

// Ways an inventory is obtained.
const (
	MethodVSphereAPI = "vsphere_api"
	MethodRVTools    = "rvtools_export"
)

// About identifies the vSphere endpoint.
type About struct {
	Name         string `json:"name"`
	FullName     string `json:"fullName,omitempty"`
	Version      string `json:"version,omitempty"`
	Build        string `json:"build,omitempty"`
	APIType      string `json:"apiType,omitempty"` // VirtualCenter | HostAgent
	InstanceUUID string `json:"instanceUuid,omitempty"`
}

// IsVCenter reports whether the endpoint is vCenter rather than ESXi.
func (a About) IsVCenter() bool { return a.APIType == "VirtualCenter" }

type Cluster struct {
	Name       string `json:"name"`
	Datacenter string `json:"datacenter"`
	HAEnabled  bool   `json:"haEnabled"`
	DRSEnabled bool   `json:"drsEnabled"`
	HostCount  int    `json:"hostCount"`
}

type Host struct {
	Name            string `json:"name"`
	Datacenter      string `json:"datacenter"`
	Cluster         string `json:"cluster,omitempty"`
	Vendor          string `json:"vendor,omitempty"`
	Model           string `json:"model,omitempty"`
	CPUModel        string `json:"cpuModel,omitempty"`
	CPUSockets      int    `json:"cpuSockets"`
	CPUCores        int    `json:"cpuCores"`
	CPUThreads      int    `json:"cpuThreads"`
	CPUMhz          int    `json:"cpuMhz"`
	MemoryMB        int    `json:"memoryMb"`
	Version         string `json:"version,omitempty"`
	Build           string `json:"build,omitempty"`
	ConnectionState string `json:"connectionState,omitempty"`
	PowerState      string `json:"powerState,omitempty"`
	MaintenanceMode bool   `json:"maintenanceMode"`
	LockdownMode    string `json:"lockdownMode,omitempty"`
	VMCount         int    `json:"vmCount"`
	// Network is the host's own networking.
	Network *HostNetwork `json:"network,omitempty"`
	// VLAN is the host's VLAN as far as ESXi shows it; nil when unknown.
	VLAN *HostVLAN `json:"vlan,omitempty"`
}

// Sources of a host's VLAN.
const (
	HostVLANSourceManagement = "esxi_management_port_group"
	HostVLANSourceCDP        = "cdp"
	HostVLANSourceLLDP       = "lldp"
	HostVLANSourceIBMClassic = "ibm_classic"
)

// HostVLAN is the VLAN an ESXi host is on. VMs on the host are given this
// VLAN unless their port group tags its own. PublicVLAN is set only when the
// host also has a public network (IBM Classic).
type HostVLAN struct {
	VLAN       int    `json:"vlan"`
	PublicVLAN int    `json:"publicVlan,omitempty"`
	Source     string `json:"source"`
	Detail     string `json:"detail"`
}

// HostNetwork is how one ESXi host is wired: physical uplinks (vmnics),
// virtual switches, port groups, and VMkernel ports.
type HostNetwork struct {
	Uplinks    []Uplink        `json:"uplinks,omitempty"`
	VSwitches  []VSwitch       `json:"vSwitches,omitempty"`
	PortGroups []HostPortGroup `json:"portGroups,omitempty"`
	VMKernel   []VMKernelNIC   `json:"vmkernelNics,omitempty"`
	// SwitchInfoError says why CDP/LLDP neighbour data could not be read.
	SwitchInfoError string `json:"switchInfoError,omitempty"`
}

// Uplink is a physical NIC (vmnic) and what is known about the switch port
// it is cabled to.
type Uplink struct {
	Device    string `json:"device"`
	MAC       string `json:"mac,omitempty"`
	SpeedMbps int    `json:"speedMbps,omitempty"`
	PCI       string `json:"pci,omitempty"`
	Driver    string `json:"driver,omitempty"`
	// SwitchPorts holds what the switch announced (CDP and/or LLDP).
	SwitchPorts []SwitchPort `json:"switchPorts,omitempty"`
}

// SwitchPort is what the physical switch announced about the port an uplink
// is cabled to. NativeVLAN is the port's untagged VLAN: CDP always carries
// it; LLDP only when the switch sends the IEEE 802.1 Port VLAN ID.
type SwitchPort struct {
	Source     string            `json:"source"` // cdp | lldp
	Switch     string            `json:"switch,omitempty"`
	Port       string            `json:"port,omitempty"`
	NativeVLAN int               `json:"nativeVlan,omitempty"`
	Address    string            `json:"address,omitempty"`
	Platform   string            `json:"platform,omitempty"`
	Details    map[string]string `json:"details,omitempty"`
}

type VSwitch struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"` // standard | distributed
	UUID    string   `json:"uuid,omitempty"`
	Uplinks []string `json:"uplinks,omitempty"`
}

// HostPortGroup is a standard-switch port group as configured on one host,
// with the uplinks its effective teaming policy uses.
type HostPortGroup struct {
	Name           string   `json:"name"`
	VSwitch        string   `json:"vSwitch"`
	VLANID         int      `json:"vlanId"`
	ActiveUplinks  []string `json:"activeUplinks,omitempty"`
	StandbyUplinks []string `json:"standbyUplinks,omitempty"`
}

// VMKernelNIC is a host's own interface (management, vMotion, storage).
type VMKernelNIC struct {
	Device     string `json:"device"`
	PortGroup  string `json:"portGroup,omitempty"`
	VSwitch    string `json:"vSwitch,omitempty"`
	VLANID     int    `json:"vlanId"`
	IP         string `json:"ip,omitempty"`
	SubnetMask string `json:"subnetMask,omitempty"`
	MAC        string `json:"mac,omitempty"`
}

type Datastore struct {
	Name       string  `json:"name"`
	Datacenter string  `json:"datacenter"`
	Type       string  `json:"type,omitempty"`
	CapacityGB float64 `json:"capacityGb"`
	FreeGB     float64 `json:"freeGb"`
}

// Network is a standard, distributed, or opaque (NSX) port group. VLANID is 0
// when untagged or unknown. Trunk is set when the port group passes VLAN tags
// to the guest (standard VLAN 4095, or a distributed VLAN trunk).
type Network struct {
	Name        string `json:"name"`
	Key         string `json:"key"`
	Datacenter  string `json:"datacenter"`
	Type        string `json:"type"` // standard | distributed | opaque
	VLANID      int    `json:"vlanId"`
	Trunk       bool   `json:"trunk"`
	TrunkRanges string `json:"trunkRanges,omitempty"`
	PrivateVLAN bool   `json:"privateVlan,omitempty"`
	// VLANVariesByHost is set when a standard port group of this name has
	// different VLAN IDs on different hosts; VLANID is then 0.
	VLANVariesByHost bool `json:"vlanVariesByHost,omitempty"`
}

type VM struct {
	Key             string `json:"moref"`
	Name            string `json:"name"`
	InstanceUUID    string `json:"instanceUuid,omitempty"`
	BIOSUUID        string `json:"biosUuid,omitempty"`
	Datacenter      string `json:"datacenter,omitempty"`
	Cluster         string `json:"cluster,omitempty"`
	Host            string `json:"host,omitempty"`
	PowerState      string `json:"powerState,omitempty"` // poweredOn | poweredOff | suspended
	ConnectionState string `json:"connectionState,omitempty"`
	Template        bool   `json:"template"`
	NumCPU          int    `json:"numCpu"`
	CoresPerSocket  int    `json:"coresPerSocket,omitempty"`
	MemoryMB        int    `json:"memoryMb"`
	GuestID         string `json:"guestId,omitempty"`
	// Architecture (x86_64 | i386 | arm64) is set when there is no GuestID
	// to derive it from, as in an RVTools export.
	Architecture  string `json:"architecture,omitempty"`
	GuestFullName string `json:"guestFullName,omitempty"`
	GuestHostName string `json:"guestHostName,omitempty"`
	GuestIP       string `json:"guestIp,omitempty"`
	Firmware      string `json:"firmware,omitempty"` // bios | efi
	SecureBoot    bool   `json:"secureBoot"`
	// SecureBootKnown is set when the source reported the Secure Boot state.
	SecureBootKnown bool `json:"secureBootKnown,omitempty"`
	// SnapshotsKnown is set when snapshot state was observed.
	SnapshotsKnown bool `json:"snapshotsKnown,omitempty"`
	// PassthroughKnown is set when passthrough devices were observed.
	PassthroughKnown   bool     `json:"passthroughKnown,omitempty"`
	HardwareVersion    string   `json:"hardwareVersion,omitempty"`
	ToolsStatus        string   `json:"toolsStatus,omitempty"`
	ToolsRunningStatus string   `json:"toolsRunningStatus,omitempty"`
	ToolsVersion       string   `json:"toolsVersion,omitempty"`
	SnapshotCount      int      `json:"snapshotCount"`
	PassthroughDevices int      `json:"passthroughDevices"`
	Annotation         string   `json:"annotation,omitempty"`
	CommittedGB        float64  `json:"committedGb"`
	BootDiskKey        int      `json:"bootDiskKey,omitempty"`
	Disks              []Disk   `json:"disks"`
	NICs               []NIC    `json:"nics"`
	DNSServers         []string `json:"dnsServers,omitempty"`
	DefaultGateway     string   `json:"defaultGateway,omitempty"`
}

type Disk struct {
	Key              int     `json:"key"`
	Label            string  `json:"label"`
	CapacityGB       float64 `json:"capacityGb"`
	Datastore        string  `json:"datastore,omitempty"`
	FileName         string  `json:"fileName,omitempty"`
	ThinProvisioned  bool    `json:"thinProvisioned"`
	Mode             string  `json:"mode,omitempty"`    // persistent | independent_persistent | ...
	Sharing          string  `json:"sharing,omitempty"` // sharingNone | sharingMultiWriter
	RDM              bool    `json:"rdm"`
	RDMCompatibility string  `json:"rdmCompatibility,omitempty"` // physicalMode | virtualMode
	Controller       string  `json:"controller,omitempty"`       // scsi | sata | ide | nvme
	ControllerBus    int     `json:"controllerBus"`
	UnitNumber       int     `json:"unitNumber"`
}

type NIC struct {
	Key        int    `json:"key"`
	Label      string `json:"label"`
	MAC        string `json:"mac,omitempty"`
	Network    string `json:"network,omitempty"`
	NetworkKey string `json:"networkKey,omitempty"`
	// DVSwitchUUID is set for adapters on a distributed port group.
	DVSwitchUUID string `json:"dvsUuid,omitempty"`
	Opaque       bool   `json:"opaque,omitempty"`
	AdapterType  string `json:"adapterType,omitempty"` // vmxnet3 | e1000e | e1000 | ...
	Connected    bool   `json:"connected"`
	// Addresses are CIDR (10.1.2.3/24) when the guest reported a prefix,
	// otherwise a bare IP.
	Addresses []string `json:"addresses,omitempty"`
	// Path is the adapter's route to the physical network on its host.
	Path *NICPath `json:"path,omitempty"`
	// VLAN is the adapter's VLAN; see AssignVLAN.
	VLAN *VLANAssessment `json:"vlan,omitempty"`
}

// NICPath is the port group a VM adapter is on, as configured on its host.
type NICPath struct {
	Kind        string `json:"kind"` // standard | distributed | opaque
	Host        string `json:"host,omitempty"`
	PortGroup   string `json:"portGroup,omitempty"`
	VSwitch     string `json:"vSwitch,omitempty"`
	VLANID      int    `json:"vlanId"`
	Trunk       bool   `json:"trunk"`
	TrunkRanges string `json:"trunkRanges,omitempty"`
	PrivateVLAN bool   `json:"privateVlan,omitempty"`
}

// IsShared reports whether the disk is attached in multi-writer mode, which
// typically indicates guest clustering (MSCS, Oracle RAC).
func (d Disk) IsShared() bool {
	return d.Sharing != "" && d.Sharing != "sharingNone"
}
