package vmware

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/vmware/govmomi/vim25"
	"github.com/vmware/govmomi/vim25/methods"
	"github.com/vmware/govmomi/vim25/mo"
	"github.com/vmware/govmomi/vim25/types"
)

// hostNetworkIndex resolves VM adapters against one host's networking.
type hostNetworkIndex struct {
	host       string
	network    *HostNetwork
	portGroups map[string]HostPortGroup // standard port groups by name
	dvs        map[string]VSwitch       // distributed switches by UUID
}

// collectHostNetwork reads one host's uplinks, switches, port groups and
// VMkernel ports, and asks the host what the physical switches announce
// (CDP/LLDP). The switch query is best-effort; without it the host's VLAN
// may stay unknown.
func collectHostNetwork(ctx context.Context, client *vim25.Client, host mo.HostSystem) hostNetworkIndex {
	index := hostNetworkIndex{host: host.Name, network: &HostNetwork{}, portGroups: map[string]HostPortGroup{}, dvs: map[string]VSwitch{}}
	if host.Config == nil || host.Config.Network == nil {
		return index
	}
	info := host.Config.Network

	deviceByKey := map[string]string{}
	uplinks := map[string]Uplink{}
	for _, pnic := range info.Pnic {
		deviceByKey[pnic.Key] = pnic.Device
		uplink := Uplink{Device: pnic.Device, MAC: strings.ToLower(pnic.Mac), PCI: pnic.Pci, Driver: pnic.Driver}
		if pnic.LinkSpeed != nil {
			uplink.SpeedMbps = int(pnic.LinkSpeed.SpeedMb)
		}
		uplinks[pnic.Device] = uplink
	}
	if host.ConfigManager.NetworkSystem != nil && len(info.Pnic) > 0 {
		hints, err := methods.QueryNetworkHint(ctx, client, &types.QueryNetworkHint{This: *host.ConfigManager.NetworkSystem})
		if err != nil {
			index.network.SwitchInfoError = err.Error()
		} else {
			for _, hint := range hints.Returnval {
				if uplink, ok := uplinks[hint.Device]; ok {
					uplink.SwitchPorts = switchPortsFrom(hint)
					uplinks[hint.Device] = uplink
				}
			}
		}
	}
	for _, pnic := range info.Pnic {
		index.network.Uplinks = append(index.network.Uplinks, uplinks[pnic.Device])
	}

	switchUplinks := map[string][]string{}
	for _, vswitch := range info.Vswitch {
		devices := devicesOf(vswitch.Pnic, deviceByKey)
		switchUplinks[vswitch.Name] = devices
		index.network.VSwitches = append(index.network.VSwitches, VSwitch{Name: vswitch.Name, Type: "standard", Uplinks: devices})
	}
	for _, proxy := range info.ProxySwitch {
		entry := VSwitch{Name: proxy.DvsName, Type: "distributed", UUID: proxy.DvsUuid, Uplinks: devicesOf(proxy.Pnic, deviceByKey)}
		index.dvs[proxy.DvsUuid] = entry
		index.network.VSwitches = append(index.network.VSwitches, entry)
	}

	for _, pg := range info.Portgroup {
		entry := HostPortGroup{Name: pg.Spec.Name, VSwitch: pg.Spec.VswitchName, VLANID: int(pg.Spec.VlanId)}
		if teaming := pg.ComputedPolicy.NicTeaming; teaming != nil && teaming.NicOrder != nil {
			entry.ActiveUplinks = append([]string(nil), teaming.NicOrder.ActiveNic...)
			entry.StandbyUplinks = append([]string(nil), teaming.NicOrder.StandbyNic...)
		} else {
			entry.ActiveUplinks = append([]string(nil), switchUplinks[entry.VSwitch]...)
		}
		index.portGroups[entry.Name] = entry
		index.network.PortGroups = append(index.network.PortGroups, entry)
	}

	for _, vnic := range info.Vnic {
		entry := VMKernelNIC{Device: vnic.Device, PortGroup: vnic.Portgroup, MAC: strings.ToLower(vnic.Spec.Mac)}
		if vnic.Spec.Ip != nil {
			entry.IP, entry.SubnetMask = vnic.Spec.Ip.IpAddress, vnic.Spec.Ip.SubnetMask
		}
		if pg, ok := index.portGroups[vnic.Portgroup]; ok {
			entry.VSwitch, entry.VLANID = pg.VSwitch, pg.VLANID
		} else if port := vnic.Spec.DistributedVirtualPort; port != nil {
			entry.VSwitch = index.dvs[port.SwitchUuid].Name
		}
		index.network.VMKernel = append(index.network.VMKernel, entry)
	}
	return index
}

// switchPortsFrom returns one record per discovery protocol the switch sent.
// CDP's VLAN field is the port's native VLAN ("the VLAN to which a port
// returns when it is not trunking ... the untagged VLAN on an 802.1Q trunk").
func switchPortsFrom(hint types.PhysicalNicHintInfo) []SwitchPort {
	var ports []SwitchPort
	if cdp := hint.ConnectedSwitchPort; cdp != nil && (cdp.DevId != "" || cdp.PortId != "") {
		ports = append(ports, SwitchPort{
			Source: HostVLANSourceCDP, Switch: firstNonEmpty(cdp.DevId, cdp.SystemName), Port: cdp.PortId,
			NativeVLAN: int(cdp.Vlan), Address: firstNonEmpty(cdp.MgmtAddr, cdp.Address), Platform: cdp.HardwarePlatform,
		})
	}
	if lldp := hint.LldpInfo; lldp != nil && (lldp.ChassisId != "" || lldp.PortId != "") {
		ports = append(ports, lldpPort(lldp))
	}
	return ports
}

// lldpPort keeps every parameter ESXi exposed and reads the native VLAN only
// from the IEEE 802.1 Port VLAN ID TLV; VLAN-name TLVs list VLANs a port
// carries, not the untagged one.
func lldpPort(lldp *types.LinkLayerDiscoveryProtocolInfo) SwitchPort {
	port := SwitchPort{Source: HostVLANSourceLLDP, Switch: lldp.ChassisId, Port: lldp.PortId, Details: map[string]string{}}
	for _, parameter := range lldp.Parameter {
		value := strings.TrimSpace(fmt.Sprint(parameter.Value))
		port.Details[parameter.Key] = value
		switch strings.NewReplacer(" ", "", "_", "", "-", "").Replace(strings.ToLower(parameter.Key)) {
		case "systemname":
			if value != "" {
				port.Switch = value
			}
		case "portvlanid", "pvid", "portvlanidentifier":
			if id, err := strconv.Atoi(value); err == nil && id > 0 && id < 4095 {
				port.NativeVLAN = id
			}
		}
	}
	if len(port.Details) == 0 {
		port.Details = nil
	}
	return port
}

func devicesOf(keys []string, deviceByKey map[string]string) []string {
	devices := make([]string, 0, len(keys))
	for _, key := range keys {
		if device := deviceByKey[key]; device != "" {
			devices = append(devices, device)
		}
	}
	sort.Strings(devices)
	return devices
}

// pathFor finds the port group an adapter is on, as configured on its host.
// A nil index (the VM's host is unknown) falls back to the datacenter-wide
// network record.
func (index *hostNetworkIndex) pathFor(nic NIC, networks map[string]Network) *NICPath {
	if nic.NetworkKey == "" {
		return nil
	}
	network := networks[nic.NetworkKey]
	path := &NICPath{
		Kind: firstNonEmpty(network.Type, "standard"), PortGroup: firstNonEmpty(network.Name, nic.Network),
		VLANID: network.VLANID, Trunk: network.Trunk, TrunkRanges: network.TrunkRanges, PrivateVLAN: network.PrivateVLAN,
	}
	if index != nil {
		path.Host = index.host
	}
	switch {
	case nic.Opaque:
		path.Kind = "opaque"
	case nic.DVSwitchUUID != "":
		path.Kind = "distributed"
		if index != nil {
			path.VSwitch = index.dvs[nic.DVSwitchUUID].Name
		}
	default:
		path.Kind = "standard"
		if index == nil {
			break
		}
		if pg, ok := index.portGroups[nic.Network]; ok {
			path.PortGroup, path.VSwitch, path.VLANID = pg.Name, pg.VSwitch, pg.VLANID
			path.Trunk = pg.VLANID == 4095
		}
	}
	return path
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func trunkRanges(ranges []types.NumericRange) string {
	parts := make([]string, 0, len(ranges))
	for _, r := range ranges {
		if r.Start == r.End {
			parts = append(parts, fmt.Sprint(r.Start))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", r.Start, r.End))
		}
	}
	return strings.Join(parts, ",")
}
