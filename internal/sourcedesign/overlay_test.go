package sourcedesign_test

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestTopologyForDiagramScopesNeighborhood(t *testing.T) {
	cpu, mem := 2, 4096
	full := sourcedesign.Topology{
		SelectedVMIDs: []string{"111"},
		Resources: []classic.Resource{
			{Kind: "vm", ID: "111", AccountID: 77, Name: "keep", DataCenter: "dal10", CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.0.0.1", VLANIDs: []string{"2"}},
			{Kind: "vm", ID: "222", AccountID: 77, Name: "drop", DataCenter: "dal10", CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.0.0.2", VLANIDs: []string{"9"}},
			{Kind: "vlan", ID: "2", AccountID: 77, DataCenter: "dal10", Network: "PRIVATE"},
			{Kind: "vlan", ID: "9", AccountID: 77, DataCenter: "dal10", Network: "PRIVATE"},
			{Kind: "managed_service", ID: "db", AccountID: 77, Name: "database", ManagedService: &classic.ManagedService{CloudAccountID: "a", Region: "r", CRN: "c", ServiceID: "s", Type: "service_instance"}},
		},
		Categories: []classic.Category{
			{Kind: "vm", Count: 2, Complete: true},
			{Kind: "vlan", Count: 2, Complete: true},
			{Kind: "managed_service", Count: 1, Complete: true},
		},
		Highlighted: []string{"vm:111", "vlan:2", "vm:222"},
	}
	scoped, err := sourcedesign.TopologyForDiagram(t.Context(), full)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range scoped.Resources {
		if r.ID == "222" || r.Kind == "managed_service" {
			t.Fatalf("diagram topology kept %s:%s", r.Kind, r.ID)
		}
	}
	found := false
	for _, r := range scoped.Resources {
		if r.ID == "111" {
			found = true
		}
	}
	if !found {
		t.Fatal("selected VM missing from diagram topology")
	}
}

func sampleInv() classic.Inventory {
	cpu, mem := 2, 4096
	cap := 100.0
	return classic.Inventory{
		SubnetScope: true,
		Resources: []classic.Resource{
			{Kind: "vm", ID: "111", AccountID: 77, Name: "a", OS: "Linux", OSVersion: "9",
				CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.11", VLANIDs: []string{"2"},
				Disks: []classic.Disk{{ID: "d1", CapacityGB: &cap}}},
			{Kind: "vlan", ID: "2", AccountID: 77},
			{Kind: "subnet", ID: "31", AccountID: 77, VLANIDs: []string{"2"}, CIDR: "10.10.1.0/24"},
			{Kind: "storage", ID: "8", AccountID: 77},
		},
	}
}

func TestApplyOverlayAddsStorageAndCorrection(t *testing.T) {
	inv := sampleInv()
	overlay := stageagent.Overlay{
		AddedComponents: []stageagent.OverlayComponent{{
			ID: "nas-01", Kind: "network_storage", Name: "nas-01",
			Attributes: map[string]any{"capacity_gb": 500},
			Relations:  []stageagent.OverlayRelation{{Type: "attached_to", Target: "vm:111"}},
			Reason:     "attachment is not discoverable",
		}},
		Corrections: []stageagent.OverlayCorrection{{
			ResourceKey: "vm:111", Field: "os_name", Value: "Ubuntu 20.04", Reason: "verified with owner",
		}},
	}
	res, err := sourcedesign.ApplyOverlay(t.Context(), inv, overlay, []string{"vm-111"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Blockers) != 0 {
		t.Fatalf("blockers=%+v", res.Blockers)
	}
	if len(res.OverlayApplied) != 2 {
		t.Fatalf("applied=%d", len(res.OverlayApplied))
	}
	found := false
	for _, r := range res.Inventory.Resources {
		if r.Kind == "storage" && r.ID == "nas-01" && r.Origin == sourcedesign.OriginUSER {
			found = true
		}
		if r.Kind == "vm" && r.ID == "111" {
			if r.OS != "Ubuntu 20.04" {
				t.Fatalf("os=%s", r.OS)
			}
			if r.Origin != sourcedesign.OriginUSER {
				t.Fatalf("vm origin=%s", r.Origin)
			}
		}
	}
	if !found {
		t.Fatal("missing overlay storage")
	}
	// Original inventory unchanged.
	if inv.Resources[0].OS != "Linux" {
		t.Fatal("discovery inventory mutated")
	}
}

func TestApplyOverlayRejectsIdentityAndUnknown(t *testing.T) {
	inv := sampleInv()
	res, err := sourcedesign.ApplyOverlay(t.Context(), inv, stageagent.Overlay{
		Corrections: []stageagent.OverlayCorrection{{
			ResourceKey: "vm:111", Field: "id", Value: "999", Reason: "bad",
		}},
	}, []string{"vm-111"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Blockers) == 0 || res.Blockers[0].Code != "overlay_conflict" {
		t.Fatalf("expected overlay_conflict, got %+v", res.Blockers)
	}

	res, err = sourcedesign.ApplyOverlay(t.Context(), inv, stageagent.Overlay{
		Corrections: []stageagent.OverlayCorrection{{
			ResourceKey: "vm:999", Field: "os_name", Value: "x", Reason: "missing",
		}},
	}, []string{"vm-111"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Blockers) == 0 {
		t.Fatal("expected unknown resource blocker")
	}
}

func TestStorageAttachmentUnverifiedFinding(t *testing.T) {
	inv := sampleInv()
	res, err := sourcedesign.ApplyOverlay(t.Context(), inv, stageagent.Overlay{}, []string{"vm-111"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range res.Findings {
		if f.Code == "storage_attachment_unverified" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected storage_attachment_unverified")
	}
}

func TestApplyOverlayKeepsEmptyCompleteCategories(t *testing.T) {
	inv := sampleInv()
	for _, kind := range classic.InventoryKinds() {
		n := 0
		for _, r := range inv.Resources {
			if r.Kind == kind {
				n++
			}
		}
		inv.Categories = append(inv.Categories, classic.Category{Kind: kind, Complete: true, Count: n})
	}
	inv.Categories = append(inv.Categories, classic.Category{Kind: "subnet", Complete: true, Count: 1})
	res, err := sourcedesign.ApplyOverlay(t.Context(), inv, stageagent.Overlay{}, []string{"vm-111"})
	if err != nil {
		t.Fatal(err)
	}
	byKind := map[string]classic.Category{}
	for _, c := range res.Inventory.Categories {
		byKind[c.Kind] = c
	}
	for _, kind := range []string{"adc", "load_balancer", "managed_service", "router"} {
		c, ok := byKind[kind]
		if !ok || !c.Complete || c.Count != 0 {
			t.Fatalf("%s category not preserved: ok=%v %+v", kind, ok, c)
		}
	}
	topo, err := sourcedesign.NewBuilder().Build(t.Context(), res.Inventory)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range topo.Findings {
		if f.Code == "inventory_incomplete" {
			t.Fatalf("unexpected inventory_incomplete: %+v", f)
		}
	}
}
