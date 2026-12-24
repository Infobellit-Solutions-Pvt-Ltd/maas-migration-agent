package rvtools

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/vmware"
)

// ToVSphere turns an RVTools export into the inventory a live vSphere
// discovery produces, so vmware.Convert, readiness and VLAN matching treat
// imported VMs exactly like discovered ones. An export must cover a single
// vCenter or ESXi host, the way an on-prem source does.
//
// What RVTools does not export stays empty: PCI passthrough devices,
// switch-port (CDP/LLDP) data, and VMware's guest ID (the architecture is
// taken from the guest's detailed data or OS name instead).
func ToVSphere(inv *Inventory) (vmware.Inventory, error) {
	servers := map[string]bool{}
	for _, vm := range inv.VMs {
		if vm.Server != "" {
			servers[vm.Server] = true
		}
	}
	if len(servers) > 1 || len(inv.Sources) > 1 {
		names := make([]string, 0, len(servers))
		for server := range servers {
			names = append(names, server)
		}
		sort.Strings(names)
		return vmware.Inventory{}, fmt.Errorf("this export covers %d vCenters (%s); export each vCenter on its own and import them separately", max(len(names), len(inv.Sources)), strings.Join(names, ", "))
	}

	out := vmware.Inventory{Method: vmware.MethodRVTools, Warnings: append([]string{}, inv.Warnings...)}
	if len(inv.Sources) == 1 {
		s := inv.Sources[0]
		out.About = vmware.About{
			Name: firstNonEmpty(s.Server, s.Name), FullName: s.FullName, Version: s.Version, Build: s.Build,
			APIType: s.APIType, InstanceUUID: s.UUID,
		}
	} else {
		out.About = vmware.About{Name: inv.Export.Server, APIType: "VirtualCenter"}
	}
	out.Warnings = append(out.Warnings, "RVTools exports do not list PCI passthrough devices; verify them in vCenter for VMs that may use them")

	networks, portGroupsByHost := buildNetworks(inv)
	out.Networks = networks
	hostNetworks := map[string]*vmware.HostNetwork{}
	datacenters := map[string]bool{}
	for _, h := range inv.Hosts {
		network := buildHostNetwork(inv, h.Name, portGroupsByHost[h.Name])
		hostNetworks[h.Name] = network
		version, build := esxVersion(h.ESXVersion)
		threads := h.Cores
		if h.HyperThreading {
			threads *= 2
		}
		out.Hosts = append(out.Hosts, vmware.Host{
			Name: h.Name, Datacenter: h.Datacenter, Cluster: h.Cluster, Vendor: h.Vendor, Model: h.Model, CPUModel: h.CPUModel,
			CPUSockets: h.Sockets, CPUCores: h.Cores, CPUThreads: threads, CPUMhz: h.CPUSpeedMHz,
			MemoryMB: int(h.MemoryGB * 1024), Version: version, Build: build, MaintenanceMode: h.MaintenanceMode,
			VMCount: h.VMsTotal, Network: network, VLAN: vmware.HostVLANFrom(network),
		})
		if h.Datacenter != "" {
			datacenters[h.Datacenter] = true
		}
	}

	clusterDatacenter := map[string]string{}
	for _, h := range inv.Hosts {
		if h.Cluster != "" && h.Datacenter != "" {
			clusterDatacenter[h.Cluster] = h.Datacenter
		}
	}
	for _, c := range inv.Clusters {
		out.Clusters = append(out.Clusters, vmware.Cluster{
			Name: c.Name, Datacenter: clusterDatacenter[c.Name], HAEnabled: c.HAEnabled, DRSEnabled: c.DRSEnabled, HostCount: c.Hosts,
		})
	}
	for _, d := range inv.Datastores {
		out.Datastores = append(out.Datastores, vmware.Datastore{
			Name: d.Name, Type: d.Type, CapacityGB: d.CapacityGB, FreeGB: d.FreeGB,
		})
	}

	for _, vm := range inv.VMs {
		if vm.Datacenter != "" {
			datacenters[vm.Datacenter] = true
		}
		out.VMs = append(out.VMs, convertVM(vm, portGroupsByHost[vm.Host]))
	}
	for dc := range datacenters {
		out.Datacenters = append(out.Datacenters, dc)
	}
	sort.Strings(out.Datacenters)
	return out, nil
}

// buildNetworks lists each port group once, the way vCenter's network list
// does. A standard port group exists on every host that has it; when the
// hosts disagree on its VLAN, the VLAN is per host (see the NIC path).
func buildNetworks(inv *Inventory) ([]vmware.Network, map[string]map[string]PortGroup) {
	byHost := map[string]map[string]PortGroup{}
	standardVLANs := map[string]map[string]bool{}
	var order []string
	distributed := map[string]PortGroup{}
	for _, pg := range inv.PortGroups {
		if pg.Distributed {
			if _, seen := distributed[pg.Name]; !seen {
				distributed[pg.Name] = pg
				order = append(order, pg.Name)
			}
			continue
		}
		if byHost[pg.Host] == nil {
			byHost[pg.Host] = map[string]PortGroup{}
		}
		byHost[pg.Host][pg.Name] = pg
		if standardVLANs[pg.Name] == nil {
			standardVLANs[pg.Name] = map[string]bool{}
			if _, isDistributed := distributed[pg.Name]; !isDistributed {
				order = append(order, pg.Name)
			}
		}
		standardVLANs[pg.Name][pg.VLAN] = true
	}

	var out []vmware.Network
	added := map[string]bool{}
	for _, name := range order {
		if added[name] {
			continue
		}
		added[name] = true
		network := vmware.Network{Name: name, Key: name, Type: "standard"}
		if pg, ok := distributed[name]; ok {
			network.Type = "distributed"
			applyVLAN(&network, pg.VLAN)
		} else if vlans := standardVLANs[name]; len(vlans) > 1 {
			network.VLANVariesByHost = true
		} else {
			for vlan := range vlans {
				applyVLAN(&network, vlan)
			}
		}
		out = append(out, network)
	}
	return out, byHost
}

// applyVLAN reads an RVTools VLAN cell: "120", "4095" (a standard trunk),
// "0-4094" or "100,200-210" (a distributed trunk), or a private VLAN text.
func applyVLAN(network *vmware.Network, text string) {
	text = strings.TrimSpace(text)
	if n, err := strconv.Atoi(text); err == nil {
		if n == 4095 {
			network.Trunk = true
		} else {
			network.VLANID = n
		}
		return
	}
	switch {
	case strings.ContainsAny(text, ",-"):
		network.Trunk, network.TrunkRanges = true, text
	case strings.Contains(strings.ToLower(text), "private"):
		network.PrivateVLAN = true
		if id := digits.FindString(text); id != "" {
			network.VLANID, _ = strconv.Atoi(id)
		}
	}
}

func buildHostNetwork(inv *Inventory, host string, portGroups map[string]PortGroup) *vmware.HostNetwork {
	network := &vmware.HostNetwork{}
	switchUplinks := map[string][]string{}
	for _, nic := range inv.HostNICs {
		if nic.Host != host {
			continue
		}
		network.Uplinks = append(network.Uplinks, vmware.Uplink{Device: nic.Device, MAC: nic.MAC, SpeedMbps: nic.SpeedMbps, Driver: nic.Driver})
		if nic.Switch != "" {
			switchUplinks[nic.Switch] = append(switchUplinks[nic.Switch], nic.Device)
		}
	}
	standard := map[string]bool{}
	for _, sw := range inv.Switches {
		if sw.Host == host && !sw.Distributed {
			standard[sw.Name] = true
			network.VSwitches = append(network.VSwitches, vmware.VSwitch{Name: sw.Name, Type: "standard", Uplinks: sorted(switchUplinks[sw.Name])})
		}
	}
	// Uplinks attached to a switch that is not one of the host's standard
	// switches belong to a distributed switch.
	var others []string
	for name := range switchUplinks {
		if !standard[name] {
			others = append(others, name)
		}
	}
	sort.Strings(others)
	for _, name := range others {
		network.VSwitches = append(network.VSwitches, vmware.VSwitch{Name: name, Type: "distributed", Uplinks: sorted(switchUplinks[name])})
	}

	names := make([]string, 0, len(portGroups))
	for name := range portGroups {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		pg := portGroups[name]
		vlan, _ := strconv.Atoi(strings.TrimSpace(pg.VLAN))
		network.PortGroups = append(network.PortGroups, vmware.HostPortGroup{
			Name: pg.Name, VSwitch: pg.Switch, VLANID: vlan, ActiveUplinks: sorted(switchUplinks[pg.Switch]),
		})
	}
	for _, vmk := range inv.VMKernels {
		if vmk.Host != host {
			continue
		}
		entry := vmware.VMKernelNIC{Device: vmk.Device, PortGroup: vmk.PortGroup, IP: vmk.IP, SubnetMask: vmk.Netmask, MAC: vmk.MAC}
		if pg, ok := portGroups[vmk.PortGroup]; ok {
			entry.VSwitch = pg.Switch
			entry.VLANID, _ = strconv.Atoi(strings.TrimSpace(pg.VLAN))
		}
		network.VMKernel = append(network.VMKernel, entry)
	}
	return network
}

func convertVM(vm VM, hostPortGroups map[string]PortGroup) vmware.VM {
	out := vmware.VM{
		Key: firstNonEmpty(vm.VMID, vm.UUID, vm.Name), Name: vm.Name, InstanceUUID: vm.UUID,
		Datacenter: vm.Datacenter, Cluster: vm.Cluster, Host: vm.Host,
		PowerState: vm.PowerState, ConnectionState: vm.ConnectionState, Template: vm.Template,
		NumCPU: vm.CPUs, CoresPerSocket: vm.CoresPerSocket, MemoryMB: int(vm.MemoryGB * 1024),
		Architecture:  architecture(vm.GuestDetail, firstNonEmpty(vm.OSFromTools, vm.OS)),
		GuestFullName: firstNonEmpty(vm.OSFromTools, vm.OS), GuestHostName: vm.DNSName, GuestIP: vm.PrimaryIP,
		Firmware: strings.ToLower(vm.Firmware), SecureBoot: vm.SecureBoot, SecureBootKnown: vm.SecureBootKnown,
		SnapshotCount: len(vm.Snapshots), SnapshotsKnown: vm.SnapshotsKnown || len(vm.Snapshots) > 0,
		Annotation: vm.Annotation, CommittedGB: vm.InUseGB,
	}
	if vm.HWVersion > 0 {
		out.HardwareVersion = fmt.Sprintf("vmx-%d", vm.HWVersion)
	}
	if t := vm.Tools; t != nil {
		out.ToolsStatus, out.ToolsVersion = t.Status, t.Version
	}
	// RVTools' guest state is whether VMware Tools answers in the guest.
	switch strings.ToLower(vm.GuestState) {
	case "running":
		out.ToolsRunningStatus = "guestToolsRunning"
	case "notrunning":
		out.ToolsRunningStatus = "guestToolsNotRunning"
	}

	for i, d := range vm.Disks {
		key, err := strconv.Atoi(strings.TrimSpace(d.Key))
		if err != nil || key == 0 {
			key = 2000 + i
		}
		unit, _ := strconv.Atoi(strings.TrimSpace(d.Unit))
		bus := 0
		if n := digits.FindAllString(d.ControllerLabel, -1); len(n) > 0 {
			bus, _ = strconv.Atoi(n[len(n)-1])
		}
		disk := vmware.Disk{
			Key: key, Label: d.Label, CapacityGB: d.CapacityGB, Datastore: d.Datastore, FileName: d.File,
			ThinProvisioned: d.Thin, Mode: d.Mode, Sharing: d.Sharing, RDM: d.RDM,
			Controller: controllerKind(d.Controller, d.ControllerLabel), ControllerBus: bus, UnitNumber: unit,
		}
		if d.RDM {
			disk.RDMCompatibility = rdmMode(d.RDMMode)
		}
		out.Disks = append(out.Disks, disk)
	}

	for i, n := range vm.NICs {
		nic := vmware.NIC{
			Key: 4000 + i, Label: n.Label, MAC: n.MAC, Network: n.Network, NetworkKey: n.Network,
			AdapterType: adapterType(n.Adapter), Connected: n.Connected,
			Addresses: append(append([]string{}, n.IPv4...), n.IPv6...),
		}
		if pg, ok := hostPortGroups[n.Network]; ok {
			vlan, _ := strconv.Atoi(strings.TrimSpace(pg.VLAN))
			nic.Path = &vmware.NICPath{Kind: "standard", Host: vm.Host, PortGroup: pg.Name, VSwitch: pg.Switch, VLANID: vlan, Trunk: vlan == 4095}
			if vlan == 4095 {
				nic.Path.VLANID = 0
			}
		}
		// Without a host port group (a distributed port group, or no vPort
		// sheet), vmware.Convert uses the datacenter-wide network record.
		out.NICs = append(out.NICs, nic)
	}
	return out
}

// architecture reads the guest's architecture from VMware Tools' detailed
// data ("architecture='X86' bitness='64'") or else from the OS name
// ("... (64-bit)"). It returns "" when neither says.
func architecture(detail, os string) string {
	lower := strings.ToLower(detail)
	switch {
	case strings.Contains(lower, "architecture='arm'"):
		return "arm64"
	case strings.Contains(lower, "bitness='64'"):
		return "x86_64"
	case strings.Contains(lower, "bitness='32'"):
		return "i386"
	}
	lowerOS := strings.ToLower(os)
	switch {
	case strings.Contains(lowerOS, "arm"):
		return "arm64"
	case strings.Contains(lowerOS, "64-bit"), strings.Contains(lowerOS, "x64"):
		return "x86_64"
	case strings.Contains(lowerOS, "32-bit"):
		return "i386"
	}
	return ""
}

// controllerKind maps RVTools' controller names ("VMware paravirtual SCSI",
// "LSI Logic SAS", "SATA controller 0", "NVMe controller 0") to the kinds a
// live discovery records.
func controllerKind(controller, label string) string {
	text := strings.ToLower(controller + " " + label)
	switch {
	case strings.Contains(text, "nvme"):
		return "nvme"
	case strings.Contains(text, "sata"), strings.Contains(text, "ahci"):
		return "sata"
	case strings.Contains(text, "ide"):
		return "ide"
	case strings.Contains(text, "scsi"), strings.Contains(text, "lsi"), strings.Contains(text, "buslogic"), strings.Contains(text, "paravirtual"):
		return "scsi"
	case text == " ":
		return ""
	default:
		return "other"
	}
}

func rdmMode(text string) string {
	switch lower := strings.ToLower(text); {
	case strings.Contains(lower, "physical"):
		return "physicalMode"
	case strings.Contains(lower, "virtual"):
		return "virtualMode"
	default:
		return text
	}
}

func adapterType(text string) string {
	lower := strings.ToLower(strings.ReplaceAll(text, " ", ""))
	switch {
	case strings.Contains(lower, "vmxnet3"):
		return "vmxnet3"
	case strings.Contains(lower, "vmxnet2"):
		return "vmxnet2"
	case strings.Contains(lower, "e1000e"):
		return "e1000e"
	case strings.Contains(lower, "e1000"):
		return "e1000"
	case strings.Contains(lower, "pcnet"):
		return "pcnet32"
	case strings.Contains(lower, "sriov"), strings.Contains(lower, "sr-iov"):
		return "sriov"
	case lower == "":
		return ""
	default:
		return "other"
	}
}

// esxVersion splits "VMware ESXi 8.0.3 build-24022515" into "8.0.3" and
// "24022515".
func esxVersion(text string) (version, build string) {
	for _, field := range strings.Fields(text) {
		switch {
		case strings.HasPrefix(strings.ToLower(field), "build-"):
			build = field[len("build-"):]
		case version == "" && len(field) > 0 && field[0] >= '0' && field[0] <= '9':
			version = field
		}
	}
	return version, build
}

func sorted(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
