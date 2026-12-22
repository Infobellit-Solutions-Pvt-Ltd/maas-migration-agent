package vmware

import (
	"fmt"
	"net/netip"
	"strings"
)

// VLAN statuses of a VM adapter.
const (
	// VLANPortGroup: the adapter's port group tags an explicit VLAN.
	VLANPortGroup = "port_group"
	// VLANHost: the adapter is given its ESXi host's VLAN.
	VLANHost = "host_vlan"
	// VLANUnknown: the host's VLAN is not known.
	VLANUnknown = "unknown"
)

// VLANAssessment is a VM adapter's VLAN and where it came from.
type VLANAssessment struct {
	Status string `json:"status"`
	Label  string `json:"label"`
	// VLAN is null when unknown.
	VLAN *int `json:"vlan"`
	// NetworkSpace is PRIVATE, or PUBLIC when the adapter has a public
	// address and the host's public VLAN is known.
	NetworkSpace              string `json:"networkSpace,omitempty"`
	Source                    string `json:"source"`
	Reason                    string `json:"reason"`
	NetworkValidationRequired bool   `json:"networkValidationRequired"`
}

var vlanLabels = map[string]string{
	VLANPortGroup: "VLAN set on the port group",
	VLANHost:      "ESXi host VLAN",
	VLANUnknown:   "VLAN unknown — Requires Network Team Validation",
}

// VLANNumber is the VLAN, or 0 when unknown.
func (a VLANAssessment) VLANNumber() int {
	if a.VLAN == nil {
		return 0
	}
	return *a.VLAN
}

// AssignVLAN gives a VM adapter its VLAN. As agreed with the network team, a
// VM is on its ESXi host's VLAN. The one exception is a port group that tags
// an explicit VLAN (1-4094): ESXi then puts the adapter's frames on that
// VLAN, so it is the adapter's VLAN. ip is the adapter's address, used only
// to choose between the host's private and public VLAN.
func AssignVLAN(nic NIC, host *HostVLAN, ip string) VLANAssessment {
	if path := nic.Path; path != nil && !path.Trunk && path.VLANID > 0 && path.VLANID < 4095 {
		a := VLANAssessment{Status: VLANPortGroup, Label: vlanLabels[VLANPortGroup], VLAN: intPtr(path.VLANID), NetworkSpace: "PRIVATE", Source: "esxi_port_group"}
		a.Reason = fmt.Sprintf("Port group %q tags VLAN %d.", path.PortGroup, path.VLANID)
		if path.PrivateVLAN {
			a.Reason = fmt.Sprintf("Port group %q is private VLAN %d.", path.PortGroup, path.VLANID)
		}
		return a
	}
	if host == nil || host.VLAN == 0 {
		return VLANAssessment{
			Status: VLANUnknown, Label: vlanLabels[VLANUnknown], Source: "none", NetworkValidationRequired: true,
			Reason: "The ESXi host's VLAN is not known: its management port group is untagged, its switch sends no CDP/LLDP VLAN, and it is not an IBM Classic server in this customer's inventory. Ask the network team for the host's VLAN.",
		}
	}
	a := VLANAssessment{Status: VLANHost, Label: vlanLabels[VLANHost], VLAN: intPtr(host.VLAN), NetworkSpace: "PRIVATE", Source: host.Source}
	if host.PublicVLAN > 0 && isPublicIPv4(ip) {
		a.VLAN, a.NetworkSpace = intPtr(host.PublicVLAN), "PUBLIC"
	}
	a.Reason = fmt.Sprintf("VM is given its ESXi host's VLAN %d. %s", *a.VLAN, host.Detail)
	return a
}

// HostVLANFrom finds a host's VLAN from its networking alone (see
// hostVLANFromESXi), for inventories built outside a vSphere session.
func HostVLANFrom(network *HostNetwork) *HostVLAN { return hostVLANFromESXi(network) }

// hostVLANFromESXi finds the host's VLAN from ESXi alone: the management
// VMkernel port's port-group tag, else the native VLAN every uplink of the
// management switch announces over CDP/LLDP. It returns nil when neither
// gives a VLAN.
func hostVLANFromESXi(network *HostNetwork) *HostVLAN {
	if network == nil {
		return nil
	}
	vmk := managementVMKernel(network.VMKernel)
	if vmk == nil {
		return nil
	}
	if vmk.VLANID > 0 && vmk.VLANID < 4095 {
		return &HostVLAN{VLAN: vmk.VLANID, Source: HostVLANSourceManagement,
			Detail: fmt.Sprintf("Host management port %s on %q is tagged VLAN %d.", vmk.Device, vmk.PortGroup, vmk.VLANID)}
	}
	var uplinks []string
	for _, vswitch := range network.VSwitches {
		if vswitch.Name == vmk.VSwitch {
			uplinks = vswitch.Uplinks
		}
	}
	byDevice := map[string]Uplink{}
	for _, uplink := range network.Uplinks {
		byDevice[uplink.Device] = uplink
	}
	native, source, parts := 0, "", []string{}
	for _, device := range uplinks {
		var chosen *SwitchPort
		for _, port := range byDevice[device].SwitchPorts {
			if port.NativeVLAN > 0 && (chosen == nil || port.Source == HostVLANSourceCDP) {
				chosen = &port
			}
		}
		if chosen == nil || (native != 0 && chosen.NativeVLAN != native) {
			return nil
		}
		native, source = chosen.NativeVLAN, chosen.Source
		parts = append(parts, fmt.Sprintf("%s → %s %s native VLAN %d (%s)", device, chosen.Switch, chosen.Port, chosen.NativeVLAN, strings.ToUpper(chosen.Source)))
	}
	if native == 0 {
		return nil
	}
	return &HostVLAN{VLAN: native, Source: source,
		Detail: fmt.Sprintf("Host management port %s is untagged; its uplinks' switch ports carry native VLAN %d: %s.", vmk.Device, native, strings.Join(parts, "; "))}
}

// managementVMKernel picks the management port: the one on the "Management
// Network" port group, else vmk0, else the first.
func managementVMKernel(vmks []VMKernelNIC) *VMKernelNIC {
	for i := range vmks {
		if strings.EqualFold(vmks[i].PortGroup, "Management Network") {
			return &vmks[i]
		}
	}
	for i := range vmks {
		if vmks[i].Device == "vmk0" {
			return &vmks[i]
		}
	}
	if len(vmks) > 0 {
		return &vmks[0]
	}
	return nil
}

func isPublicIPv4(ip string) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil || !addr.Is4() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() {
		return false
	}
	return !netip.MustParsePrefix("100.64.0.0/10").Contains(addr)
}

func intPtr(value int) *int { return &value }
