// Package inventory defines the canonical inventory shared by Classic and
// VMware discovery, with typed platform extensions.
package inventory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/vmware"
)

const (
	SchemaVersion = "inventory.v2"

	PlatformVMware  = "vmware"
	PlatformClassic = "classic"

	SourceVCenter   = "VCENTER"
	SourceRVTools   = "RVTOOLS"
	SourceSoftLayer = "SOFTLAYER"
	SourceMixed     = "MIXED"

	Complete = "COMPLETE"
	Partial  = "PARTIAL"

	KindVM         = "vm"
	KindHost       = "host"
	KindCluster    = "cluster"
	KindDatacenter = "datacenter"
	KindDatastore  = "datastore"
	KindNetwork    = "network"
	KindSwitch     = "switch"

	RelVMOnHost        = "VM_ON_HOST"
	RelVMUsesDatastore = "VM_USES_DATASTORE"
	RelNICOnNetwork    = "NIC_ON_NETWORK"
	RelHostInCluster   = "HOST_IN_CLUSTER"
	RelVMInCluster     = "VM_IN_CLUSTER"

	SeverityWarning = "warning"
	SeverityBlocker = "blocker"
)

// CanonicalInventory is inventory.v2.
type CanonicalInventory struct {
	SchemaVersion string             `json:"schema_version"`
	Platform      string             `json:"platform"`
	SourceKind    string             `json:"source_kind"`
	CollectedAt   time.Time          `json:"collected_at"`
	Completeness  string             `json:"completeness"`
	Entities      []CanonicalEntity  `json:"entities"`
	Relationships []CanonicalRel     `json:"relationships"`
	Findings      []Finding          `json:"findings"`
	Provenance    ProvenanceBlock    `json:"provenance"`
	Extensions    PlatformExtensions `json:"extensions"`
}

// CanonicalEntity is one inventory object. Unknown numeric facts stay nil.
type CanonicalEntity struct {
	ID         string       `json:"id"`
	Kind       string       `json:"kind"`
	Name       string       `json:"name"`
	Aliases    []string     `json:"aliases,omitempty"`
	CPU        *int         `json:"cpu,omitempty"`
	MemoryMiB  *int         `json:"memory_mib,omitempty"`
	GuestOS    string       `json:"guest_os,omitempty"`
	PowerState string       `json:"power_state,omitempty"`
	Firmware   string       `json:"firmware,omitempty"`
	Template   bool         `json:"template,omitempty"`
	Datacenter string       `json:"datacenter,omitempty"`
	Cluster    string       `json:"cluster,omitempty"`
	Host       string       `json:"host,omitempty"`
	CapacityGB *float64     `json:"capacity_gb,omitempty"`
	FreeGB     *float64     `json:"free_gb,omitempty"`
	VLANID     *int         `json:"vlan_id,omitempty"`
	Disks      []Disk       `json:"disks,omitempty"`
	NICs       []NIC        `json:"nics,omitempty"`
	Tags       []string     `json:"tags,omitempty"`
	Provenance []Provenance `json:"provenance"`
	// VMware carries VM compatibility facts used by Hyper-V design stages.
	VMware *VMwareVMFacts `json:"vmware,omitempty"`
	// BootDiskSource is "operator" when a boot disk was corrected by overlay.
	BootDiskSource string `json:"boot_disk_source,omitempty"`
}

// VMwareVMFacts are VMware-only VM facts. Nil pointers mean unknown.
type VMwareVMFacts struct {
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
}

// Disk is a virtual disk attached to a VM.
type Disk struct {
	ID               string   `json:"id"`
	Label            string   `json:"label,omitempty"`
	CapacityGB       *float64 `json:"capacity_gb,omitempty"`
	Datastore        string   `json:"datastore,omitempty"`
	Controller       string   `json:"controller,omitempty"`
	ThinProvisioned  bool     `json:"thin_provisioned,omitempty"`
	Mode             string   `json:"mode,omitempty"`
	Sharing          string   `json:"sharing,omitempty"`
	RDM              bool     `json:"rdm,omitempty"`
	RDMCompatibility string   `json:"rdm_compatibility,omitempty"`
	Boot             bool     `json:"boot,omitempty"`
}

// NIC is a virtual adapter attached to a VM.
type NIC struct {
	ID          string   `json:"id"`
	Label       string   `json:"label,omitempty"`
	MAC         string   `json:"mac,omitempty"`
	Network     string   `json:"network,omitempty"`
	AdapterType string   `json:"adapter_type,omitempty"`
	Connected   bool     `json:"connected"`
	Addresses   []string `json:"addresses,omitempty"`
	VLANID      *int     `json:"vlan_id,omitempty"`
	Trunk       bool     `json:"trunk,omitempty"`
	PrivateVLAN bool     `json:"private_vlan,omitempty"`
	Opaque      bool     `json:"opaque,omitempty"`
}

// CanonicalRel is a typed edge between entities.
type CanonicalRel struct {
	Type string `json:"type"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Finding records a gap, duplicate, or conflict.
type Finding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	EntityID string `json:"entity_id,omitempty"`
	Message  string `json:"message"`
}

// Provenance says where a fact came from.
type Provenance struct {
	Source   string `json:"source"` // VCENTER | RVTOOLS
	Location string `json:"location,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// ProvenanceBlock describes the sources of the inventory as a whole.
type ProvenanceBlock struct {
	Sources []SourceProvenance `json:"sources"`
}

// SourceProvenance identifies one collection or workbook.
type SourceProvenance struct {
	SourceKind     string `json:"source_kind"`
	Reference      string `json:"reference,omitempty"`
	SHA256         string `json:"sha256,omitempty"`
	RVToolsVersion string `json:"rvtools_version,omitempty"`
	Endpoint       string `json:"endpoint,omitempty"`
}

// PlatformExtensions holds typed platform-specific data.
type PlatformExtensions struct {
	VMware *VMwareInventoryExtension `json:"vmware,omitempty"`
}

// VMwareInventoryExtension is the typed VMware view of the canonical inventory.
type VMwareInventoryExtension struct {
	SchemaVersion string             `json:"schema_version"`
	VCenter       vmware.About       `json:"vcenter"`
	Datacenters   []string           `json:"datacenters"`
	Clusters      []vmware.Cluster   `json:"clusters"`
	Hosts         []vmware.Host      `json:"hosts"`
	Datastores    []vmware.Datastore `json:"datastores"`
	Networks      []vmware.Network   `json:"networks"`
	Switches      []Switch           `json:"switches"`
	VMs           []vmware.VM        `json:"vms"`
	Method        string             `json:"method"`
}

// Switch is a standard or distributed virtual switch.
type Switch struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Host string `json:"host,omitempty"`
	UUID string `json:"uuid,omitempty"`
}

// Hash returns the SHA-256 of the canonical JSON encoding.
func Hash(inv CanonicalInventory) (string, error) {
	b, err := json.Marshal(inv)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func intPtr(v int) *int           { return &v }
func floatPtr(v float64) *float64 { return &v }

func vmIdentity(about vmware.About, vm vmware.VM) (string, []string) {
	server := first(about.InstanceUUID, about.Name, "vsphere")
	aliases := []string{}
	for _, a := range []string{vm.Key, vm.InstanceUUID, vm.BIOSUUID, vm.Name} {
		if strings.TrimSpace(a) != "" {
			aliases = append(aliases, a)
		}
	}
	switch {
	case vm.Key != "":
		return server + "/moref/" + vm.Key, aliases
	case vm.InstanceUUID != "":
		return server + "/uuid/" + strings.ToLower(vm.InstanceUUID), aliases
	case vm.BIOSUUID != "":
		return server + "/bios/" + strings.ToLower(vm.BIOSUUID), aliases
	default:
		return server + "/name/" + vm.Name, aliases
	}
}

func first(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func scopedID(about vmware.About, kind, name, dc string) string {
	server := first(about.InstanceUUID, about.Name, "vsphere")
	if dc != "" {
		return fmt.Sprintf("%s/%s/%s/%s", server, kind, dc, name)
	}
	return fmt.Sprintf("%s/%s/%s", server, kind, name)
}

// FromVMware normalizes a vSphere inventory collected from vCenter or RVTools.
func FromVMware(inv vmware.Inventory, sourceKind string, source SourceProvenance, collectedAt time.Time) CanonicalInventory {
	out := CanonicalInventory{
		SchemaVersion: SchemaVersion,
		Platform:      PlatformVMware,
		SourceKind:    sourceKind,
		CollectedAt:   collectedAt.UTC(),
		Completeness:  Complete,
		Entities:      []CanonicalEntity{},
		Relationships: []CanonicalRel{},
		Findings:      []Finding{},
		Provenance:    ProvenanceBlock{Sources: []SourceProvenance{source}},
	}
	loc := sourceKind
	prov := func(detail string) []Provenance {
		return []Provenance{{Source: sourceKind, Location: loc, Detail: detail}}
	}
	if inv.Partial {
		out.Completeness = Partial
	}
	for _, w := range inv.Warnings {
		out.Findings = append(out.Findings, Finding{Code: "collection_warning", Severity: SeverityWarning, Message: w})
		if strings.Contains(w, "inaccessible") || strings.Contains(w, "partly collected") {
			out.Completeness = Partial
		}
	}

	for _, dc := range inv.Datacenters {
		out.Entities = append(out.Entities, CanonicalEntity{
			ID: scopedID(inv.About, KindDatacenter, dc, ""), Kind: KindDatacenter, Name: dc, Provenance: prov("datacenter"),
		})
	}
	for _, c := range inv.Clusters {
		out.Entities = append(out.Entities, CanonicalEntity{
			ID: scopedID(inv.About, KindCluster, c.Name, c.Datacenter), Kind: KindCluster, Name: c.Name, Datacenter: c.Datacenter,
			Provenance: prov("cluster"),
		})
	}
	hostIDs := map[string]string{}
	switches := map[string]Switch{}
	for _, h := range inv.Hosts {
		id := scopedID(inv.About, KindHost, h.Name, h.Datacenter)
		hostIDs[h.Name] = id
		e := CanonicalEntity{
			ID: id, Kind: KindHost, Name: h.Name, Datacenter: h.Datacenter, Cluster: h.Cluster,
			PowerState: h.PowerState, Provenance: prov("host"),
		}
		if h.CPUCores > 0 {
			e.CPU = intPtr(h.CPUCores)
		}
		if h.MemoryMB > 0 {
			e.MemoryMiB = intPtr(h.MemoryMB)
		}
		out.Entities = append(out.Entities, e)
		if h.Cluster != "" {
			out.Relationships = append(out.Relationships, CanonicalRel{Type: RelHostInCluster, From: id, To: scopedID(inv.About, KindCluster, h.Cluster, h.Datacenter)})
		}
		if h.Network != nil {
			for _, sw := range h.Network.VSwitches {
				key := sw.Type + "/" + sw.Name + "/" + h.Name
				if sw.Type == "distributed" {
					key = sw.Type + "/" + sw.Name
				}
				if _, ok := switches[key]; !ok {
					switches[key] = Switch{Name: sw.Name, Type: sw.Type, Host: h.Name, UUID: sw.UUID}
					if sw.Type == "distributed" {
						switches[key] = Switch{Name: sw.Name, Type: sw.Type, UUID: sw.UUID}
					}
				}
			}
		}
	}
	switchKeys := make([]string, 0, len(switches))
	for k := range switches {
		switchKeys = append(switchKeys, k)
	}
	sort.Strings(switchKeys)
	switchList := make([]Switch, 0, len(switchKeys))
	for _, k := range switchKeys {
		sw := switches[k]
		switchList = append(switchList, sw)
		out.Entities = append(out.Entities, CanonicalEntity{
			ID: scopedID(inv.About, KindSwitch, k, ""), Kind: KindSwitch, Name: sw.Name, Host: sw.Host, Provenance: prov("switch"),
		})
	}

	dsIDs := map[string]string{}
	for _, ds := range inv.Datastores {
		id := scopedID(inv.About, KindDatastore, ds.Name, ds.Datacenter)
		dsIDs[ds.Name] = id
		e := CanonicalEntity{ID: id, Kind: KindDatastore, Name: ds.Name, Datacenter: ds.Datacenter, Provenance: prov("datastore")}
		if ds.CapacityGB > 0 {
			e.CapacityGB = floatPtr(ds.CapacityGB)
			e.FreeGB = floatPtr(ds.FreeGB)
		}
		out.Entities = append(out.Entities, e)
	}

	netIDs := map[string]string{}
	networks := map[string]vmware.Network{}
	for _, n := range inv.Networks {
		id := scopedID(inv.About, KindNetwork, first(n.Key, n.Name), n.Datacenter)
		netIDs[n.Key] = id
		netIDs[n.Name] = id
		networks[n.Key] = n
		networks[n.Name] = n
		e := CanonicalEntity{ID: id, Kind: KindNetwork, Name: n.Name, Datacenter: n.Datacenter, Aliases: []string{n.Key}, Provenance: prov("network " + n.Type)}
		if n.VLANID > 0 && n.VLANID < 4095 {
			e.VLANID = intPtr(n.VLANID)
		}
		out.Entities = append(out.Entities, e)
	}

	seenIDs := map[string]int{}
	seenNames := map[string][]string{}
	for _, vm := range inv.VMs {
		id, aliases := vmIdentity(inv.About, vm)
		seenIDs[id]++
		if seenIDs[id] > 1 {
			out.Findings = append(out.Findings, Finding{Code: "duplicate_vm", Severity: SeverityWarning, EntityID: id, Message: fmt.Sprintf("VM %s repeats identity %s", vm.Name, id)})
			id = fmt.Sprintf("%s/duplicate/%d", id, seenIDs[id])
			out.Completeness = Partial
		}
		seenNames[strings.ToLower(vm.Name)] = append(seenNames[strings.ToLower(vm.Name)], id)

		e := CanonicalEntity{
			ID: id, Kind: KindVM, Name: vm.Name, Aliases: aliases, GuestOS: vm.GuestFullName,
			PowerState: vm.PowerState, Firmware: vm.Firmware, Template: vm.Template,
			Datacenter: vm.Datacenter, Cluster: vm.Cluster, Host: vm.Host,
			Provenance: prov("virtual machine " + first(vm.Key, vm.InstanceUUID, vm.Name)),
			VMware:     vmFacts(vm),
		}
		if vm.NumCPU > 0 {
			e.CPU = intPtr(vm.NumCPU)
		} else if !vm.Template {
			out.Findings = append(out.Findings, Finding{Code: "missing_cpu", Severity: SeverityWarning, EntityID: id, Message: fmt.Sprintf("VM %s has no CPU count", vm.Name)})
			out.Completeness = Partial
		}
		if vm.MemoryMB > 0 {
			e.MemoryMiB = intPtr(vm.MemoryMB)
		} else if !vm.Template {
			out.Findings = append(out.Findings, Finding{Code: "missing_memory", Severity: SeverityWarning, EntityID: id, Message: fmt.Sprintf("VM %s has no memory size", vm.Name)})
			out.Completeness = Partial
		}
		if vm.GuestFullName == "" && !vm.Template {
			out.Findings = append(out.Findings, Finding{Code: "missing_guest_os", Severity: SeverityWarning, EntityID: id, Message: fmt.Sprintf("VM %s has no guest OS", vm.Name)})
			out.Completeness = Partial
		}
		if len(vm.Disks) == 0 && !vm.Template {
			out.Findings = append(out.Findings, Finding{Code: "missing_disks", Severity: SeverityWarning, EntityID: id, Message: fmt.Sprintf("VM %s has no disk details", vm.Name)})
			out.Completeness = Partial
		}
		usedDS := map[string]bool{}
		for _, d := range vm.Disks {
			disk := Disk{
				ID: fmt.Sprintf("%s/disk/%d", id, d.Key), Label: d.Label, Datastore: d.Datastore,
				Controller: d.Controller, ThinProvisioned: d.ThinProvisioned, Mode: d.Mode, Sharing: d.Sharing, RDM: d.RDM,
				RDMCompatibility: d.RDMCompatibility,
				Boot:             vm.BootDiskKey != 0 && d.Key == vm.BootDiskKey,
			}
			if d.CapacityGB > 0 {
				disk.CapacityGB = floatPtr(d.CapacityGB)
			}
			e.Disks = append(e.Disks, disk)
			if d.Datastore != "" && !usedDS[d.Datastore] {
				usedDS[d.Datastore] = true
				target, ok := dsIDs[d.Datastore]
				if !ok {
					target = scopedID(inv.About, KindDatastore, d.Datastore, "")
				}
				out.Relationships = append(out.Relationships, CanonicalRel{Type: RelVMUsesDatastore, From: id, To: target})
			}
		}
		for _, n := range vm.NICs {
			nic := NIC{
				ID: fmt.Sprintf("%s/nic/%d", id, n.Key), Label: n.Label, MAC: n.MAC, Network: n.Network,
				AdapterType: n.AdapterType, Connected: n.Connected, Addresses: append([]string(nil), n.Addresses...),
				Opaque: n.Opaque,
			}
			if n.Path != nil {
				nic.Trunk, nic.PrivateVLAN = n.Path.Trunk, n.Path.PrivateVLAN
				if n.Path.Kind == "opaque" {
					nic.Opaque = true
				}
			}
			if nw, ok := networks[first(n.NetworkKey, n.Network)]; ok {
				nic.Trunk = nic.Trunk || nw.Trunk
				nic.PrivateVLAN = nic.PrivateVLAN || nw.PrivateVLAN
				if nw.Type == "opaque" {
					nic.Opaque = true
				}
			}
			vlan := 0
			if n.Path != nil && n.Path.VLANID > 0 && n.Path.VLANID < 4095 && !n.Path.Trunk {
				vlan = n.Path.VLANID
			} else if nw, ok := networks[first(n.NetworkKey, n.Network)]; ok && nw.VLANID > 0 && nw.VLANID < 4095 && !nw.Trunk {
				vlan = nw.VLANID
			}
			if vlan > 0 {
				nic.VLANID = intPtr(vlan)
			}
			e.NICs = append(e.NICs, nic)
			if target, ok := netIDs[first(n.NetworkKey, n.Network)]; ok {
				out.Relationships = append(out.Relationships, CanonicalRel{Type: RelNICOnNetwork, From: nic.ID, To: target})
			} else if n.Network != "" {
				out.Relationships = append(out.Relationships, CanonicalRel{Type: RelNICOnNetwork, From: nic.ID, To: scopedID(inv.About, KindNetwork, n.Network, vm.Datacenter)})
			}
		}
		out.Entities = append(out.Entities, e)
		if vm.Host != "" {
			target, ok := hostIDs[vm.Host]
			if !ok {
				target = scopedID(inv.About, KindHost, vm.Host, vm.Datacenter)
			}
			out.Relationships = append(out.Relationships, CanonicalRel{Type: RelVMOnHost, From: id, To: target})
		}
		if vm.Cluster != "" {
			out.Relationships = append(out.Relationships, CanonicalRel{Type: RelVMInCluster, From: id, To: scopedID(inv.About, KindCluster, vm.Cluster, vm.Datacenter)})
		}
	}
	for name, ids := range seenNames {
		if len(ids) > 1 {
			out.Findings = append(out.Findings, Finding{
				Code: "ambiguous_vm_name", Severity: SeverityWarning,
				Message: fmt.Sprintf("VM name %q is used by %d VMs with distinct identities: %s", name, len(ids), strings.Join(ids, ", ")),
			})
		}
	}
	if len(inv.VMs) == 0 {
		out.Findings = append(out.Findings, Finding{Code: "no_vms", Severity: SeverityBlocker, Message: "inventory contains no virtual machines"})
		out.Completeness = Partial
	}

	sort.SliceStable(out.Relationships, func(i, j int) bool {
		a, b := out.Relationships[i], out.Relationships[j]
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.From != b.From {
			return a.From < b.From
		}
		return a.To < b.To
	})

	out.Extensions.VMware = &VMwareInventoryExtension{
		SchemaVersion: "vmware-inventory-extension.v1",
		VCenter:       inv.About,
		Datacenters:   nonNilStrings(inv.Datacenters),
		Clusters:      nonNil(inv.Clusters),
		Hosts:         nonNil(inv.Hosts),
		Datastores:    nonNil(inv.Datastores),
		Networks:      nonNil(inv.Networks),
		Switches:      switchList,
		VMs:           nonNil(inv.VMs),
		Method:        first(inv.Method, vmware.MethodVSphereAPI),
	}
	return out
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

func vmFacts(vm vmware.VM) *VMwareVMFacts {
	f := &VMwareVMFacts{
		GuestID: vm.GuestID, Architecture: vmArchitecture(vm), HardwareVersion: vm.HardwareVersion,
		ToolsStatus: vm.ToolsStatus, ToolsRunningStatus: vm.ToolsRunningStatus,
	}
	if vm.SecureBootKnown || vm.SecureBoot {
		sb := vm.SecureBoot
		f.SecureBoot, f.SecureBootKnown = &sb, true
	}
	if vm.SnapshotCount > 0 || vm.SnapshotsKnown {
		n := vm.SnapshotCount
		f.SnapshotCount = &n
	}
	if vm.PassthroughDevices > 0 || vm.PassthroughKnown {
		n := vm.PassthroughDevices
		f.PassthroughDevices = &n
	}
	if vm.CoresPerSocket > 0 {
		n := vm.CoresPerSocket
		f.CoresPerSocket = &n
	}
	return f
}

func vmArchitecture(vm vmware.VM) string {
	if a := strings.TrimSpace(vm.Architecture); a != "" {
		return strings.ToLower(a)
	}
	id := strings.ToLower(vm.GuestID)
	name := strings.ToLower(vm.GuestFullName)
	switch {
	case strings.Contains(id, "arm") || strings.Contains(name, "arm"):
		return "arm64"
	case strings.Contains(id, "64") || strings.Contains(name, "64-bit") || strings.Contains(name, "x64"):
		return "x86_64"
	case strings.Contains(name, "32-bit"):
		return "i386"
	}
	return ""
}

// VMs returns canonical VM entities.
func (c CanonicalInventory) VMs() []CanonicalEntity {
	var out []CanonicalEntity
	for _, e := range c.Entities {
		if e.Kind == KindVM {
			out = append(out, e)
		}
	}
	return out
}
