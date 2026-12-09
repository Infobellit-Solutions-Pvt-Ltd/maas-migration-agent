package sourcedesign_test

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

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
