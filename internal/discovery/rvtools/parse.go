package rvtools

import (
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Parse reads an RVTools export. It fails only when the file is not a
// workbook or has no vInfo sheet; anything else missing becomes a warning.
func Parse(r io.Reader, fileName string, now time.Time) (*Inventory, error) {
	wb, err := openWorkbook(r)
	if err != nil {
		return nil, err
	}
	defer wb.Close()

	inv := &Inventory{File: fileName, ImportedAt: now.UTC()}
	vms := readVMs(wb, inv)
	if vms == nil {
		return nil, fmt.Errorf("this workbook has no vInfo sheet, so it is not an RVTools export (sheets found: %s)", strings.Join(wb.file.GetSheetList(), ", "))
	}
	index := newVMIndex(inv.VMs)
	readCPU(wb, index)
	readMemory(wb, index)
	readDisks(wb, index)
	readPartitions(wb, index)
	readNICs(wb, index)
	readTools(wb, index)
	readSnapshots(wb, index)
	readCDs(wb, index)

	readHosts(wb, inv)
	readClusters(wb, inv)
	readDatastores(wb, inv)
	readNetworking(wb, inv)
	readHealth(wb, inv)
	readSources(wb, inv)

	for _, info := range wb.sheets {
		if info.Found {
			info.Used = true
		}
	}
	read := map[string]bool{}
	for _, info := range wb.sheets {
		read[normalize(info.Name)] = true
	}
	for _, name := range wb.file.GetSheetList() {
		if !read[normalize(name)] {
			wb.sheets = append(wb.sheets, &SheetInfo{Name: name, Found: true})
		}
	}
	for _, info := range wb.sheets {
		inv.Sheets = append(inv.Sheets, *info)
		switch {
		case !info.Found:
			inv.Warnings = append(inv.Warnings, fmt.Sprintf("sheet %s is not in the export; its details are missing", info.Name))
		case len(info.MissingColumns) > 0:
			inv.Warnings = append(inv.Warnings, fmt.Sprintf("sheet %s has no column %s", info.Name, strings.Join(info.MissingColumns, ", ")))
		}
	}
	inv.Warnings = append(inv.Warnings, wb.warnings...)

	countPortGroupVMs(inv)
	nonNil(inv)
	return inv, nil
}

// vmKey identifies a VM across sheets: its VM ID within its vCenter, else
// its UUID, else its name.
func vmKey(server, vmID, uuid, name string) string {
	switch {
	case vmID != "":
		return server + "/id/" + vmID
	case uuid != "":
		return server + "/uuid/" + strings.ToLower(uuid)
	default:
		return server + "/name/" + name
	}
}

type vmIndex struct {
	byKey  map[string]*VM
	byName map[string]*VM // fallback when a sheet lacks IDs
}

func newVMIndex(vms []VM) *vmIndex {
	index := &vmIndex{byKey: map[string]*VM{}, byName: map[string]*VM{}}
	for i := range vms {
		vm := &vms[i]
		index.byKey[vm.Key] = vm
		if vm.UUID != "" {
			index.byKey[vm.Server+"/uuid/"+strings.ToLower(vm.UUID)] = vm
		}
		index.byKey[vm.Server+"/name/"+vm.Name] = vm
		index.byName[vm.Name] = vm
	}
	return index
}

// vmColumns are the columns every per-VM sheet uses to name its VM.
type vmColumns struct{ name, id, uuid, server int }

func vmCols(s *sheet) vmColumns {
	return vmColumns{
		name:   s.col("VM"),
		id:     s.col("VM ID"),
		uuid:   s.col("VM UUID"),
		server: s.col("VI SDK Server"),
	}
}

func (index *vmIndex) find(r row, c vmColumns) *VM {
	server, name := r.str(c.server), r.str(c.name)
	if vm, ok := index.byKey[vmKey(server, r.str(c.id), r.str(c.uuid), name)]; ok {
		return vm
	}
	if vm, ok := index.byKey[server+"/name/"+name]; ok {
		return vm
	}
	return index.byName[name]
}

func readVMs(wb *workbook, inv *Inventory) []VM {
	s := wb.readSheet("vInfo")
	if !s.info.Found {
		return nil
	}
	c := vmCols(s)
	var (
		power        = s.col("Powerstate", "Power state")
		template     = s.col("Template")
		srm          = s.col("SRM Placeholder")
		config       = s.col("Config status")
		connection   = s.col("Connection state")
		guestState   = s.col("Guest state")
		dns          = s.col("DNS Name")
		primaryIP    = s.col("Primary IP Address")
		osConfig     = s.col("OS according to the configuration file", "OS according to the configuration", "OS")
		osTools      = s.col("OS according to the VMware Tools")
		guestDetail  = s.col("Guest Detailed Data")
		cpus         = s.col("CPUs", "# CPU")
		memory       = s.col("Memory", "Memory MiB", "Memory MB")
		nics         = s.col("NICs", "# NICs")
		disks        = s.col("Disks", "# Disks")
		diskCapacity = s.col("Total disk capacity MiB", "Total disk capacity MB")
		provisioned  = s.col("Provisioned MiB", "Provisioned MB")
		inUse        = s.col("In Use MiB", "In Use MB")
		firmware     = s.col("Firmware")
		secureBoot   = s.col("EFI Secure boot")
		hwVersion    = s.col("HW version", "HW Version")
		cbt          = s.col("CBT")
		consolidate  = s.col("Consolidation Needed")
		datacenter   = s.col("Datacenter")
		cluster      = s.col("Cluster")
		host         = s.col("Host")
		pool         = s.col("Resource pool")
		folder       = s.col("Folder")
		path         = s.col("Path")
		annotation   = s.col("Annotation")
		created      = s.col("Creation date")
	)
	var networkCols []int
	for n := 1; n <= 10; n++ {
		if i, ok := s.columns[normalize(fmt.Sprintf("Network #%d", n))]; ok {
			networkCols = append(networkCols, i)
		}
	}
	for _, cells := range s.rows {
		r := row(cells)
		name := r.str(c.name)
		if name == "" {
			continue
		}
		vm := VM{
			Name: name, VMID: r.str(c.id), UUID: r.str(c.uuid), Server: r.str(c.server),
			PowerState: r.str(power), Template: r.bool(template), SRMPlaceholder: r.bool(srm),
			ConfigStatus: r.str(config), ConnectionState: r.str(connection), GuestState: r.str(guestState),
			DNSName: r.str(dns), PrimaryIP: r.str(primaryIP),
			OS: r.str(osConfig), OSFromTools: r.str(osTools), GuestDetail: r.str(guestDetail),
			CPUs: r.int(cpus), MemoryGB: r.gib(memory), NICCount: r.int(nics), DiskCount: r.int(disks),
			DiskCapacityGB: r.gib(diskCapacity), ProvisionedGB: r.gib(provisioned), InUseGB: r.gib(inUse),
			Firmware: r.str(firmware), SecureBoot: r.bool(secureBoot), SecureBootKnown: r.str(secureBoot) != "", HWVersion: hwVersionNumber(r.str(hwVersion)),
			CBT: r.bool(cbt), ConsolidationNeeded: r.bool(consolidate),
			Datacenter: r.str(datacenter), Cluster: r.str(cluster), Host: r.str(host),
			ResourcePool: r.str(pool), Folder: r.str(folder), Path: r.str(path),
			Annotation: r.str(annotation), CreatedAt: r.time(created),
		}
		vm.Key = vmKey(vm.Server, vm.VMID, vm.UUID, vm.Name)
		for _, i := range networkCols {
			if network := r.str(i); network != "" {
				vm.Networks = appendUnique(vm.Networks, network)
			}
		}
		inv.VMs = append(inv.VMs, vm)
	}
	sort.SliceStable(inv.VMs, func(i, j int) bool { return strings.ToLower(inv.VMs[i].Name) < strings.ToLower(inv.VMs[j].Name) })
	if inv.VMs == nil {
		inv.VMs = []VM{}
	}
	return inv.VMs
}

var digits = regexp.MustCompile(`\d+`)

// hwVersionNumber reads "21", "vmx-21" or "21 (ESXi 8.0)" as 21.
func hwVersionNumber(text string) int {
	match := digits.FindString(text)
	if match == "" {
		return 0
	}
	n, _ := strconv.Atoi(match)
	return n
}

func readCPU(wb *workbook, index *vmIndex) {
	s := wb.readSheet("vCPU")
	c := vmCols(s)
	sockets, cores, hotAdd := s.col("Sockets"), s.col("Cores p/s", "Cores per socket"), s.col("Hot Add")
	for _, cells := range s.rows {
		r := row(cells)
		if vm := index.find(r, c); vm != nil {
			vm.Sockets, vm.CoresPerSocket, vm.CPUHotAdd = r.int(sockets), r.int(cores), r.bool(hotAdd)
		}
	}
}

func readMemory(wb *workbook, index *vmIndex) {
	s := wb.readSheet("vMemory")
	c := vmCols(s)
	consumed, active, hotAdd := s.col("Consumed"), s.col("Active"), s.col("Hot Add")
	for _, cells := range s.rows {
		r := row(cells)
		if vm := index.find(r, c); vm != nil {
			vm.MemoryConsumedGB, vm.MemoryActiveGB, vm.MemoryHotAdd = r.gib(consumed), r.gib(active), r.bool(hotAdd)
		}
	}
}

func readDisks(wb *workbook, index *vmIndex) {
	s := wb.readSheet("vDisk")
	c := vmCols(s)
	var (
		label      = s.col("Disk")
		key        = s.col("Disk Key")
		capacity   = s.col("Capacity MiB", "Capacity MB")
		raw        = s.col("Raw")
		rawMode    = s.col("Raw Comp. Mode", "Raw Com. Mode")
		mode       = s.col("Disk Mode")
		sharing    = s.col("Sharing mode")
		thin       = s.col("Thin")
		eager      = s.col("Eagerly Scrub")
		controller = s.col("Controller")
		ctrlLabel  = s.col("Label")
		unit       = s.col("Unit #")
		guestPaths = s.col("Disk Path")
		path       = s.col("Path")
	)
	for _, cells := range s.rows {
		r := row(cells)
		vm := index.find(r, c)
		if vm == nil {
			continue
		}
		disk := Disk{
			Label: r.str(label), Key: r.str(key), CapacityGB: r.gib(capacity),
			Thin: r.bool(thin), EagerZero: r.bool(eager), Mode: r.str(mode), Sharing: r.str(sharing),
			RDM: r.bool(raw), RDMMode: r.str(rawMode), Controller: r.str(controller), ControllerLabel: r.str(ctrlLabel), Unit: r.str(unit),
			GuestPaths: r.str(guestPaths), File: r.str(path),
		}
		disk.Datastore = datastoreOf(disk.File)
		vm.Disks = append(vm.Disks, disk)
	}
}

// datastoreOf extracts "ds1" from "[ds1] folder/disk.vmdk".
func datastoreOf(path string) string {
	if strings.HasPrefix(path, "[") {
		if end := strings.Index(path, "]"); end > 0 {
			return path[1:end]
		}
	}
	return ""
}

func readPartitions(wb *workbook, index *vmIndex) {
	s := wb.readSheet("vPartition")
	c := vmCols(s)
	path, capacity, consumed, free, freePct := s.col("Disk"), s.col("Capacity MiB", "Capacity MB"), s.col("Consumed MiB", "Consumed MB"), s.col("Free MiB", "Free MB"), s.col("Free %")
	for _, cells := range s.rows {
		r := row(cells)
		if vm := index.find(r, c); vm != nil {
			vm.Partitions = append(vm.Partitions, Partition{
				Path: r.str(path), CapacityGB: r.gib(capacity), ConsumedGB: r.gib(consumed),
				FreeGB: r.gib(free), FreePercent: round2(r.num(freePct)),
			})
		}
	}
}

func readNICs(wb *workbook, index *vmIndex) {
	s := wb.readSheet("vNetwork")
	c := vmCols(s)
	var (
		label     = s.col("NIC label", "Adapter label")
		adapter   = s.col("Adapter")
		network   = s.col("Network")
		sw        = s.col("Switch")
		connected = s.col("Connected")
		starts    = s.col("Starts Connected")
		mac       = s.col("Mac Address", "MAC Address")
		macType   = s.col("Type")
		ipv4      = s.col("IPv4 Address", "IP Address")
		ipv6      = s.col("IPv6 Address")
	)
	for _, cells := range s.rows {
		r := row(cells)
		if vm := index.find(r, c); vm != nil {
			vm.NICs = append(vm.NICs, NIC{
				Label: r.str(label), Adapter: r.str(adapter), Network: r.str(network), Switch: r.str(sw),
				Connected: r.bool(connected), StartsConnected: r.bool(starts),
				MAC: strings.ToLower(r.str(mac)), MACType: r.str(macType), IPv4: r.list(ipv4), IPv6: r.list(ipv6),
			})
			if n := r.str(network); n != "" {
				vm.Networks = appendUnique(vm.Networks, n)
			}
		}
	}
}

func readTools(wb *workbook, index *vmIndex) {
	s := wb.readSheet("vTools")
	c := vmCols(s)
	status, version, required, upgradeable, policy := s.col("Tools"), s.col("Tools Version"), s.col("Required Version"), s.col("Upgradeable"), s.col("Upgrade Policy")
	for _, cells := range s.rows {
		r := row(cells)
		if vm := index.find(r, c); vm != nil {
			vm.Tools = &Tools{
				Status: r.str(status), Version: r.str(version), RequiredVersion: r.str(required),
				Upgradeable: r.bool(upgradeable), UpgradePolicy: r.str(policy),
			}
		}
	}
}

func readSnapshots(wb *workbook, index *vmIndex) {
	s := wb.readSheet("vSnapshot")
	c := vmCols(s)
	if s.info.Found {
		for _, vm := range index.byKey {
			vm.SnapshotsKnown = true
		}
		for _, vm := range index.byName {
			vm.SnapshotsKnown = true
		}
	}
	name, description, created, size, quiesced, state := s.col("Name"), s.col("Description"), s.col("Date / time", "Date/time"), s.col("Size MiB (total)", "Size MB (total)"), s.col("Quiesced"), s.col("State")
	for _, cells := range s.rows {
		r := row(cells)
		if vm := index.find(r, c); vm != nil {
			vm.Snapshots = append(vm.Snapshots, Snapshot{
				Name: r.str(name), Description: r.str(description), CreatedAt: r.time(created),
				SizeGB: r.gib(size), Quiesced: r.bool(quiesced), State: r.str(state),
			})
		}
	}
}

func readCDs(wb *workbook, index *vmIndex) {
	s := wb.readSheet("vCD")
	c := vmCols(s)
	device, connected, kind := s.col("Device Node"), s.col("Connected"), s.col("Device Type")
	for _, cells := range s.rows {
		r := row(cells)
		if vm := index.find(r, c); vm != nil {
			vm.CDs = append(vm.CDs, CDDrive{Device: r.str(device), Connected: r.bool(connected), Type: r.str(kind)})
		}
	}
}

func readHosts(wb *workbook, inv *Inventory) {
	s := wb.readSheet("vHost")
	var (
		name        = s.col("Host")
		server      = s.col("VI SDK Server")
		datacenter  = s.col("Datacenter")
		cluster     = s.col("Cluster")
		config      = s.col("Config status")
		maintenance = s.col("in Maintenance Mode")
		cpuModel    = s.col("CPU Model")
		speed       = s.col("Speed")
		ht          = s.col("HT Active")
		sockets     = s.col("# CPU")
		coresPer    = s.col("Cores per CPU")
		cores       = s.col("# Cores")
		cpuUsage    = s.col("CPU usage %")
		memory      = s.col("# Memory")
		memUsage    = s.col("Memory usage %")
		nics        = s.col("# NICs")
		hbas        = s.col("# HBAs")
		vmsTotal    = s.col("# VMs total")
		vmsOn       = s.col("# VMs")
		vcpus       = s.col("# vCPUs")
		vcpuPerCore = s.col("vCPUs per Core")
		vram        = s.col("vRAM")
		esx         = s.col("ESX Version")
		boot        = s.col("Boot time")
		ntp         = s.col("NTP Server(s)")
		dns         = s.col("DNS Servers")
		vendor      = s.col("Vendor")
		model       = s.col("Model")
		serial      = s.col("Serial number")
		bios        = s.col("BIOS Version")
		certExpiry  = s.col("Certificate Expiry Date")
	)
	for _, cells := range s.rows {
		r := row(cells)
		if r.str(name) == "" {
			continue
		}
		inv.Hosts = append(inv.Hosts, Host{
			Name: r.str(name), Server: r.str(server), Datacenter: r.str(datacenter), Cluster: r.str(cluster),
			ConfigStatus: r.str(config), MaintenanceMode: r.bool(maintenance),
			Vendor: r.str(vendor), Model: r.str(model), SerialNumber: r.str(serial), BIOS: r.str(bios),
			CPUModel: r.str(cpuModel), CPUSpeedMHz: r.int(speed), Sockets: r.int(sockets), CoresPerSocket: r.int(coresPer),
			Cores: r.int(cores), HyperThreading: r.bool(ht), CPUUsagePercent: r.num(cpuUsage),
			MemoryGB: r.gib(memory), MemoryUsagePercent: r.num(memUsage), NICs: r.int(nics), HBAs: r.int(hbas),
			VMsTotal: r.int(vmsTotal), VMsPoweredOn: r.int(vmsOn), VCPUs: r.int(vcpus), VCPUsPerCore: round2(r.num(vcpuPerCore)),
			VRAMGB: r.gib(vram), ESXVersion: r.str(esx), BootTime: r.time(boot),
			NTPServers: r.str(ntp), DNSServers: r.str(dns), CertificateExpiry: r.time(certExpiry),
		})
	}
}

func readClusters(wb *workbook, inv *Inventory) {
	s := wb.readSheet("vCluster")
	var (
		name       = s.col("Name")
		server     = s.col("VI SDK Server")
		status     = s.col("OverallStatus", "Overall Status")
		hosts      = s.col("NumHosts")
		effective  = s.col("numEffectiveHosts")
		cpu        = s.col("TotalCpu")
		cores      = s.col("NumCpuCores")
		threads    = s.col("NumCpuThreads")
		memory     = s.col("TotalMemory")
		ha         = s.col("HA enabled")
		admission  = s.col("AdmissionControlEnabled")
		failover   = s.col("Failover Level")
		drs        = s.col("DRS enabled")
		drsDefault = s.col("DRS default VM behavior")
		vmotions   = s.col("Num VMotions")
	)
	for _, cells := range s.rows {
		r := row(cells)
		if r.str(name) == "" {
			continue
		}
		inv.Clusters = append(inv.Clusters, Cluster{
			Name: r.str(name), Server: r.str(server), Status: r.str(status), Hosts: r.int(hosts), EffectiveHosts: r.int(effective),
			CPUMHz: r.int(cpu), Cores: r.int(cores), Threads: r.int(threads), MemoryGB: r.gib(memory),
			HAEnabled: r.bool(ha), AdmissionControl: r.bool(admission), FailoverLevel: r.int(failover),
			DRSEnabled: r.bool(drs), DRSBehavior: r.str(drsDefault), VMotions: r.int(vmotions),
		})
	}
}

func readDatastores(wb *workbook, inv *Inventory) {
	s := wb.readSheet("vDatastore")
	var (
		name        = s.col("Name")
		server      = s.col("VI SDK Server")
		config      = s.col("Config status")
		accessible  = s.col("Accessible")
		kind        = s.col("Type")
		vmsTotal    = s.col("# VMs total")
		vmsOn       = s.col("# VMs") // RVTools: powered-on VMs only
		capacity    = s.col("Capacity MiB", "Capacity MB")
		provisioned = s.col("Provisioned MiB", "Provisioned MB")
		inUse       = s.col("In Use MiB", "In Use MB")
		free        = s.col("Free MiB", "Free MB")
		freePct     = s.col("Free %")
		hosts       = s.col("# Hosts")
		cluster     = s.col("Cluster name")
		version     = s.col("Version")
		address     = s.col("Address")
		url         = s.col("URL")
	)
	for _, cells := range s.rows {
		r := row(cells)
		if r.str(name) == "" {
			continue
		}
		inv.Datastores = append(inv.Datastores, Datastore{
			Name: r.str(name), Server: r.str(server), ConfigStatus: r.str(config), Accessible: r.bool(accessible),
			Type: r.str(kind), VMsTotal: r.int(vmsTotal), VMsPoweredOn: r.int(vmsOn), CapacityGB: r.gib(capacity), ProvisionedGB: r.gib(provisioned),
			InUseGB: r.gib(inUse), FreeGB: r.gib(free), FreePercent: round2(r.num(freePct)), Hosts: r.int(hosts),
			Cluster: r.str(cluster), Version: r.str(version), Address: r.str(address), URL: r.str(url),
		})
	}
}

func readNetworking(wb *workbook, inv *Inventory) {
	ports := wb.readSheet("vPort")
	{
		host, name, sw, vlan, server := ports.col("Host"), ports.col("Port Group"), ports.col("Switch"), ports.col("VLAN"), ports.col("VI SDK Server")
		for _, cells := range ports.rows {
			r := row(cells)
			if r.str(name) != "" {
				inv.PortGroups = append(inv.PortGroups, PortGroup{Name: r.str(name), Server: r.str(server), Host: r.str(host), Switch: r.str(sw), VLAN: r.str(vlan)})
			}
		}
	}
	dvPorts := wb.readSheet("dvPort")
	{
		name, sw, vlan, server := dvPorts.col("Port"), dvPorts.col("Switch"), dvPorts.col("VLAN"), dvPorts.col("VI SDK Server")
		for _, cells := range dvPorts.rows {
			r := row(cells)
			if r.str(name) != "" {
				inv.PortGroups = append(inv.PortGroups, PortGroup{Name: r.str(name), Server: r.str(server), Switch: r.str(sw), VLAN: r.str(vlan), Distributed: true})
			}
		}
	}
	switches := wb.readSheet("vSwitch")
	{
		host, name, portCount, mtu, server := switches.col("Host"), switches.col("Switch"), switches.col("# Ports"), switches.col("MTU"), switches.col("VI SDK Server")
		for _, cells := range switches.rows {
			r := row(cells)
			if r.str(name) != "" {
				inv.Switches = append(inv.Switches, Switch{Name: r.str(name), Server: r.str(server), Host: r.str(host), Ports: r.int(portCount), MTU: r.int(mtu)})
			}
		}
	}
	dvSwitches := wb.readSheet("dvSwitch")
	{
		name, portCount, mtu, version, server := dvSwitches.col("Name", "Switch"), dvSwitches.col("# Ports"), dvSwitches.col("Max MTU"), dvSwitches.col("Version"), dvSwitches.col("VI SDK Server")
		for _, cells := range dvSwitches.rows {
			r := row(cells)
			if r.str(name) != "" {
				inv.Switches = append(inv.Switches, Switch{Name: r.str(name), Server: r.str(server), Distributed: true, Ports: r.int(portCount), MTU: r.int(mtu), Version: r.str(version)})
			}
		}
	}
	hostNICs := wb.readSheet("vNIC")
	{
		host, device, driver, speed, mac, sw := hostNICs.col("Host"), hostNICs.col("Network Device"), hostNICs.col("Driver"), hostNICs.col("Speed"), hostNICs.col("MAC"), hostNICs.col("Switch")
		for _, cells := range hostNICs.rows {
			r := row(cells)
			if r.str(device) != "" {
				inv.HostNICs = append(inv.HostNICs, HostNIC{Host: r.str(host), Device: r.str(device), Driver: r.str(driver), SpeedMbps: r.int(speed), MAC: strings.ToLower(r.str(mac)), Switch: r.str(sw)})
			}
		}
	}
	vmks := wb.readSheet("vSC_VMK")
	{
		host, pg, device, ip, mask, gateway, mtu, mac := vmks.col("Host"), vmks.col("Port Group"), vmks.col("Device"), vmks.col("IP Address"), vmks.col("Subnet mask"), vmks.col("Gateway"), vmks.col("MTU"), vmks.col("Mac Address", "MAC Address")
		for _, cells := range vmks.rows {
			r := row(cells)
			if r.str(device) != "" {
				inv.VMKernels = append(inv.VMKernels, VMKernel{Host: r.str(host), Device: r.str(device), PortGroup: r.str(pg), IP: r.str(ip), Netmask: r.str(mask), Gateway: r.str(gateway), MTU: r.int(mtu), MAC: strings.ToLower(r.str(mac))})
			}
		}
	}
}

func countPortGroupVMs(inv *Inventory) {
	counts := map[string]int{}
	for _, vm := range inv.VMs {
		for _, network := range vm.Networks {
			counts[network]++
		}
	}
	seen := map[string]bool{}
	for i := range inv.PortGroups {
		pg := &inv.PortGroups[i]
		// A standard port group appears once per host; count its VMs once.
		if !seen[pg.Name] {
			pg.VMs = counts[pg.Name]
			seen[pg.Name] = true
		}
	}
}

func readHealth(wb *workbook, inv *Inventory) {
	s := wb.readSheet("vHealth")
	name, message, kind := s.col("Name"), s.col("Message"), s.col("Message type")
	for _, cells := range s.rows {
		r := row(cells)
		if r.str(message) != "" {
			inv.Health = append(inv.Health, Health{Object: r.str(name), Message: r.str(message), Type: r.str(kind)})
		}
	}
}

func readSources(wb *workbook, inv *Inventory) {
	s := wb.readSheet("vSource")
	name, fullName, apiType, version, build, productLine, server, uuid := s.col("Name"), s.col("Fullname", "Full name"), s.col("API type"), s.col("Version"), s.col("Build"), s.col("Product line"), s.col("VI SDK Server"), s.col("VI SDK UUID")
	for _, cells := range s.rows {
		r := row(cells)
		inv.Sources = append(inv.Sources, Source{
			Server: r.str(server), Name: r.str(name), FullName: r.str(fullName), APIType: r.str(apiType),
			Version: r.str(version), Build: r.str(build), ProductLine: r.str(productLine), UUID: r.str(uuid),
		})
	}
	meta := wb.readSheet("vMetaData")
	version, created, server := meta.col("RVTools version"), meta.col("xlsx creation datetime"), meta.col("Server")
	if len(meta.rows) > 0 {
		r := row(meta.rows[0])
		inv.Export = ExportInfo{RVToolsVersion: r.str(version), CreatedAt: r.time(created), Server: r.str(server)}
	}
}

// nonNil makes empty lists [] rather than null in the JSON, which the page
// and other tools read as lists.
func nonNil(inv *Inventory) {
	for i := range inv.VMs {
		vm := &inv.VMs[i]
		if vm.Disks == nil {
			vm.Disks = []Disk{}
		}
		if vm.Partitions == nil {
			vm.Partitions = []Partition{}
		}
		if vm.NICs == nil {
			vm.NICs = []NIC{}
		}
		if vm.Snapshots == nil {
			vm.Snapshots = []Snapshot{}
		}
		if vm.CDs == nil {
			vm.CDs = []CDDrive{}
		}
		if vm.Networks == nil {
			vm.Networks = []string{}
		}
		for j := range vm.NICs {
			if vm.NICs[j].IPv4 == nil {
				vm.NICs[j].IPv4 = []string{}
			}
			if vm.NICs[j].IPv6 == nil {
				vm.NICs[j].IPv6 = []string{}
			}
		}
	}
	if inv.Sources == nil {
		inv.Sources = []Source{}
	}
	if inv.Hosts == nil {
		inv.Hosts = []Host{}
	}
	if inv.Clusters == nil {
		inv.Clusters = []Cluster{}
	}
	if inv.Datastores == nil {
		inv.Datastores = []Datastore{}
	}
	if inv.PortGroups == nil {
		inv.PortGroups = []PortGroup{}
	}
	if inv.Switches == nil {
		inv.Switches = []Switch{}
	}
	if inv.HostNICs == nil {
		inv.HostNICs = []HostNIC{}
	}
	if inv.VMKernels == nil {
		inv.VMKernels = []VMKernel{}
	}
	if inv.Health == nil {
		inv.Health = []Health{}
	}
	if inv.Warnings == nil {
		inv.Warnings = []string{}
	}
}
