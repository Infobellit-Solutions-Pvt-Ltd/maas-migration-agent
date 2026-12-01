package evidence

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func lunFixture() classic.Inventory {
	inv := completeFixture()
	inv.Resources[4] = classic.Resource{Kind: "storage", ID: "5", AccountID: 77, StorageType: "BLOCK_STORAGE_CONTAINER", Network: "NAS_CONTAINER", StorageVolumeIDs: []string{"6", "7"}}
	inv.Resources = append(inv.Resources, classic.Resource{Kind: "storage", ID: "6", AccountID: 77, DataCenter: "dal10", Network: "ISCSI"}, classic.Resource{Kind: "storage", ID: "7", AccountID: 77, DataCenter: "dal10", Network: "ISCSI"})
	for i := range inv.Categories {
		if inv.Categories[i].Kind == "storage" {
			inv.Categories[i].Count = 3
		}
	}
	return inv
}
func TestContainerPlacementFromAllLUNs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		change   func(*classic.Inventory)
		accepted bool
	}{
		{name: "all agree", change: func(*classic.Inventory) {}, accepted: true},
		{name: "missing LUN", change: func(i *classic.Inventory) { i.Resources[4].StorageVolumeIDs = []string{"missing"} }},
		{name: "unknown LUN placement", change: func(i *classic.Inventory) { i.Resources[5].DataCenter = "" }},
		{name: "conflicting LUN placement", change: func(i *classic.Inventory) { i.Resources[5].DataCenter = "tor01" }},
		{name: "unverified account", change: func(i *classic.Inventory) { i.Resources[5].AccountID = 0 }},
		{name: "container is not a LUN", change: func(i *classic.Inventory) { i.Resources[5].StorageType = "BLOCK_STORAGE_CONTAINER" }},
		{name: "cycle", change: func(i *classic.Inventory) { i.Resources[5].StorageVolumeIDs = []string{"5"} }},
		{name: "forged derived evidence", change: func(i *classic.Inventory) {
			i.Resources[4].StorageVolumeIDs = []string{"missing"}
			i.Resources[4].DataCenter = "dal10"
			i.Resources[4].PlacementSource = "iscsi_lun"
			i.Resources[4].PlacementEvidence = []classic.PlacementEvidence{{Source: "iscsi_lun", ResourceID: "missing", DataCenter: "dal10"}}
		}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			input := lunFixture()
			tt.change(&input)
			before, _ := json.Marshal(input)
			normalized, err := Normalize(t.Context(), input, 77)
			if err != nil {
				t.Fatal(err)
			}
			findings, review, err := Evaluate(t.Context(), 77, normalized, Autonomous)
			if err != nil {
				t.Fatal(err)
			}
			if got := review.Status == Accepted; got != tt.accepted {
				t.Fatalf("accepted=%t want=%t findings=%+v", got, tt.accepted, findings)
			}
			after, _ := json.Marshal(input)
			if string(before) != string(after) {
				t.Fatal("input mutated")
			}
			again, err := Normalize(t.Context(), normalized, 77)
			if err != nil || !reflect.DeepEqual(normalized, again) {
				t.Fatal("LUN provenance is not idempotent", err)
			}
			if tt.accepted {
				var container classic.Resource
				for _, r := range normalized.Resources {
					if r.ID == "5" && r.Kind == "storage" {
						container = r
					}
				}
				if container.DataCenter != "dal10" || container.PlacementSource != "iscsi_lun" || len(container.PlacementEvidence) != 2 {
					t.Fatal("missing per-LUN provenance")
				}
				input.Resources[4].StorageVolumeIDs = []string{"7", "6"}
				reordered, err := Normalize(t.Context(), input, 77)
				if err != nil {
					t.Fatal(err)
				}
				a, _ := Hash(77, normalized)
				b, _ := Hash(77, reordered)
				if a != b {
					t.Fatal("LUN ordering changed hash")
				}
			}
		})
	}
}
func TestBlockerSummaryRedactsUnknownCodes(t *testing.T) {
	t.Parallel()
	summary := BlockerSummary([]Finding{{Code: "missing_vlan", Severity: Blocker}, {Code: "missing_vlan", Severity: Blocker}, {Code: "secret-value", Severity: Blocker}, {Code: "datacenter_unknown", Severity: Warning}})
	if summary != "missing_vlan=2, other=1" {
		t.Fatal(summary)
	}
}
