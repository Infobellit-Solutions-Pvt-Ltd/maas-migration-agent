// Package rvtools reads an RVTools export (.xlsx) into one inventory: the
// VMs with their disks, partitions, adapters and snapshots, and the hosts,
// clusters, datastores and networks they run on. Columns are found by their
// header name (with the names older RVTools versions used), never by
// position, and a missing or empty sheet is reported rather than fatal.
package rvtools

import "time"

// Inventory is one imported RVTools export.
type Inventory struct {
	File       string      `json:"file"`
	ImportedAt time.Time   `json:"importedAt"`
	Export     ExportInfo  `json:"export"`
	Sources    []Source    `json:"sources"`
	VMs        []VM        `json:"vms"`
	Hosts      []Host      `json:"hosts"`
	Clusters   []Cluster   `json:"clusters"`
	Datastores []Datastore `json:"datastores"`
	PortGroups []PortGroup `json:"portGroups"`
	Switches   []Switch    `json:"switches"`
	HostNICs   []HostNIC   `json:"hostNics"`
	VMKernels  []VMKernel  `json:"vmkernels"`
	Health     []Health    `json:"health"`
	Sheets     []SheetInfo `json:"sheets"`
	// Warnings are problems reading the file: missing sheets or columns,
	// values that could not be read.
	Warnings []string `json:"warnings"`
}

// ExportInfo comes from the vMetaData sheet.
type ExportInfo struct {
	RVToolsVersion string     `json:"rvtoolsVersion,omitempty"`
	CreatedAt      *time.Time `json:"createdAt,omitempty"`
	Server         string     `json:"server,omitempty"`
}

// Source is one vCenter or ESXi host the export read (vSource).
type Source struct {
	Server      string `json:"server"`
	Name        string `json:"name,omitempty"`
	FullName    string `json:"fullName,omitempty"`
	APIType     string `json:"apiType,omitempty"`
	Version     string `json:"version,omitempty"`
	Build       string `json:"build,omitempty"`
	ProductLine string `json:"productLine,omitempty"`
	// UUID is the vCenter/ESXi instance UUID ("VI SDK UUID").
	UUID string `json:"uuid,omitempty"`
}

// SheetInfo says what the import found in one sheet.
type SheetInfo struct {
	Name           string   `json:"name"`
	Found          bool     `json:"found"`
	Rows           int      `json:"rows"`
	Used           bool     `json:"used"`
	MissingColumns []string `json:"missingColumns,omitempty"`
}

type VM struct {
	// Key identifies the VM across sheets: VM ID within its vCenter.
	Key             string `json:"key"`
	Name            string `json:"name"`
	VMID            string `json:"vmId,omitempty"`
	UUID            string `json:"uuid,omitempty"`
	Server          string `json:"server,omitempty"`
	PowerState      string `json:"powerState"`
	Template        bool   `json:"template"`
	SRMPlaceholder  bool   `json:"srmPlaceholder"`
	ConfigStatus    string `json:"configStatus,omitempty"`
	ConnectionState string `json:"connectionState,omitempty"`
	GuestState      string `json:"guestState,omitempty"`
	DNSName         string `json:"dnsName,omitempty"`
	PrimaryIP       string `json:"primaryIp,omitempty"`
	OS              string `json:"os,omitempty"`
	OSFromTools     string `json:"osFromTools,omitempty"`
	// GuestDetail is VMware Tools' detailed guest data, e.g.
	// "architecture='X86' bitness='64' ..." (vSphere 7 and later).
	GuestDetail         string      `json:"guestDetail,omitempty"`
	CPUs                int         `json:"cpus"`
	Sockets             int         `json:"sockets,omitempty"`
	CoresPerSocket      int         `json:"coresPerSocket,omitempty"`
	CPUHotAdd           bool        `json:"cpuHotAdd"`
	MemoryGB            float64     `json:"memoryGb"`
	MemoryConsumedGB    float64     `json:"memoryConsumedGb"`
	MemoryActiveGB      float64     `json:"memoryActiveGb"`
	MemoryHotAdd        bool        `json:"memoryHotAdd"`
	NICCount            int         `json:"nicCount"`
	DiskCount           int         `json:"diskCount"`
	DiskCapacityGB      float64     `json:"diskCapacityGb"`
	ProvisionedGB       float64     `json:"provisionedGb"`
	InUseGB             float64     `json:"inUseGb"`
	Firmware            string      `json:"firmware,omitempty"`
	SecureBoot          bool        `json:"secureBoot"`
	SecureBootKnown     bool        `json:"secureBootKnown,omitempty"`
	SnapshotsKnown      bool        `json:"snapshotsKnown,omitempty"`
	HWVersion           int         `json:"hwVersion,omitempty"`
	CBT                 bool        `json:"cbt"`
	ConsolidationNeeded bool        `json:"consolidationNeeded"`
	Networks            []string    `json:"networks"`
	Datacenter          string      `json:"datacenter,omitempty"`
	Cluster             string      `json:"cluster,omitempty"`
	Host                string      `json:"host,omitempty"`
	ResourcePool        string      `json:"resourcePool,omitempty"`
	Folder              string      `json:"folder,omitempty"`
	Path                string      `json:"path,omitempty"`
	Annotation          string      `json:"annotation,omitempty"`
	CreatedAt           *time.Time  `json:"createdAt,omitempty"`
	Tools               *Tools      `json:"tools,omitempty"`
	Disks               []Disk      `json:"disks"`
	Partitions          []Partition `json:"partitions"`
	NICs                []NIC       `json:"nics"`
	Snapshots           []Snapshot  `json:"snapshots"`
	CDs                 []CDDrive   `json:"cds"`
}

type Tools struct {
	Status          string `json:"status,omitempty"` // toolsOk | toolsOld | toolsNotRunning | toolsNotInstalled
	Version         string `json:"version,omitempty"`
	RequiredVersion string `json:"requiredVersion,omitempty"`
	Upgradeable     bool   `json:"upgradeable"`
	UpgradePolicy   string `json:"upgradePolicy,omitempty"`
}

type Disk struct {
	Label      string  `json:"label"`
	Key        string  `json:"key,omitempty"`
	CapacityGB float64 `json:"capacityGb"`
	Thin       bool    `json:"thin"`
	EagerZero  bool    `json:"eagerZero"`
	Mode       string  `json:"mode,omitempty"`
	Sharing    string  `json:"sharing,omitempty"`
	RDM        bool    `json:"rdm"`
	RDMMode    string  `json:"rdmMode,omitempty"`
	Controller string  `json:"controller,omitempty"`
	// ControllerLabel names the controller with its bus, e.g. "SCSI controller 0".
	ControllerLabel string `json:"controllerLabel,omitempty"`
	Unit            string `json:"unit,omitempty"`
	// GuestPaths is what RVTools maps onto the disk inside the guest
	// (e.g. "/, /boot") when VMware Tools reports it.
	GuestPaths string `json:"guestPaths,omitempty"`
	Datastore  string `json:"datastore,omitempty"`
	File       string `json:"file,omitempty"`
}

// Shared reports a multi-writer disk, as guest clusters use.
func (d Disk) Shared() bool { return d.Sharing != "" && d.Sharing != "sharingNone" }

type Partition struct {
	Path        string  `json:"path"`
	CapacityGB  float64 `json:"capacityGb"`
	ConsumedGB  float64 `json:"consumedGb"`
	FreeGB      float64 `json:"freeGb"`
	FreePercent float64 `json:"freePercent"`
}

type NIC struct {
	Label           string   `json:"label"`
	Adapter         string   `json:"adapter,omitempty"`
	Network         string   `json:"network,omitempty"`
	Switch          string   `json:"switch,omitempty"`
	Connected       bool     `json:"connected"`
	StartsConnected bool     `json:"startsConnected"`
	MAC             string   `json:"mac,omitempty"`
	MACType         string   `json:"macType,omitempty"`
	IPv4            []string `json:"ipv4"`
	IPv6            []string `json:"ipv6"`
}

type Snapshot struct {
	Name        string     `json:"name"`
	Description string     `json:"description,omitempty"`
	CreatedAt   *time.Time `json:"createdAt,omitempty"`
	SizeGB      float64    `json:"sizeGb"`
	Quiesced    bool       `json:"quiesced"`
	State       string     `json:"state,omitempty"`
}

type CDDrive struct {
	Device    string `json:"device"`
	Connected bool   `json:"connected"`
	Type      string `json:"type,omitempty"`
}

type Host struct {
	Name               string     `json:"name"`
	Server             string     `json:"server,omitempty"`
	Datacenter         string     `json:"datacenter,omitempty"`
	Cluster            string     `json:"cluster,omitempty"`
	ConfigStatus       string     `json:"configStatus,omitempty"`
	MaintenanceMode    bool       `json:"maintenanceMode"`
	Vendor             string     `json:"vendor,omitempty"`
	Model              string     `json:"model,omitempty"`
	SerialNumber       string     `json:"serialNumber,omitempty"`
	BIOS               string     `json:"bios,omitempty"`
	CPUModel           string     `json:"cpuModel,omitempty"`
	CPUSpeedMHz        int        `json:"cpuSpeedMhz"`
	Sockets            int        `json:"sockets"`
	CoresPerSocket     int        `json:"coresPerSocket"`
	Cores              int        `json:"cores"`
	HyperThreading     bool       `json:"hyperThreading"`
	CPUUsagePercent    float64    `json:"cpuUsagePercent"`
	MemoryGB           float64    `json:"memoryGb"`
	MemoryUsagePercent float64    `json:"memoryUsagePercent"`
	NICs               int        `json:"nics"`
	HBAs               int        `json:"hbas"`
	VMsTotal           int        `json:"vmsTotal"`
	VMsPoweredOn       int        `json:"vmsPoweredOn"`
	VCPUs              int        `json:"vcpus"`
	VCPUsPerCore       float64    `json:"vcpusPerCore"`
	VRAMGB             float64    `json:"vramGb"`
	ESXVersion         string     `json:"esxVersion,omitempty"`
	BootTime           *time.Time `json:"bootTime,omitempty"`
	NTPServers         string     `json:"ntpServers,omitempty"`
	DNSServers         string     `json:"dnsServers,omitempty"`
	CertificateExpiry  *time.Time `json:"certificateExpiry,omitempty"`
}

type Cluster struct {
	Name             string  `json:"name"`
	Server           string  `json:"server,omitempty"`
	Status           string  `json:"status,omitempty"`
	Hosts            int     `json:"hosts"`
	EffectiveHosts   int     `json:"effectiveHosts"`
	CPUMHz           int     `json:"cpuMhz"`
	Cores            int     `json:"cores"`
	Threads          int     `json:"threads"`
	MemoryGB         float64 `json:"memoryGb"`
	HAEnabled        bool    `json:"haEnabled"`
	AdmissionControl bool    `json:"admissionControl"`
	FailoverLevel    int     `json:"failoverLevel"`
	DRSEnabled       bool    `json:"drsEnabled"`
	DRSBehavior      string  `json:"drsBehavior,omitempty"`
	VMotions         int     `json:"vmotions"`
}

type Datastore struct {
	Name          string  `json:"name"`
	Server        string  `json:"server,omitempty"`
	Type          string  `json:"type,omitempty"`
	Accessible    bool    `json:"accessible"`
	ConfigStatus  string  `json:"configStatus,omitempty"`
	CapacityGB    float64 `json:"capacityGb"`
	ProvisionedGB float64 `json:"provisionedGb"`
	InUseGB       float64 `json:"inUseGb"`
	FreeGB        float64 `json:"freeGb"`
	FreePercent   float64 `json:"freePercent"`
	// VMsTotal counts the VMs with files (configuration, disks, swap) on the
	// datastore; a VM spread over two datastores counts on both, so these
	// must not be summed across datastores. VMsPoweredOn is those running.
	VMsTotal     int    `json:"vmsTotal"`
	VMsPoweredOn int    `json:"vmsPoweredOn"`
	Hosts        int    `json:"hosts"`
	Cluster      string `json:"cluster,omitempty"`
	Version      string `json:"version,omitempty"`
	Address      string `json:"address,omitempty"`
	URL          string `json:"url,omitempty"`
}

// PortGroup is a standard (per host) or distributed port group.
type PortGroup struct {
	Name        string `json:"name"`
	Server      string `json:"server,omitempty"`
	Switch      string `json:"switch,omitempty"`
	Host        string `json:"host,omitempty"`
	VLAN        string `json:"vlan,omitempty"`
	Distributed bool   `json:"distributed"`
	VMs         int    `json:"vms"`
}

type Switch struct {
	Name        string `json:"name"`
	Server      string `json:"server,omitempty"`
	Host        string `json:"host,omitempty"`
	Distributed bool   `json:"distributed"`
	Ports       int    `json:"ports"`
	MTU         int    `json:"mtu,omitempty"`
	Version     string `json:"version,omitempty"`
}

type HostNIC struct {
	Host      string `json:"host"`
	Device    string `json:"device"`
	Driver    string `json:"driver,omitempty"`
	SpeedMbps int    `json:"speedMbps"`
	MAC       string `json:"mac,omitempty"`
	Switch    string `json:"switch,omitempty"`
}

type VMKernel struct {
	Host      string `json:"host"`
	Device    string `json:"device"`
	PortGroup string `json:"portGroup,omitempty"`
	IP        string `json:"ip,omitempty"`
	Netmask   string `json:"netmask,omitempty"`
	Gateway   string `json:"gateway,omitempty"`
	MTU       int    `json:"mtu,omitempty"`
	MAC       string `json:"mac,omitempty"`
}

// Health is one message from RVTools' own vHealth check.
type Health struct {
	Object  string `json:"object"`
	Message string `json:"message"`
	Type    string `json:"type,omitempty"`
}
