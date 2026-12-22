package rvtools

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/vmware"
)

// vsphereExport is a small vCenter export: two VMs and a template on one
// host whose management port is tagged VLAN 10, one VM on a port group
// tagged VLAN 120 and one on an untagged port group.
func vsphereExport() []sheetData {
	ids := []any{"VM ID", "VM UUID", "VI SDK Server"}
	head := func(cols ...any) []any { return append(append([]any{}, cols...), ids...) }
	return []sheetData{
		{"vSource", [][]any{
			{"Name", "Fullname", "API type", "Version", "Build", "VI SDK Server", "VI SDK UUID"},
			{"VMware vCenter Server", "VMware vCenter Server 8.0.3 build-24022515", "VirtualCenter", "8.0.3", "24022515", "vc01", "vc-uuid-1"},
		}},
		{"vInfo", [][]any{
			head("VM", "Powerstate", "Template", "CPUs", "Memory", "In Use MiB", "HW version", "Firmware", "EFI Secure boot",
				"OS according to the configuration file", "OS according to the VMware Tools", "Guest Detailed Data", "Guest state",
				"Primary IP Address", "DNS Name", "Datacenter", "Cluster", "Host", "Annotation"),
			{"app01", "poweredOn", "False", 4, 8192, 40960, 19, "efi", "True", "Ubuntu Linux (64-bit)", "Ubuntu 22.04.5 LTS",
				"architecture='X86' bitness='64' distroName='Ubuntu'", "running", "10.0.20.5", "app01.corp.local", "DC1", "Prod", "esx01", "web tier", "vm-1", "uuid-1", "vc01"},
			{"db01", "poweredOn", "False", 8, 16384, 102400, 14, "bios", "False", "Microsoft Windows Server 2019 (64-bit)", "",
				"", "notRunning", "", "", "DC1", "Prod", "esx01", "", "vm-2", "uuid-2", "vc01"},
			{"tmpl01", "poweredOff", "True", 2, 4096, 20480, 21, "efi", "False", "Other Linux (64-bit)", "", "", "notRunning", "", "", "DC1", "Prod", "esx01", "", "vm-3", "uuid-3", "vc01"},
		}},
		{"vDisk", [][]any{
			head("VM", "Disk", "Disk Key", "Capacity MiB", "Thin", "Raw", "Sharing mode", "Controller", "Label", "Unit #", "Path"),
			{"app01", "Hard disk 1", 2000, 40960, "True", "False", "sharingNone", "VMware paravirtual SCSI", "SCSI controller 0", 0, "[ds1] app01/app01.vmdk", "vm-1", "uuid-1", "vc01"},
			{"db01", "Hard disk 1", 2000, 61440, "False", "False", "sharingNone", "LSI Logic SAS", "SCSI controller 0", 0, "[ds1] db01/db01.vmdk", "vm-2", "uuid-2", "vc01"},
			{"db01", "Hard disk 2", 2001, 102400, "False", "False", "sharingMultiWriter", "LSI Logic SAS", "SCSI controller 1", 0, "[ds1] db01/db01_1.vmdk", "vm-2", "uuid-2", "vc01"},
		}},
		{"vNetwork", [][]any{
			head("VM", "NIC label", "Adapter", "Network", "Connected", "Mac Address", "IPv4 Address"),
			{"app01", "Network adapter 1", "Vmxnet3", "App-120", "True", "00:50:56:00:00:01", "10.0.20.5", "vm-1", "uuid-1", "vc01"},
			{"db01", "Network adapter 1", "E1000E", "VM Network", "True", "00:50:56:00:00:02", "", "vm-2", "uuid-2", "vc01"},
		}},
		{"vTools", [][]any{
			head("VM", "Tools", "Tools Version"),
			{"app01", "toolsOk", "12389", "vm-1", "uuid-1", "vc01"},
			{"db01", "toolsNotRunning", "11365", "vm-2", "uuid-2", "vc01"},
		}},
		{"vSnapshot", [][]any{
			head("VM", "Name", "Date / time", "Size MiB (total)"),
			{"db01", "before upgrade", "2026/09/01 10:00:00", 4096, "vm-2", "uuid-2", "vc01"},
		}},
		{"vHost", [][]any{
			{"Host", "Datacenter", "Cluster", "# CPU", "Cores per CPU", "# Cores", "HT Active", "# Memory", "Speed", "CPU Model", "Vendor", "Model", "ESX Version", "# VMs total", "VI SDK Server"},
			{"esx01", "DC1", "Prod", 2, 10, 20, "True", 393216, 2200, "Intel(R) Xeon(R) Silver 4210", "Lenovo", "SR630", "VMware ESXi 8.0.3 build-24022515", 3, "vc01"},
		}},
		{"vCluster", [][]any{{"Name", "NumHosts", "HA enabled", "DRS enabled", "VI SDK Server"}, {"Prod", 1, "True", "False", "vc01"}}},
		{"vDatastore", [][]any{{"Name", "Type", "Accessible", "Capacity MiB", "Free MiB", "VI SDK Server"}, {"ds1", "VMFS", "True", 1048576, 524288, "vc01"}}},
		{"vNIC", [][]any{{"Host", "Network Device", "Driver", "Speed", "MAC", "Switch"}, {"esx01", "vmnic0", "i40en", 10000, "3C:FD:FE:00:00:01", "vSwitch0"}}},
		{"vSwitch", [][]any{{"Host", "Switch", "# Ports", "MTU"}, {"esx01", "vSwitch0", 7680, 9000}}},
		{"vPort", [][]any{
			{"Host", "Port Group", "Switch", "VLAN", "VI SDK Server"},
			{"esx01", "App-120", "vSwitch0", 120, "vc01"},
			{"esx01", "VM Network", "vSwitch0", 0, "vc01"},
			{"esx01", "Management Network", "vSwitch0", 10, "vc01"},
		}},
		{"vSC_VMK", [][]any{
			{"Host", "Port Group", "Device", "Mac Address", "IP Address", "Subnet mask"},
			{"esx01", "Management Network", "vmk0", "3C:FD:FE:00:00:01", "10.0.10.11", "255.255.255.0"},
		}},
	}
}

func toVSphere(t *testing.T, sheets ...sheetData) vmware.Inventory {
	t.Helper()
	out, err := ToVSphere(parse(t, sheets...))
	if err != nil {
		t.Fatalf("to vSphere: %v", err)
	}
	return out
}

func TestToVSphereBuildsTheLiveInventoryShape(t *testing.T) {
	inv := toVSphere(t, vsphereExport()...)
	if inv.Method != vmware.MethodRVTools || inv.About.InstanceUUID != "vc-uuid-1" || !inv.About.IsVCenter() {
		t.Fatalf("about/method: %+v %q", inv.About, inv.Method)
	}
	if len(inv.VMs) != 3 || len(inv.Hosts) != 1 || len(inv.Datastores) != 1 || len(inv.Clusters) != 1 || inv.Datacenters[0] != "DC1" {
		t.Fatalf("inventory sizes: %d VMs %d hosts %d datastores %d clusters %v", len(inv.VMs), len(inv.Hosts), len(inv.Datastores), len(inv.Clusters), inv.Datacenters)
	}
	host := inv.Hosts[0]
	if host.Version != "8.0.3" || host.Build != "24022515" || host.CPUThreads != 40 || host.MemoryMB != 393216 {
		t.Fatalf("host: %+v", host)
	}
	if host.VLAN == nil || host.VLAN.VLAN != 10 {
		t.Fatalf("host VLAN from the management port group: %+v", host.VLAN)
	}
	if n := host.Network; n == nil || len(n.Uplinks) != 1 || n.Uplinks[0].MAC != "3c:fd:fe:00:00:01" || len(n.VMKernel) != 1 || n.VMKernel[0].VLANID != 10 {
		t.Fatalf("host network: %+v", host.Network)
	}

	var app, db vmware.VM
	for _, vm := range inv.VMs {
		switch vm.Name {
		case "app01":
			app = vm
		case "db01":
			db = vm
		}
	}
	if app.Architecture != "x86_64" || app.HardwareVersion != "vmx-19" || app.ToolsRunningStatus != "guestToolsRunning" || app.GuestFullName != "Ubuntu 22.04.5 LTS" {
		t.Fatalf("app01: %+v", app)
	}
	if len(app.NICs) != 1 || app.NICs[0].Path == nil || app.NICs[0].Path.VLANID != 120 || app.NICs[0].AdapterType != "vmxnet3" {
		t.Fatalf("app01 NIC: %+v", app.NICs)
	}
	if len(db.Disks) != 2 || db.Disks[1].Controller != "scsi" || db.Disks[1].ControllerBus != 1 || !db.Disks[1].IsShared() || db.SnapshotCount != 1 {
		t.Fatalf("db01 disks/snapshots: %+v %d", db.Disks, db.SnapshotCount)
	}
	if db.ToolsRunningStatus != "guestToolsNotRunning" || db.Architecture != "x86_64" {
		t.Fatalf("db01 tools/arch: %q %q", db.ToolsRunningStatus, db.Architecture)
	}
}

func TestImportedDisksKeepSharingAndSnapshots(t *testing.T) {
	inv := toVSphere(t, vsphereExport()...)
	for _, vm := range inv.VMs {
		if vm.Name != "db01" {
			continue
		}
		if len(vm.Disks) != 2 || !vm.Disks[1].IsShared() || vm.SnapshotCount != 1 {
			t.Fatalf("db01 disks/snapshots: %+v %d", vm.Disks, vm.SnapshotCount)
		}
	}
}

func TestExportOfSeveralVCentersIsRefused(t *testing.T) {
	_, err := ToVSphere(parse(t, sheetData{"vInfo", [][]any{
		{"VM", "Powerstate", "VM ID", "VI SDK Server"},
		{"a", "poweredOn", "vm-1", "vc01"},
		{"b", "poweredOn", "vm-1", "vc02"},
	}}))
	if err == nil || !strings.Contains(err.Error(), "2 vCenters") {
		t.Fatalf("expected a refusal naming 2 vCenters, got %v", err)
	}
}

func TestVLANCells(t *testing.T) {
	cases := map[string]vmware.Network{
		"120":            {VLANID: 120},
		"4095":           {Trunk: true},
		"0-4094":         {Trunk: true, TrunkRanges: "0-4094"},
		"Private VLAN 7": {VLANID: 7, PrivateVLAN: true},
	}
	for cell, want := range cases {
		var got vmware.Network
		applyVLAN(&got, cell)
		if got.VLANID != want.VLANID || got.Trunk != want.Trunk || got.TrunkRanges != want.TrunkRanges || got.PrivateVLAN != want.PrivateVLAN {
			t.Errorf("%q: got %+v", cell, got)
		}
	}
}

// TestRealExport reads a real RVTools export when RVTOOLS_SAMPLE names one.
// Exports describe customer infrastructure, so none is kept in the repository.
func TestRealExport(t *testing.T) {
	path := os.Getenv("RVTOOLS_SAMPLE")
	if path == "" {
		t.Skip("set RVTOOLS_SAMPLE to an RVTools .xlsx to run")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	inv, err := Parse(bytes.NewReader(data), filepath.Base(path), now)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	vsphere, err := ToVSphere(inv)
	if err != nil {
		t.Fatalf("to vSphere: %v", err)
	}
	t.Logf("%s: %d VMs, %d hosts, %d datastores, %d read warnings, RVTools %s", inv.File, len(vsphere.VMs), len(vsphere.Hosts), len(vsphere.Datastores), len(inv.Warnings), inv.Export.RVToolsVersion)
}
