package rvtools

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

var now = time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)

// sheetData is one sheet of a test workbook: a header row and data rows.
// Numeric strings are written as numbers, the way RVTools stores them.
type sheetData struct {
	name string
	rows [][]any
}

func workbookBytes(t *testing.T, sheets ...sheetData) []byte {
	t.Helper()
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	for i, s := range sheets {
		if i == 0 {
			if err := f.SetSheetName("Sheet1", s.name); err != nil {
				t.Fatal(err)
			}
		} else if _, err := f.NewSheet(s.name); err != nil {
			t.Fatal(err)
		}
		for r, values := range s.rows {
			cell, _ := excelize.CoordinatesToCellName(1, r+1)
			if err := f.SetSheetRow(s.name, cell, &values); err != nil {
				t.Fatal(err)
			}
		}
	}
	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A small RVTools 4.x export: two VMs and a template on one host.
func modernExport() []sheetData {
	vmCols := []any{"VM ID", "VM UUID", "VI SDK Server"}
	head := func(cols ...any) []any { return append(append([]any{}, cols...), vmCols...) }
	return []sheetData{
		{"vInfo", [][]any{
			head("VM", "Powerstate", "Template", "CPUs", "Memory", "Provisioned MiB", "In Use MiB", "HW version", "Firmware",
				"OS according to the configuration file", "OS according to the VMware Tools", "Network #1", "Cluster", "Host", "Datacenter",
				"Creation date", "Consolidation Needed", "Config status", "Connection state"),
			{"web01", "poweredOn", "False", 4, 8192, 51200, 40960, "vmx-19", "efi", "Microsoft Windows Server 2012 (64-bit)", "Microsoft Windows Server 2012 R2 Standard",
				"VM-Net", "Prod", "esx01", "DC1", 46275.5, "False", "green", "connected", "vm-1", "uuid-1", "vc01"},
			{"db01", "poweredOff", "False", 8, 32768, 204800, 102400, "10", "bios", "Ubuntu Linux (64-bit)", "", "VM-Net", "Prod", "esx01", "DC1",
				"2026/01/15 08:00:00", "True", "yellow", "connected", "vm-2", "uuid-2", "vc01"},
			{"tmpl", "poweredOff", "True", 2, 4096, 20480, 20480, "21", "efi", "Other Linux", "", "", "Prod", "esx01", "DC1", "", "False", "green", "connected", "vm-3", "uuid-3", "vc01"},
		}},
		{"vCPU", [][]any{head("VM", "Sockets", "Cores p/s"), {"web01", 2, 2, "vm-1", "uuid-1", "vc01"}}},
		{"vDisk", [][]any{
			head("VM", "Disk", "Capacity MiB", "Thin", "Raw", "Sharing mode", "Disk Path", "Path"),
			{"web01", "Hard disk 1", 51200, "True", "False", "sharingNone", "C:\\", "[ds1] web01/web01.vmdk", "vm-1", "uuid-1", "vc01"},
			{"db01", "Hard disk 1", 102400, "False", "True", "sharingMultiWriter", "", "[ds2] db01/db01.vmdk", "vm-2", "uuid-2", "vc01"},
		}},
		{"vPartition", [][]any{
			head("VM", "Disk", "Capacity MiB", "Consumed MiB", "Free MiB", "Free %"),
			{"web01", "C:\\", 51200, 48128, 3072, 6, "vm-1", "uuid-1", "vc01"},
		}},
		{"vNetwork", [][]any{
			head("VM", "NIC label", "Adapter", "Network", "Connected", "Mac Address", "IPv4 Address"),
			{"web01", "Network adapter 1", "Vmxnet3", "VM-Net", "True", "00:50:56:AA:BB:CC", "10.0.0.5, 10.0.0.6", "vm-1", "uuid-1", "vc01"},
		}},
		{"vTools", [][]any{
			head("VM", "Tools", "Tools Version", "Upgradeable"),
			{"web01", "toolsNotRunning", "12389", "Yes", "vm-1", "uuid-1", "vc01"},
		}},
		{"vSnapshot", [][]any{
			head("VM", "Name", "Date / time", "Size MiB (total)"),
			{"web01", "before patch", "2026/10/01 10:00:00", 2048, "vm-1", "uuid-1", "vc01"},
		}},
		{"vHost", [][]any{
			{"Host", "Datacenter", "Cluster", "# CPU", "# Cores", "# Memory", "vCPUs per Core", "in Maintenance Mode", "Certificate Expiry Date", "VI SDK Server"},
			{"esx01", "DC1", "Prod", 2, 16, 262144, 5.5, "False", "2026/11/20 00:00:00", "vc01"},
		}},
		{"vDatastore", [][]any{
			{"Name", "Type", "Accessible", "Capacity MiB", "Free MiB", "Free %", "# VMs total", "# VMs", "VI SDK Server"},
			{"ds1", "VMFS", "True", 1048576, 52428, 5, 2, 1, "vc01"},
		}},
		{"vPort", [][]any{{"Host", "Port Group", "Switch", "VLAN", "VI SDK Server"}, {"esx01", "VM-Net", "vSwitch0", 120, "vc01"}}},
		{"vHealth", [][]any{{"Name", "Message", "Message type"}, {"[ds1] old.vmdk", "Possibly a Zombie vmdk file!", "Zombie"}}},
		{"vMetaData", [][]any{{"RVTools version", "xlsx creation datetime", "Server"}, {"4.8.2.1", "2026/11/02 15:23:00", "vc01"}}},
	}
}

func parse(t *testing.T, sheets ...sheetData) *Inventory {
	t.Helper()
	inv, err := Parse(bytes.NewReader(workbookBytes(t, sheets...)), "test.xlsx", now)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return inv
}

func vmNamed(t *testing.T, inv *Inventory, name string) VM {
	t.Helper()
	for _, vm := range inv.VMs {
		if vm.Name == name {
			return vm
		}
	}
	t.Fatalf("VM %s not found", name)
	return VM{}
}

func TestParsesAndJoinsSheets(t *testing.T) {
	inv := parse(t, modernExport()...)

	if len(inv.VMs) != 3 || len(inv.Hosts) != 1 || len(inv.Datastores) != 1 {
		t.Fatalf("read %d VMs, %d hosts, %d datastores", len(inv.VMs), len(inv.Hosts), len(inv.Datastores))
	}
	web := vmNamed(t, inv, "web01")
	if web.Sockets != 2 || web.CoresPerSocket != 2 || web.MemoryGB != 8 || web.ProvisionedGB != 50 || web.HWVersion != 19 {
		t.Fatalf("web01 sizing: %+v", web)
	}
	if web.CreatedAt == nil || web.CreatedAt.Format("2006-01-02") != "2026-09-10" {
		t.Fatalf("Excel serial date not read: %v", web.CreatedAt)
	}
	if len(web.Disks) != 1 || web.Disks[0].Datastore != "ds1" || web.Disks[0].GuestPaths != "C:\\" || !web.Disks[0].Thin {
		t.Fatalf("web01 disks: %+v", web.Disks)
	}
	if len(web.NICs) != 1 || web.NICs[0].MAC != "00:50:56:aa:bb:cc" || len(web.NICs[0].IPv4) != 2 {
		t.Fatalf("web01 NICs: %+v", web.NICs)
	}
	if len(web.Partitions) != 1 || web.Partitions[0].FreePercent != 6 || web.Tools == nil || web.Tools.Status != "toolsNotRunning" {
		t.Fatalf("web01 partitions/tools: %+v %+v", web.Partitions, web.Tools)
	}
	if len(web.Snapshots) != 1 || web.Snapshots[0].SizeGB != 2 {
		t.Fatalf("web01 snapshots: %+v", web.Snapshots)
	}
	db := vmNamed(t, inv, "db01")
	if db.CreatedAt == nil || db.CreatedAt.Format("2006-01-02") != "2026-01-15" || !db.ConsolidationNeeded {
		t.Fatalf("db01: text date %v, consolidation %v", db.CreatedAt, db.ConsolidationNeeded)
	}
	// RVTools' "# VMs" counts only powered-on VMs; "# VMs total" counts all.
	if ds := inv.Datastores[0]; ds.VMsTotal != 2 || ds.VMsPoweredOn != 1 {
		t.Fatalf("datastore VM counts: total %d, powered on %d; want 2 and 1", ds.VMsTotal, ds.VMsPoweredOn)
	}
	if inv.PortGroups[0].VLAN != "120" || inv.PortGroups[0].VMs != 2 {
		t.Fatalf("port group: %+v", inv.PortGroups[0])
	}
	if inv.Export.RVToolsVersion != "4.8.2.1" {
		t.Fatalf("export info: %+v", inv.Export)
	}
}

// Older RVTools versions name sizes in MB, and people export only some
// sheets; both must still import.
func TestOlderColumnNamesAndMissingSheets(t *testing.T) {
	inv := parse(t, sheetData{"vInfo", [][]any{
		{"VM", "Powerstate", "Template", "CPUs", "Memory", "Provisioned MB", "In Use MB", "VI SDK Server"},
		{"app", "poweredOn", "False", 2, 4096, 10240, 5120, "vc01"},
	}})
	app := vmNamed(t, inv, "app")
	if app.ProvisionedGB != 10 || app.InUseGB != 5 || app.MemoryGB != 4 {
		t.Fatalf("MB columns not read: %+v", app)
	}
	if len(app.Disks) != 0 || app.Disks == nil {
		t.Fatalf("disks should be an empty list, got %#v", app.Disks)
	}
	joined := strings.Join(inv.Warnings, "\n")
	for _, sheet := range []string{"vDisk", "vHost", "vDatastore"} {
		if !strings.Contains(joined, "sheet "+sheet+" is not in the export") {
			t.Errorf("no warning for missing sheet %s:\n%s", sheet, joined)
		}
	}
}

func TestThousandsSeparatorsInTextCells(t *testing.T) {
	inv := parse(t, sheetData{"vInfo", [][]any{
		{"VM", "Powerstate", "CPUs", "Memory", "VI SDK Server"},
		{"app", "poweredOn", "4", "8,192", "vc01"},
	}})
	if app := vmNamed(t, inv, "app"); app.MemoryGB != 8 || app.CPUs != 4 {
		t.Fatalf("text numbers not read: %+v", app)
	}
}

func TestRejectsWhatIsNotAnExport(t *testing.T) {
	if _, err := Parse(strings.NewReader("not a workbook"), "x.xlsx", now); err == nil {
		t.Fatal("a non-workbook was accepted")
	}
	data := workbookBytes(t, sheetData{"Budget", [][]any{{"Item", "Cost"}, {"servers", 100}}})
	_, err := Parse(bytes.NewReader(data), "budget.xlsx", now)
	if err == nil || !strings.Contains(err.Error(), "no vInfo sheet") {
		t.Fatalf("a workbook without vInfo: %v", err)
	}
}
