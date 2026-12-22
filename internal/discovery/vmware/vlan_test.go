package vmware

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vmware/govmomi/vim25/types"
)

func nicOnPortGroup(vlan int) NIC {
	return NIC{Label: "Network adapter 1", NetworkKey: "network-1", Network: "VM Network", Path: &NICPath{
		Kind: "standard", Host: "esx01", PortGroup: "VM Network", VSwitch: "vSwitch0", VLANID: vlan, Trunk: vlan == 4095,
	}}
}

var host754 = &HostVLAN{VLAN: 754, PublicVLAN: 757, Source: HostVLANSourceIBMClassic, Detail: "The ESXi host is IBM Classic server esx01."}

func TestUntaggedVMGetsTheHostVLAN(t *testing.T) {
	a := AssignVLAN(nicOnPortGroup(0), host754, "10.11.24.200")
	if a.Status != VLANHost || a.VLANNumber() != 754 || a.NetworkSpace != "PRIVATE" || a.Source != HostVLANSourceIBMClassic || a.NetworkValidationRequired {
		t.Fatalf("got %+v", a)
	}
	if !strings.Contains(a.Reason, "host's VLAN 754") {
		t.Fatalf("reason = %q", a.Reason)
	}
}

func TestVMWithoutIPGetsTheHostVLAN(t *testing.T) {
	if a := AssignVLAN(nicOnPortGroup(0), host754, ""); a.VLANNumber() != 754 || a.NetworkSpace != "PRIVATE" {
		t.Fatalf("got %+v", a)
	}
}

func TestPublicAdapterGetsTheHostPublicVLAN(t *testing.T) {
	if a := AssignVLAN(nicOnPortGroup(0), host754, "169.53.1.12"); a.VLANNumber() != 757 || a.NetworkSpace != "PUBLIC" {
		t.Fatalf("got %+v", a)
	}
	privateOnly := &HostVLAN{VLAN: 100, Source: HostVLANSourceManagement}
	if a := AssignVLAN(nicOnPortGroup(0), privateOnly, "169.53.1.12"); a.VLANNumber() != 100 || a.NetworkSpace != "PRIVATE" {
		t.Fatalf("a host with one VLAN gives it to every adapter: %+v", a)
	}
}

func TestTaggedPortGroupKeepsItsVLAN(t *testing.T) {
	a := AssignVLAN(nicOnPortGroup(200), host754, "10.11.24.200")
	if a.Status != VLANPortGroup || a.VLANNumber() != 200 || a.Source != "esxi_port_group" {
		t.Fatalf("got %+v", a)
	}
}

func TestVLAN4095GetsTheHostVLAN(t *testing.T) {
	if a := AssignVLAN(nicOnPortGroup(4095), host754, ""); a.Status != VLANHost || a.VLANNumber() != 754 {
		t.Fatalf("4095 is never shown as a VLAN: %+v", a)
	}
}

func TestUnknownHostVLAN(t *testing.T) {
	a := AssignVLAN(nicOnPortGroup(0), nil, "10.11.24.200")
	if a.Status != VLANUnknown || a.VLAN != nil || !a.NetworkValidationRequired {
		t.Fatalf("got %+v", a)
	}
	raw, _ := json.Marshal(a)
	if !strings.Contains(string(raw), `"vlan":null`) {
		t.Fatalf("json = %s", raw)
	}
}

func hostNetwork(vmkVLAN int, uplinks ...Uplink) *HostNetwork {
	devices := []string{}
	for _, uplink := range uplinks {
		devices = append(devices, uplink.Device)
	}
	return &HostNetwork{
		Uplinks:   uplinks,
		VSwitches: []VSwitch{{Name: "vSwitch0", Type: "standard", Uplinks: devices}},
		VMKernel:  []VMKernelNIC{{Device: "vmk0", PortGroup: "Management Network", VSwitch: "vSwitch0", VLANID: vmkVLAN, IP: "10.11.24.243"}},
	}
}

func cdpUplink(device string, native int) Uplink {
	return Uplink{Device: device, SwitchPorts: []SwitchPort{{Source: HostVLANSourceCDP, Switch: "SW01", Port: "Gi1/0/24", NativeVLAN: native}}}
}

func TestHostVLANFromESXi(t *testing.T) {
	if got := hostVLANFromESXi(hostNetwork(100, Uplink{Device: "vmnic0"})); got == nil || got.VLAN != 100 || got.Source != HostVLANSourceManagement {
		t.Fatalf("tagged management port group: %+v", got)
	}
	if got := hostVLANFromESXi(hostNetwork(0, cdpUplink("vmnic0", 200), cdpUplink("vmnic1", 200))); got == nil || got.VLAN != 200 || got.Source != HostVLANSourceCDP {
		t.Fatalf("untagged management, CDP native VLAN: %+v", got)
	}
	if got := hostVLANFromESXi(hostNetwork(0, cdpUplink("vmnic0", 200), cdpUplink("vmnic1", 300))); got != nil {
		t.Fatalf("uplinks disagreeing: %+v", got)
	}
	if got := hostVLANFromESXi(hostNetwork(0, cdpUplink("vmnic0", 200), Uplink{Device: "vmnic1"})); got != nil {
		t.Fatalf("an uplink without CDP: %+v", got)
	}
	if got := hostVLANFromESXi(hostNetwork(0, Uplink{Device: "vmnic0"})); got != nil {
		t.Fatalf("nothing known: %+v", got)
	}
}

func TestSwitchPortsFromCDPAndLLDP(t *testing.T) {
	ports := switchPortsFrom(types.PhysicalNicHintInfo{
		Device:              "vmnic0",
		ConnectedSwitchPort: &types.PhysicalNicCdpInfo{DevId: "SW01", PortId: "GigabitEthernet1/0/24", Vlan: 200, MgmtAddr: "10.0.0.2"},
		LldpInfo: &types.LinkLayerDiscoveryProtocolInfo{ChassisId: "00:11:22:33:44:55", PortId: "Gi1/0/24", Parameter: []types.KeyAnyValue{
			{Key: "System Name", Value: "SW01.corp"}, {Key: "Port VLAN ID", Value: int32(200)}, {Key: "VLAN Name", Value: "300"},
		}},
	})
	if len(ports) != 2 || ports[0].Source != HostVLANSourceCDP || ports[0].NativeVLAN != 200 || ports[0].Switch != "SW01" {
		t.Fatalf("cdp = %+v", ports)
	}
	if ports[1].Source != HostVLANSourceLLDP || ports[1].Switch != "SW01.corp" || ports[1].NativeVLAN != 200 {
		t.Fatalf("lldp = %+v", ports[1])
	}
}
