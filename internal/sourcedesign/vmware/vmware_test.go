package vmware

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func sampleInventory() inventory.CanonicalInventory {
	inv := vmware.Inventory{
		About:       vmware.About{Name: "vc01", InstanceUUID: "vc-uuid", APIType: "VirtualCenter"},
		Datacenters: []string{"DC1", "DC2"},
		Clusters: []vmware.Cluster{
			{Name: "Prod", Datacenter: "DC1"},
			{Name: "Dev", Datacenter: "DC2"},
		},
		Hosts: []vmware.Host{
			{Name: "esx01", Datacenter: "DC1", Cluster: "Prod", Network: &vmware.HostNetwork{
				VSwitches:  []vmware.VSwitch{{Name: "vSwitch0", Type: "standard"}, {Name: "dvSwitch", Type: "distributed", UUID: "dvs-1"}},
				PortGroups: []vmware.HostPortGroup{{Name: "VM-Net", VSwitch: "vSwitch0", VLANID: 120}},
			}},
			{Name: "esx02", Datacenter: "DC2", Cluster: "Dev"},
		},
		Datastores: []vmware.Datastore{
			{Name: "ds1", Datacenter: "DC1", CapacityGB: 1000},
			{Name: "ds2", Datacenter: "DC2", CapacityGB: 500},
		},
		Networks: []vmware.Network{
			{Name: "VM-Net", Key: "network-1", Datacenter: "DC1", Type: "standard", VLANID: 120},
			{Name: "DPortGroup", Key: "dvportgroup-1", Datacenter: "DC1", Type: "distributed", VLANID: 220},
			{Name: "Dev-Net", Key: "network-2", Datacenter: "DC2", Type: "standard", VLANID: 30},
		},
		VMs: []vmware.VM{
			{Key: "vm-1", Name: "web01", NumCPU: 4, MemoryMB: 8192, GuestFullName: "Ubuntu", Host: "esx01", Cluster: "Prod", Datacenter: "DC1",
				Disks: []vmware.Disk{{Key: 2000, Label: "Hard disk 1", CapacityGB: 40, Datastore: "ds1"}},
				NICs: []vmware.NIC{
					{Key: 4000, Label: "Network adapter 1", Network: "VM-Net", NetworkKey: "network-1"},
					{Key: 4001, Label: "Network adapter 2", Network: "DPortGroup", NetworkKey: "dvportgroup-1", DVSwitchUUID: "dvs-1"},
				}},
			{Key: "vm-2", Name: "dev01", NumCPU: 2, MemoryMB: 2048, Host: "esx02", Cluster: "Dev", Datacenter: "DC2",
				Disks: []vmware.Disk{{Key: 2000, Label: "Hard disk 1", CapacityGB: 20, Datastore: "ds2"}},
				NICs:  []vmware.NIC{{Key: 4000, Label: "Network adapter 1", Network: "Dev-Net", NetworkKey: "network-2"}}},
		},
	}
	return inventory.FromVMware(inv, inventory.SourceVCenter, inventory.SourceProvenance{SourceKind: inventory.SourceVCenter}, time.Now())
}

func vmID(inv inventory.CanonicalInventory, name string) string {
	for _, vm := range inv.VMs() {
		if vm.Name == name {
			return vm.ID
		}
	}
	return ""
}

func TestBuildTopologyScopesSelectedVMsAndRelationships(t *testing.T) {
	inv := sampleInventory()
	web := vmID(inv, "web01")
	topo := BuildTopology(inv, []string{web}, nil)

	kinds := map[string]int{}
	names := map[string]bool{}
	for _, e := range topo.Entities {
		kinds[e.Kind]++
		names[e.Name] = true
	}
	for _, kind := range []string{KindVCenter, KindDatacenter, KindCluster, KindHost, KindVM, KindDisk, KindDatastore, KindSwitch, KindNetwork, KindNIC} {
		if kinds[kind] == 0 {
			t.Errorf("missing kind %s in %v", kind, kinds)
		}
	}
	if names["dev01"] || names["ds2"] || names["Dev-Net"] {
		t.Fatalf("unselected VM infrastructure leaked into topology: %v", names)
	}
	if !names["DPortGroup"] || !names["dvSwitch"] {
		t.Fatalf("distributed port group or switch missing: %v", names)
	}
	rels := map[string]int{}
	for _, r := range topo.Relationships {
		rels[r.Kind]++
	}
	for _, want := range []string{inventory.RelVMOnHost, inventory.RelVMInCluster, inventory.RelHostInCluster, inventory.RelVMUsesDatastore, inventory.RelNICOnNetwork, RelPortGroupOnSwitch} {
		if rels[want] == 0 {
			t.Errorf("missing relationship %s: %v", want, rels)
		}
	}
	if !topo.Validation.Valid {
		t.Fatalf("relationship validation failed: %+v", topo.Validation.Findings)
	}
	if len(topo.DiagramCoverage) != 1 {
		t.Fatalf("coverage = %v", topo.DiagramCoverage)
	}
}

func TestOverlayDoesNotMutateDiscoveryAndProtectsIdentity(t *testing.T) {
	inv := sampleInventory()
	before, _ := json.Marshal(inv)
	web := vmID(inv, "web01")
	var nicID string
	for _, vm := range inv.VMs() {
		if vm.ID == web {
			nicID = vm.NICs[0].ID
		}
	}
	overlay := stageagent.Overlay{
		Corrections: []stageagent.OverlayCorrection{
			{ResourceKey: Key(KindVM, web), Field: "cpu", Value: float64(8), Reason: "planning size"},
			{ResourceKey: Key(KindVM, web), Field: "memory_mib", Value: float64(16384), Reason: "planning memory"},
			{ResourceKey: Key(KindNIC, nicID), Field: "port_group", Value: "DPortGroup", Reason: "correct attachment"},
			{ResourceKey: Key(KindVM, web), Field: "name", Value: "web01-renamed", Reason: "label"},
		},
		AddedComponents: []stageagent.OverlayComponent{
			{ID: "user-switch", Kind: "switch", Name: "missing-switch", Reason: "missing switch", Relations: []stageagent.OverlayRelation{{Target: "host:" + hostID(inv, "esx01")}}},
		},
	}
	res := ApplyOverlay(inv, overlay)
	after, _ := json.Marshal(inv)
	if string(before) != string(after) {
		t.Fatal("overlay mutated the discovery inventory")
	}
	if len(res.Blockers) != 0 {
		t.Fatalf("blockers: %+v", res.Blockers)
	}
	if len(res.OverlayApplied) != 5 {
		t.Fatalf("applied = %d", len(res.OverlayApplied))
	}
	foundCompute, foundNetwork := false, false
	for _, k := range res.DependencyKeys {
		if k == "compute:"+web {
			foundCompute = true
		}
		if k == "network:"+web {
			foundNetwork = true
		}
	}
	if !foundCompute || !foundNetwork {
		t.Fatalf("dependency keys = %v", res.DependencyKeys)
	}
	topo := BuildTopology(res.Inventory, []string{web}, res.Findings)
	userSwitch := false
	for _, e := range topo.Entities {
		if e.ID == "user-switch" && e.Origin == "USER" {
			userSwitch = true
		}
		if e.ID == web && (e.CPU == nil || *e.CPU != 8 || e.Name != "web01-renamed") {
			t.Fatalf("correction not applied: %+v", e)
		}
	}
	if !userSwitch {
		t.Fatal("user-added switch missing")
	}

	idChange := ApplyOverlay(inv, stageagent.Overlay{Corrections: []stageagent.OverlayCorrection{
		{ResourceKey: Key(KindVM, web), Field: "moref", Value: "vm-99", Reason: "change id"},
	}})
	if len(idChange.Blockers) == 0 || idChange.Blockers[0].Code != "identity_change" {
		t.Fatalf("identity change was not blocked: %+v", idChange.Blockers)
	}
	if len(idChange.Findings) == 0 || idChange.Findings[0].Code != "identity_change" {
		t.Fatalf("identity-change finding missing: %+v", idChange.Findings)
	}

	badNet := ApplyOverlay(inv, stageagent.Overlay{Corrections: []stageagent.OverlayCorrection{
		{ResourceKey: Key(KindNIC, nicID), Field: "port_group", Value: "does-not-exist", Reason: "bad"},
	}})
	if len(badNet.Blockers) == 0 {
		t.Fatal("invalid network correction was accepted")
	}
}

func hostID(inv inventory.CanonicalInventory, name string) string {
	for _, e := range inv.Entities {
		if e.Kind == inventory.KindHost && e.Name == name {
			return e.ID
		}
	}
	return ""
}

func TestValidateRelationshipsFindsMissingEndpoints(t *testing.T) {
	topo := Topology{
		Entities: []Entity{{ID: "vm1", Kind: KindVM, Name: "vm1"}},
		Relationships: []Relationship{
			{From: "vm:vm1", To: "host:missing", Kind: inventory.RelVMOnHost},
		},
		SelectedVMIDs: []string{"vm1"},
	}
	res := ValidateRelationships(topo)
	if res.Valid {
		t.Fatal("missing host should block")
	}
}
