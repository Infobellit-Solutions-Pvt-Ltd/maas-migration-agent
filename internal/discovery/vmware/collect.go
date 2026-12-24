package vmware

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/vmware/govmomi"
	"github.com/vmware/govmomi/session"
	"github.com/vmware/govmomi/view"
	"github.com/vmware/govmomi/vim25"
	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/soap"
	"github.com/vmware/govmomi/vim25/types"
)

// Endpoint is a vCenter Server or standalone ESXi host.
type Endpoint struct {
	Host     string
	Port     int // defaults to 443
	User     string
	Password string
	// CertFingerprint pins the SDK certificate. Empty uses the system trust store.
	CertFingerprint string
	// InsecureHTTP is for local simulator tests only.
	InsecureHTTP bool
}

// Address returns host:port, defaulting the port to 443.
func (e Endpoint) Address() string { return JoinHostPort(e.Host, e.Port, 443) }

// ErrLoginFailed covers a rejected username/password, including an ESXi host
// in lockdown mode, which rejects direct logins with the same fault.
var ErrLoginFailed = errors.New("vSphere login failed")

// Session is an authenticated, read-only vSphere session.
type Session struct {
	client *govmomi.Client
	About  About
}

// Probe reads the endpoint's identity without logging in. The ServiceContent
// that vim25.NewClient fetches is available to anonymous callers.
func Probe(ctx context.Context, endpoint Endpoint) (About, error) {
	vim, err := newVimClient(ctx, endpoint)
	if err != nil {
		return About{}, err
	}
	return aboutFrom(vim.ServiceContent.About), nil
}

// Login opens a read-only session. TLS uses the system trust store unless
// endpoint.CertFingerprint pins a certificate.
func Login(ctx context.Context, endpoint Endpoint) (*Session, error) {
	vim, err := newVimClient(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	client := &govmomi.Client{Client: vim, SessionManager: session.NewManager(vim)}
	if err := client.Login(ctx, url.UserPassword(endpoint.User, endpoint.Password)); err != nil {
		if isLoginFault(err) {
			return nil, ErrLoginFailed
		}
		return nil, fmt.Errorf("vSphere login: %w", err)
	}
	return &Session{client: client, About: aboutFrom(vim.ServiceContent.About)}, nil
}

// Logout ends the session; discovery never leaves a session behind.
func (s *Session) Logout(ctx context.Context) {
	if s != nil && s.client != nil {
		_ = s.client.Logout(ctx)
	}
}

func newVimClient(ctx context.Context, endpoint Endpoint) (*vim25.Client, error) {
	scheme := "https"
	if endpoint.InsecureHTTP {
		scheme = "http"
	}
	sdkURL := &url.URL{Scheme: scheme, Host: endpoint.Address(), Path: "/sdk"}
	soapClient := soap.NewClient(sdkURL, false)
	if scheme == "https" {
		soapClient.DefaultTransport().DialTLSContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
			return dialTLS(ctx, addr, endpoint.Host, endpoint.CertFingerprint)
		}
	}
	vim, err := vim25.NewClient(ctx, soapClient)
	if err != nil {
		if errors.Is(err, ErrCertificateMismatch) {
			return nil, err
		}
		if errors.Is(err, ErrUnreachable) || errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
		}
		return nil, fmt.Errorf("%s is not answering as a vSphere endpoint: %w", endpoint.Address(), err)
	}
	return vim, nil
}

func isLoginFault(err error) bool {
	if soap.IsSoapFault(err) {
		if _, ok := soap.ToSoapFault(err).VimFault().(types.InvalidLogin); ok {
			return true
		}
	}
	return strings.Contains(strings.ToLower(err.Error()), "incorrect user name or password")
}

func aboutFrom(info types.AboutInfo) About {
	return About{
		Name: info.Name, FullName: info.FullName, Version: info.Version,
		Build: info.Build, APIType: info.ApiType, InstanceUUID: info.InstanceUuid,
	}
}

// Counts reports how many VMs and hosts the session can see. A read-only
// role assigned without "Propagate to children" logs in fine but sees
// nothing, which is the most common misconfiguration.
func (s *Session) Counts(ctx context.Context) (vms, hosts int, err error) {
	manager := view.NewManager(s.client.Client)
	for kind, count := range map[string]*int{"VirtualMachine": &vms, "HostSystem": &hosts} {
		v, err := manager.CreateContainerView(ctx, s.client.ServiceContent.RootFolder, []string{kind}, true)
		if err != nil {
			return 0, 0, err
		}
		refs, err := v.Find(ctx, []string{kind}, nil)
		_ = v.Destroy(ctx)
		if err != nil {
			return 0, 0, err
		}
		*count = len(refs)
	}
	return vms, hosts, nil
}

// Collect reads the full inventory, one datacenter at a time.
func (s *Session) Collect(ctx context.Context) (Inventory, error) {
	inventory := Inventory{About: s.About}
	manager := view.NewManager(s.client.Client)
	root, err := manager.CreateContainerView(ctx, s.client.ServiceContent.RootFolder, []string{"Datacenter"}, true)
	if err != nil {
		return inventory, fmt.Errorf("list datacenters: %w", err)
	}
	var datacenters []mo.Datacenter
	err = root.Retrieve(ctx, []string{"Datacenter"}, []string{"name"}, &datacenters)
	_ = root.Destroy(ctx)
	if err != nil {
		return inventory, fmt.Errorf("list datacenters: %w", err)
	}
	sort.Slice(datacenters, func(i, j int) bool { return datacenters[i].Name < datacenters[j].Name })
	for _, dc := range datacenters {
		inventory.Datacenters = append(inventory.Datacenters, dc.Name)
		if err := ctx.Err(); err != nil {
			return inventory, err
		}
		if err := s.collectDatacenter(ctx, manager, dc, &inventory); err != nil {
			if ctx.Err() != nil {
				return inventory, err
			}
			inventory.Warnings = append(inventory.Warnings, fmt.Sprintf("datacenter %s was only partly collected: %v", dc.Name, err))
			inventory.Partial = true
		}
	}
	return inventory, nil
}

func (s *Session) collectDatacenter(ctx context.Context, manager *view.Manager, dc mo.Datacenter, inventory *Inventory) error {
	v, err := manager.CreateContainerView(ctx, dc.Reference(), nil, true)
	if err != nil {
		return err
	}
	defer func() { _ = v.Destroy(ctx) }()

	var clusters []mo.ClusterComputeResource
	if retrieveErr := v.Retrieve(ctx, []string{"ClusterComputeResource"}, []string{"name", "host", "configurationEx"}, &clusters); retrieveErr != nil {
		return fmt.Errorf("clusters: %w", retrieveErr)
	}
	clusterByHost := map[types.ManagedObjectReference]string{}
	for _, cluster := range clusters {
		entry := Cluster{Name: cluster.Name, Datacenter: dc.Name, HostCount: len(cluster.Host)}
		if config, ok := cluster.ConfigurationEx.(*types.ClusterConfigInfoEx); ok {
			entry.HAEnabled = boolValue(config.DasConfig.Enabled)
			entry.DRSEnabled = boolValue(config.DrsConfig.Enabled)
		}
		inventory.Clusters = append(inventory.Clusters, entry)
		for _, host := range cluster.Host {
			clusterByHost[host] = cluster.Name
		}
	}

	var hosts []mo.HostSystem
	if retrieveErr2 := v.Retrieve(ctx, []string{"HostSystem"}, []string{"name", "summary", "vm", "config.network", "config.lockdownMode", "configManager.networkSystem"}, &hosts); retrieveErr2 != nil {
		return fmt.Errorf("hosts: %w", retrieveErr2)
	}
	hostName := map[types.ManagedObjectReference]string{}
	hostNetworks := map[types.ManagedObjectReference]*hostNetworkIndex{}
	// Standard port groups are per host; the same name may carry different
	// VLAN IDs on different hosts.
	standardVLAN := map[string]map[int]bool{}
	for _, host := range hosts {
		hostName[host.Reference()] = host.Name
		entry := Host{Name: host.Name, Datacenter: dc.Name, Cluster: clusterByHost[host.Reference()], VMCount: len(host.Vm)}
		index := collectHostNetwork(ctx, s.client.Client, host)
		hostNetworks[host.Reference()] = &index
		entry.Network = index.network
		entry.VLAN = hostVLANFromESXi(index.network)
		if index.network.SwitchInfoError != "" {
			inventory.Warnings = append(inventory.Warnings, fmt.Sprintf("host %s: switch neighbour (CDP/LLDP) data not available: %s", host.Name, index.network.SwitchInfoError))
		}
		if hw := host.Summary.Hardware; hw != nil {
			entry.Vendor, entry.Model, entry.CPUModel = hw.Vendor, hw.Model, hw.CpuModel
			entry.CPUSockets, entry.CPUCores, entry.CPUThreads = int(hw.NumCpuPkgs), int(hw.NumCpuCores), int(hw.NumCpuThreads)
			entry.CPUMhz, entry.MemoryMB = int(hw.CpuMhz), int(hw.MemorySize/(1024*1024))
		}
		if rt := host.Summary.Runtime; rt != nil {
			entry.ConnectionState, entry.PowerState = string(rt.ConnectionState), string(rt.PowerState)
			entry.MaintenanceMode = rt.InMaintenanceMode
		}
		if product := host.Summary.Config.Product; product != nil {
			entry.Version, entry.Build = product.Version, product.Build
		}
		if host.Config != nil {
			entry.LockdownMode = string(host.Config.LockdownMode)
			if host.Config.Network != nil {
				for _, pg := range host.Config.Network.Portgroup {
					if standardVLAN[pg.Spec.Name] == nil {
						standardVLAN[pg.Spec.Name] = map[int]bool{}
					}
					standardVLAN[pg.Spec.Name][int(pg.Spec.VlanId)] = true
				}
			}
		}
		inventory.Hosts = append(inventory.Hosts, entry)
	}

	var datastores []mo.Datastore
	if retrieveErr3 := v.Retrieve(ctx, []string{"Datastore"}, []string{"summary"}, &datastores); retrieveErr3 != nil {
		return fmt.Errorf("datastores: %w", retrieveErr3)
	}
	for _, ds := range datastores {
		inventory.Datastores = append(inventory.Datastores, Datastore{
			Name: ds.Summary.Name, Datacenter: dc.Name, Type: ds.Summary.Type,
			CapacityGB: gb(ds.Summary.Capacity), FreeGB: gb(ds.Summary.FreeSpace),
		})
	}

	networkByKey, err := collectNetworks(ctx, v, dc.Name, standardVLAN, inventory)
	if err != nil {
		return err
	}

	var vms []mo.VirtualMachine
	if err := v.Retrieve(ctx, []string{"VirtualMachine"}, []string{"name", "config", "runtime", "guest", "snapshot", "summary.storage"}, &vms); err != nil {
		return fmt.Errorf("virtual machines: %w", err)
	}
	sort.Slice(vms, func(i, j int) bool { return vms[i].Name < vms[j].Name })
	for _, vm := range vms {
		if vm.Config == nil {
			inventory.Warnings = append(inventory.Warnings, fmt.Sprintf("VM %s (%s) is inaccessible; its configuration was not returned", vm.Name, vm.Reference().Value))
			continue
		}
		entry := convertVM(vm, networkByKey)
		entry.Datacenter = dc.Name
		var index *hostNetworkIndex
		if vm.Runtime.Host != nil {
			entry.Host = hostName[*vm.Runtime.Host]
			entry.Cluster = clusterByHost[*vm.Runtime.Host]
			index = hostNetworks[*vm.Runtime.Host]
		}
		for i := range entry.NICs {
			entry.NICs[i].Path = index.pathFor(entry.NICs[i], networkByKey)
		}
		inventory.VMs = append(inventory.VMs, entry)
	}
	return nil
}

func collectNetworks(ctx context.Context, v *view.ContainerView, datacenter string, standardVLAN map[string]map[int]bool, inventory *Inventory) (map[string]Network, error) {
	byKey := map[string]Network{}
	var networks []mo.Network
	if err := v.Retrieve(ctx, []string{"Network"}, []string{"name"}, &networks); err != nil {
		return nil, fmt.Errorf("networks: %w", err)
	}
	var portgroups []mo.DistributedVirtualPortgroup
	if err := v.Retrieve(ctx, []string{"DistributedVirtualPortgroup"}, []string{"name", "key", "config.defaultPortConfig", "config.uplink"}, &portgroups); err != nil {
		return nil, fmt.Errorf("distributed port groups: %w", err)
	}
	distributed := map[string]mo.DistributedVirtualPortgroup{}
	for _, pg := range portgroups {
		distributed[pg.Reference().Value] = pg
	}
	for _, network := range networks {
		ref := network.Reference()
		entry := Network{Name: network.Name, Key: ref.Value, Datacenter: datacenter}
		switch ref.Type {
		case "DistributedVirtualPortgroup":
			pg := distributed[ref.Value]
			if pg.Config.Uplink != nil && *pg.Config.Uplink {
				continue // uplink port groups carry host traffic, not VMs
			}
			entry.Type = "distributed"
			entry.Key = pg.Key
			if setting, ok := pg.Config.DefaultPortConfig.(*types.VMwareDVSPortSetting); ok && setting.Vlan != nil {
				switch vlan := setting.Vlan.(type) {
				case *types.VmwareDistributedVirtualSwitchVlanIdSpec:
					entry.VLANID = int(vlan.VlanId)
				case *types.VmwareDistributedVirtualSwitchTrunkVlanSpec:
					entry.Trunk, entry.TrunkRanges = true, trunkRanges(vlan.VlanId)
				case *types.VmwareDistributedVirtualSwitchPvlanSpec:
					entry.VLANID, entry.PrivateVLAN = int(vlan.PvlanId), true
				}
			}
		case "OpaqueNetwork":
			entry.Type = "opaque"
		default:
			entry.Type = "standard"
			vlans := standardVLAN[network.Name]
			if len(vlans) > 1 {
				entry.VLANVariesByHost = true
				break
			}
			for id := range vlans {
				if id == 4095 {
					entry.Trunk = true
				} else {
					entry.VLANID = id
				}
			}
		}
		byKey[entry.Key] = entry
		byKey[ref.Value] = entry
		inventory.Networks = append(inventory.Networks, entry)
	}
	return byKey, nil
}

func convertVM(vm mo.VirtualMachine, networks map[string]Network) VM {
	config := vm.Config
	entry := VM{
		Key: vm.Reference().Value, Name: vm.Name,
		InstanceUUID: config.InstanceUuid, BIOSUUID: config.Uuid,
		PowerState: string(vm.Runtime.PowerState), ConnectionState: string(vm.Runtime.ConnectionState),
		Template: config.Template, NumCPU: int(config.Hardware.NumCPU),
		MemoryMB: int(config.Hardware.MemoryMB),
		GuestID:  config.GuestId, GuestFullName: config.GuestFullName,
		Firmware: config.Firmware, HardwareVersion: config.Version, Annotation: config.Annotation,
	}
	if config.Hardware.NumCoresPerSocket != nil {
		entry.CoresPerSocket = int(*config.Hardware.NumCoresPerSocket)
	}
	entry.SnapshotsKnown = true
	entry.PassthroughKnown = true
	if config.BootOptions != nil {
		entry.SecureBoot = boolValue(config.BootOptions.EfiSecureBootEnabled)
		entry.SecureBootKnown = true
		for _, device := range config.BootOptions.BootOrder {
			if disk, ok := device.(*types.VirtualMachineBootOptionsBootableDiskDevice); ok {
				entry.BootDiskKey = int(disk.DeviceKey)
				break
			}
		}
	}
	if guest := vm.Guest; guest != nil {
		if guest.GuestFullName != "" {
			entry.GuestFullName = guest.GuestFullName
		}
		entry.GuestHostName, entry.GuestIP = guest.HostName, guest.IpAddress
		entry.ToolsStatus = string(guest.ToolsStatus)
		entry.ToolsRunningStatus, entry.ToolsVersion = guest.ToolsRunningStatus, guest.ToolsVersion
		for _, stack := range guest.IpStack {
			if stack.DnsConfig != nil {
				entry.DNSServers = append(entry.DNSServers, stack.DnsConfig.IpAddress...)
			}
			if stack.IpRouteConfig != nil {
				for _, route := range stack.IpRouteConfig.IpRoute {
					if route.PrefixLength == 0 && route.Gateway.IpAddress != "" && entry.DefaultGateway == "" && !strings.Contains(route.Network, ":") {
						entry.DefaultGateway = route.Gateway.IpAddress
					}
				}
			}
		}
	}
	if vm.Snapshot != nil {
		entry.SnapshotCount = countSnapshots(vm.Snapshot.RootSnapshotList)
	}
	if vm.Summary.Storage != nil {
		entry.CommittedGB = gb(vm.Summary.Storage.Committed)
	}

	controllers := map[int32]types.BaseVirtualDevice{}
	for _, device := range config.Hardware.Device {
		if _, ok := device.(types.BaseVirtualController); ok {
			controllers[device.GetVirtualDevice().Key] = device
		}
	}
	guestNICs := map[string]types.GuestNicInfo{}
	if vm.Guest != nil {
		for _, nic := range vm.Guest.Net {
			guestNICs[strings.ToLower(nic.MacAddress)] = nic
		}
	}
	for _, device := range config.Hardware.Device {
		switch d := device.(type) {
		case *types.VirtualDisk:
			entry.Disks = append(entry.Disks, convertDisk(d, controllers))
		case *types.VirtualPCIPassthrough:
			entry.PassthroughDevices++
		case types.BaseVirtualEthernetCard:
			entry.NICs = append(entry.NICs, convertNIC(device, d.GetVirtualEthernetCard(), networks, guestNICs))
		}
	}
	return entry
}

func convertDisk(disk *types.VirtualDisk, controllers map[int32]types.BaseVirtualDevice) Disk {
	device := disk.GetVirtualDevice()
	entry := Disk{Key: int(device.Key)}
	if device.DeviceInfo != nil {
		entry.Label = device.DeviceInfo.GetDescription().Label
	}
	capacity := disk.CapacityInBytes
	if capacity == 0 {
		capacity = disk.CapacityInKB * 1024
	}
	entry.CapacityGB = gb(capacity)
	if device.UnitNumber != nil {
		entry.UnitNumber = int(*device.UnitNumber)
	}
	if controller, ok := controllers[device.ControllerKey]; ok {
		entry.Controller = controllerKind(controller)
		entry.ControllerBus = int(controller.(types.BaseVirtualController).GetVirtualController().BusNumber)
	}
	switch backing := device.Backing.(type) {
	case *types.VirtualDiskFlatVer2BackingInfo:
		entry.FileName, entry.Mode, entry.Sharing = backing.FileName, backing.DiskMode, backing.Sharing
		entry.ThinProvisioned = boolValue(backing.ThinProvisioned)
	case *types.VirtualDiskRawDiskMappingVer1BackingInfo:
		entry.FileName, entry.Mode, entry.Sharing = backing.FileName, backing.DiskMode, backing.Sharing
		entry.RDM, entry.RDMCompatibility = true, backing.CompatibilityMode
	case *types.VirtualDiskSeSparseBackingInfo:
		entry.FileName, entry.Mode = backing.FileName, backing.DiskMode
	case *types.VirtualDiskSparseVer2BackingInfo:
		entry.FileName, entry.Mode = backing.FileName, backing.DiskMode
	case types.BaseVirtualDeviceFileBackingInfo:
		entry.FileName = backing.GetVirtualDeviceFileBackingInfo().FileName
	}
	entry.Datastore = datastoreFromPath(entry.FileName)
	return entry
}

func controllerKind(device types.BaseVirtualDevice) string {
	switch device.(type) {
	case types.BaseVirtualSCSIController:
		return "scsi"
	case types.BaseVirtualSATAController:
		return "sata"
	case *types.VirtualIDEController:
		return "ide"
	case *types.VirtualNVMEController:
		return "nvme"
	default:
		return "other"
	}
}

func convertNIC(device types.BaseVirtualDevice, card *types.VirtualEthernetCard, networks map[string]Network, guest map[string]types.GuestNicInfo) NIC {
	entry := NIC{Key: int(card.Key), MAC: card.MacAddress, AdapterType: adapterType(device)}
	if card.DeviceInfo != nil {
		entry.Label = card.DeviceInfo.GetDescription().Label
	}
	if card.Connectable != nil {
		entry.Connected = card.Connectable.Connected
	}
	switch backing := card.Backing.(type) {
	case *types.VirtualEthernetCardNetworkBackingInfo:
		entry.Network = backing.DeviceName
		if backing.Network != nil {
			entry.NetworkKey = backing.Network.Value
		}
	case *types.VirtualEthernetCardDistributedVirtualPortBackingInfo:
		entry.NetworkKey = backing.Port.PortgroupKey
		entry.Network = networks[backing.Port.PortgroupKey].Name
		entry.DVSwitchUUID = backing.Port.SwitchUuid
	case *types.VirtualEthernetCardOpaqueNetworkBackingInfo:
		entry.NetworkKey, entry.Opaque = backing.OpaqueNetworkId, true
	}
	if info, ok := guest[strings.ToLower(card.MacAddress)]; ok {
		if entry.Network == "" {
			entry.Network = info.Network
		}
		if info.IpConfig != nil && len(info.IpConfig.IpAddress) > 0 {
			for _, address := range info.IpConfig.IpAddress {
				entry.Addresses = append(entry.Addresses, address.IpAddress+"/"+strconv.Itoa(int(address.PrefixLength)))
			}
		} else {
			entry.Addresses = append(entry.Addresses, info.IpAddress...)
		}
	}
	return entry
}

func adapterType(device types.BaseVirtualDevice) string {
	switch device.(type) {
	case *types.VirtualVmxnet3:
		return "vmxnet3"
	case *types.VirtualVmxnet2:
		return "vmxnet2"
	case *types.VirtualE1000e:
		return "e1000e"
	case *types.VirtualE1000:
		return "e1000"
	case *types.VirtualPCNet32:
		return "pcnet32"
	case *types.VirtualSriovEthernetCard:
		return "sriov"
	default:
		return "other"
	}
}

func countSnapshots(tree []types.VirtualMachineSnapshotTree) int {
	count := 0
	for _, node := range tree {
		count += 1 + countSnapshots(node.ChildSnapshotList)
	}
	return count
}

// datastoreFromPath extracts "ds1" from "[ds1] folder/disk.vmdk".
func datastoreFromPath(path string) string {
	if strings.HasPrefix(path, "[") {
		if end := strings.Index(path, "]"); end > 0 {
			return path[1:end]
		}
	}
	return ""
}

func gb(bytes int64) float64 {
	return math.Round(float64(bytes)/(1<<30)*100) / 100
}

func boolValue(value *bool) bool { return value != nil && *value }
