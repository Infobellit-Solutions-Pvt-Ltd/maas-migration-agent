package evidence

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestCanonicalPlacementEvidence(t *testing.T) {
	t.Parallel()
	for _, conflict := range []bool{false, true} {
		t.Run(map[bool]string{false: "agreement", true: "conflict"}[conflict], func(t *testing.T) {
			t.Parallel()
			inv := completeFixture()
			storage := &inv.Resources[4]
			billingDC := "dal10"
			if conflict {
				billingDC = "tor01"
			}
			storage.PlacementEvidence = []classic.PlacementEvidence{{Source: "service_resource", DataCenter: "dal10"}, {Source: "billing_location", DataCenter: billingDC}}
			before, _ := json.Marshal(inv)
			normalized, err := Normalize(t.Context(), inv, 77)
			if err != nil {
				t.Fatal(err)
			}
			after, _ := json.Marshal(inv)
			if string(before) != string(after) {
				t.Fatal("input mutated")
			}
			findings, review, err := Evaluate(t.Context(), 77, normalized, Autonomous)
			if err != nil {
				t.Fatal(err)
			}
			if (review.Status == Blocked) != conflict {
				t.Fatal("incorrect conflict decision")
			}
			if conflict {
				found := false
				for _, f := range findings {
					if f.Code == "placement_conflict" && f.Severity == Blocker {
						found = true
					}
				}
				if !found {
					t.Fatal("conflicting evidence not identified")
				}
			}
			firstHash, _ := Hash(77, normalized)
			storage.PlacementEvidence[0], storage.PlacementEvidence[1] = storage.PlacementEvidence[1], storage.PlacementEvidence[0]
			reordered, err := Normalize(t.Context(), inv, 77)
			if err != nil {
				t.Fatal(err)
			}
			secondHash, _ := Hash(77, reordered)
			if firstHash != secondHash {
				t.Fatal("evidence order changed hash")
			}
			again, err := Normalize(t.Context(), normalized, 77)
			if err != nil || !reflect.DeepEqual(normalized, again) {
				t.Fatal("placement normalization is not idempotent")
			}
		})
	}
}
