package inventoryfile

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestParseDiscoveryImportFixtureXLSX(t *testing.T) {
	path := filepath.Join("..", "..", "testdata", "discovery_import_fixture.xlsx")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skip("discovery_import_fixture.xlsx not present:", err)
	}
	// Overview has numeric Account ID 999001 — no override required.
	imp, err := Parse(filepath.Base(path), data, 0)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if imp.AccountID != 999001 {
		t.Fatalf("account %d", imp.AccountID)
	}
	counts := map[string]int{}
	ids := map[string]bool{}
	dcs := map[string]bool{}
	for _, r := range imp.Inventory.Resources {
		counts[r.Kind]++
		ids[r.Kind+":"+r.ID] = true
		if r.DataCenter != "" {
			dcs[r.DataCenter] = true
		}
		if r.Kind == "firewall" && r.DataCenter == "" {
			t.Fatalf("firewall %s missing datacenter", r.ID)
		}
	}
	if counts["vm"] != 2 || !ids["vm:111"] || !ids["vm:222"] {
		t.Fatalf("expected VMs 111/222, got %#v ids=%v", counts, ids)
	}
	if counts["hardware"] < 1 {
		t.Fatalf("expected bare metal, got %#v", counts)
	}
	if counts["gateway"] != 1 || counts["firewall"] != 1 {
		t.Fatalf("expected 1 gateway + 1 firewall, got %#v", counts)
	}
	if counts["vlan"] < 1 || counts["subnet"] < 1 {
		t.Fatalf("expected vlan+subnet, got %#v", counts)
	}
	if len(dcs) != 1 || !dcs["dal13"] {
		t.Fatalf("expected single DC dal13, got %#v", dcs)
	}
	if !imp.Inventory.SubnetScope {
		t.Fatal("subnet scope expected")
	}
	for _, id := range []string{"111", "222"} {
		var vm *classic.Resource
		for i := range imp.Inventory.Resources {
			if imp.Inventory.Resources[i].Kind == "vm" && imp.Inventory.Resources[i].ID == id {
				vm = &imp.Inventory.Resources[i]
				break
			}
		}
		if vm == nil || vm.OS == "" || vm.CPU == nil || vm.MemoryMB == nil || vm.PrivateIP == "" || len(vm.VLANIDs) == 0 || len(vm.Disks) == 0 {
			t.Fatalf("vm %s missing required facts: %+v", id, vm)
		}
	}
}

func TestParseLB_FWXLSX(t *testing.T) {
	path := filepath.Join("..", "..", "LB_FW_Test_Architecture_with_BareMetal_and_4x100GB_Storage (2).xlsx")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Skip("local LB/FW xlsx fixture not present:", err)
	}
	imp, err := Parse(filepath.Base(path), data, 999001)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if imp.AccountID != 999001 {
		t.Fatalf("account %d", imp.AccountID)
	}
	counts := map[string]int{}
	for _, r := range imp.Inventory.Resources {
		counts[r.Kind]++
	}
	if counts["vm"] < 1 {
		t.Fatalf("expected VMs, got %#v", counts)
	}
	if counts["hardware"] < 1 {
		t.Fatalf("expected bare metal, got %#v", counts)
	}
	if counts["gateway"] < 1 {
		t.Fatalf("expected gateway, got %#v", counts)
	}
	if counts["firewall"] < 1 {
		t.Fatalf("expected firewall, got %#v", counts)
	}
	if counts["vlan"] < 1 {
		t.Fatalf("expected vlan, got %#v", counts)
	}
	if !imp.Inventory.SubnetScope {
		t.Fatal("subnet scope expected")
	}
}

func TestParseUTF16TSV(t *testing.T) {
	plain := "Hostname\tDomain\tDatacenter\tType Attribute\tId\tOS\tPublic IP\tPrivate IP\tPublic VLAN\tPrivate VLAN\tCore Count\tMemory\tBlock Devices\n" +
		"web1\texample.com\tdal13\tVIRTUAL_GUEST\t1001\tUbuntu\t1.2.3.4\t10.0.0.5\tVLAN 100\tVLAN 200\t2\t2048\tSize = 100 GB\n\n" +
		"Gateway Name\tLocation\tPublic IP\tPrivate IP / VLAN\tManagement IP\tNAT Rules\n" +
		"gw1\tdal13\t9.9.9.9\t10.0.0.1/24 VLAN 200\t10.0.0.2\tRule 1: 10.0.0.0/24 → any\n"
	u16 := utf16.Encode([]rune(plain))
	buf := make([]byte, 2+len(u16)*2)
	buf[0], buf[1] = 0xff, 0xfe
	for i, c := range u16 {
		binary.LittleEndian.PutUint16(buf[2+i*2:], c)
	}
	imp, err := Parse("cognos.csv", buf, 42)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	counts := map[string]int{}
	for _, r := range imp.Inventory.Resources {
		counts[r.Kind]++
	}
	if counts["vm"] != 1 {
		t.Fatalf("vm count %#v", counts)
	}
	if counts["gateway"] != 1 || counts["firewall"] < 1 {
		t.Fatalf("gw/fw %#v", counts)
	}
	if counts["subnet"] < 1 {
		t.Fatalf("subnet %#v", counts)
	}
}

func TestParseJSONImport(t *testing.T) {
	raw := []byte(`{
		"schema_version":"inventory-import.v1",
		"account_id":77,
		"exported_at":"2026-01-01T00:00:00Z",
		"inventory":{"resources":[{"kind":"vm","id":"1","account_id":77,"name":"a","data_center":"dal13"}],"categories":[]}
	}`)
	imp, err := Parse("inv.json", raw, 0)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if imp.AccountID != 77 || len(imp.Inventory.Resources) != 1 {
		t.Fatalf("%+v", imp)
	}
}
