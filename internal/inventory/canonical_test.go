package inventory

import (
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/vmware"
)

func sample() vmware.Inventory {
	return vmware.Inventory{
		About:       vmware.About{Name: "vc01", InstanceUUID: "vc-uuid", APIType: "VirtualCenter"},
		Datacenters: []string{"DC1"},
		Clusters:    []vmware.Cluster{{Name: "Prod", Datacenter: "DC1"}},
		Hosts:       []vmware.Host{{Name: "esx01", Datacenter: "DC1", Cluster: "Prod", CPUCores: 16, MemoryMB: 262144}},
		Datastores:  []vmware.Datastore{{Name: "ds1", Datacenter: "DC1", CapacityGB: 1000, FreeGB: 500}},
		Networks:    []vmware.Network{{Name: "VM-Net", Key: "network-1", Datacenter: "DC1", Type: "standard", VLANID: 120}},
		VMs: []vmware.VM{
			{Key: "vm-1", Name: "web01", InstanceUUID: "uuid-1", NumCPU: 4, MemoryMB: 8192, GuestFullName: "Ubuntu 22.04", Host: "esx01", Cluster: "Prod", Datacenter: "DC1", Firmware: "efi",
				Disks: []vmware.Disk{{Key: 2000, Label: "Hard disk 1", CapacityGB: 40, Datastore: "ds1"}},
				NICs:  []vmware.NIC{{Key: 4000, Label: "Network adapter 1", Network: "VM-Net", NetworkKey: "network-1"}}},
			{Key: "vm-2", Name: "db01", InstanceUUID: "uuid-2", Host: "esx01"},
		},
	}
}

func TestFromVMwareBuildsCanonicalInventory(t *testing.T) {
	c := FromVMware(sample(), SourceVCenter, SourceProvenance{SourceKind: SourceVCenter}, time.Now())
	if c.SchemaVersion != SchemaVersion || c.Platform != PlatformVMware || c.Extensions.VMware == nil {
		t.Fatalf("canonical header: %+v", c)
	}
	vms := c.VMs()
	if len(vms) != 2 {
		t.Fatalf("vms = %d", len(vms))
	}
	var web CanonicalEntity
	for _, vm := range vms {
		if vm.Name == "web01" {
			web = vm
		}
		if vm.Name == "db01" && (vm.CPU != nil || vm.MemoryMiB != nil) {
			t.Fatalf("unknown CPU/memory became a value: %+v", vm)
		}
	}
	if web.CPU == nil || *web.CPU != 4 || len(web.Disks) != 1 || len(web.NICs) != 1 || web.NICs[0].VLANID == nil || *web.NICs[0].VLANID != 120 {
		t.Fatalf("web01 = %+v", web)
	}
	if c.Completeness != Partial {
		t.Fatalf("db01 lacks facts, completeness = %s", c.Completeness)
	}
	rels := map[string]int{}
	for _, r := range c.Relationships {
		rels[r.Type]++
	}
	for _, want := range []string{RelVMOnHost, RelVMUsesDatastore, RelNICOnNetwork} {
		if rels[want] == 0 {
			t.Errorf("missing relationship %s: %v", want, rels)
		}
	}
	for _, e := range c.Entities {
		if len(e.Provenance) == 0 {
			t.Errorf("entity %s has no provenance", e.ID)
		}
	}
}

func TestDuplicateVMIdentityIsReported(t *testing.T) {
	inv := sample()
	inv.VMs = append(inv.VMs, inv.VMs[0])
	c := FromVMware(inv, SourceRVTools, SourceProvenance{SourceKind: SourceRVTools}, time.Now())
	found := false
	for _, f := range c.Findings {
		if f.Code == "duplicate_vm" {
			found = true
		}
	}
	if !found || len(c.VMs()) != 3 {
		t.Fatalf("duplicate not kept as finding: vms=%d findings=%+v", len(c.VMs()), c.Findings)
	}
}

func TestMergeKeepsVCenterValues(t *testing.T) {
	live := FromVMware(sample(), SourceVCenter, SourceProvenance{SourceKind: SourceVCenter}, time.Now())
	rvInv := sample()
	rvInv.VMs[0].NumCPU = 8
	rvInv.VMs[1].NumCPU = 2
	rvInv.VMs[1].MemoryMB = 4096
	rvInv.VMs = append(rvInv.VMs, vmware.VM{Key: "vm-9", Name: "only-rvtools", NumCPU: 1, MemoryMB: 1024, GuestFullName: "Linux"})
	rv := FromVMware(rvInv, SourceRVTools, SourceProvenance{SourceKind: SourceRVTools}, time.Now())
	merged := Merge(live, rv)
	if merged.SourceKind != SourceMixed {
		t.Fatalf("source kind = %s", merged.SourceKind)
	}
	byName := map[string]CanonicalEntity{}
	for _, vm := range merged.VMs() {
		byName[vm.Name] = vm
	}
	if *byName["web01"].CPU != 4 {
		t.Fatalf("vCenter CPU overwritten: %d", *byName["web01"].CPU)
	}
	if byName["db01"].CPU == nil || *byName["db01"].CPU != 2 {
		t.Fatalf("RVTools-only CPU not retained: %+v", byName["db01"].CPU)
	}
	if _, ok := byName["only-rvtools"]; !ok {
		t.Fatal("RVTools-only VM dropped")
	}
	conflict := false
	for _, f := range merged.Findings {
		if f.Code == "source_conflict" {
			conflict = true
		}
	}
	if !conflict {
		t.Fatal("conflicting CPU not reported")
	}
}
