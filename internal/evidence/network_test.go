package evidence

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func networkFixture() classic.Inventory {
	inv := completeFixture().WithoutSubnets()
	inv.Resources = append(inv.Resources,
		classic.Resource{Kind: "gateway", ID: "10", AccountID: 77, VLANIDs: []string{"2"}, Attachments: []classic.ResourceReference{{Kind: "hardware", ID: "3", Relation: "gateway_member"}}},
		classic.Resource{Kind: "firewall", ID: "11", AccountID: 77, Attachments: []classic.ResourceReference{{Kind: "gateway", ID: "10", Relation: "firewall_gateway"}}},
		classic.Resource{Kind: "managed_service", ID: "12", ManagedService: &classic.ManagedService{CloudAccountID: "cloud-account", CRN: "crn-service", Region: "global", ServiceID: "catalog-id", Type: "service_instance"}},
	)
	for i := range inv.Categories {
		category := &inv.Categories[i]
		category.Count = 0
		for _, r := range inv.Resources {
			if r.Kind == category.Kind {
				category.Count++
			}
		}
	}
	return inv
}

func TestNetworkPlacementRecomputedAndCanonical(t *testing.T) {
	input := networkFixture()
	before, _ := json.Marshal(input)
	normalized, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("normalization mutated input")
	}
	findings, review, err := Evaluate(t.Context(), 77, normalized, Autonomous)
	if err != nil || review.Status != Accepted {
		t.Fatalf("review %s findings %+v err %v", review.Status, findings, err)
	}
	for _, r := range normalized.Resources {
		if (r.Kind == "gateway" || r.Kind == "firewall") && (r.DataCenter != "dal10" || r.PlacementSource != "observed_relationship") {
			t.Fatal("placement not derived")
		}
		if r.Kind == "managed_service" && r.DataCenter != "" {
			t.Fatal("region became datacenter")
		}
	}
	repeated, err := Normalize(t.Context(), normalized, 77)
	if err != nil || !reflect.DeepEqual(repeated, normalized) {
		t.Fatal("normalization is not idempotent")
	}
	for i, j := 0, len(input.Resources)-1; i < j; i, j = i+1, j-1 {
		input.Resources[i], input.Resources[j] = input.Resources[j], input.Resources[i]
	}
	reordered, err := Normalize(t.Context(), input, 77)
	if err != nil || !reflect.DeepEqual(reordered, normalized) {
		t.Fatal("resource order changed normalized facts")
	}

}

func TestNetworkEvidenceFailures(t *testing.T) {
	cases := []struct {
		name, code string
		invalid    bool
		change     func(*classic.Inventory)
	}{
		{name: "conflicting placement", code: "placement_conflict", change: func(i *classic.Inventory) { i.Resources[1].DataCenter = "tor01" }},
		{name: "unresolved attachment", code: "missing_reference", change: func(i *classic.Inventory) { i.Resources[4].Attachments[0].ID = "missing" }},
		{name: "service region unknown", code: "service_region_unknown", change: func(i *classic.Inventory) { i.Resources[6].ManagedService.Region = "" }},
		{name: "service account missing", invalid: true, change: func(i *classic.Inventory) { i.Resources[6].ManagedService.CloudAccountID = "" }},
		{name: "service mislabeled datacenter", invalid: true, change: func(i *classic.Inventory) { i.Resources[6].DataCenter = "us-south" }},
		{name: "invented relation", invalid: true, change: func(i *classic.Inventory) { i.Resources[4].Attachments[0].Relation = "traffic_route" }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			input := networkFixture()
			tt.change(&input)
			before, _ := json.Marshal(input)
			canonical, err := Normalize(t.Context(), input, 77)
			after, _ := json.Marshal(input)
			if string(before) != string(after) {
				t.Fatal("input changed")
			}
			if tt.invalid {
				if !errors.Is(err, ErrInvalid) {
					t.Fatal("invalid facts accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			findings, review, err := Evaluate(t.Context(), 77, canonical, Autonomous)
			if err != nil || review.Status != Blocked {
				t.Fatal("evidence failure accepted")
			}
			found := false
			for _, f := range findings {
				if f.Code == tt.code && f.Severity == Blocker {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing %s", tt.code)
			}
		})
	}
}
