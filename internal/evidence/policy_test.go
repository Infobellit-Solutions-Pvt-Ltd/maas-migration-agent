package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func completeFixture() classic.Inventory {
	resources := []classic.Resource{
		{Kind: "vm", ID: "1", AccountID: 77, DataCenter: "dal10", OS: "Linux", OSVersion: "9", VLANIDs: []string{"2"}},
		{Kind: "hardware", ID: "3", AccountID: 77, DataCenter: "dal10", OS: "Linux", OSVersion: "9", VLANIDs: []string{"2"}},
		{Kind: "vlan", ID: "2", AccountID: 77, DataCenter: "dal10", SubnetIDs: []string{"4"}},
		{Kind: "subnet", ID: "4", AccountID: 77, CIDR: "10.0.0.0/24"},
		{Kind: "storage", ID: "5", AccountID: 77, DataCenter: "dal10"},
	}
	inv := classic.Inventory{Resources: resources, CollectedAt: time.Now()}
	for _, kind := range append(classic.InventoryKinds(), "subnet") {
		count := 0
		for _, r := range inv.Resources {
			if r.Kind == kind {
				count++
			}
		}
		inv.Categories = append(inv.Categories, classic.Category{Kind: kind, Complete: true, Count: count})
	}
	return inv
}
func TestNormalizeExcludesLegacySubnetsWithoutMutation(t *testing.T) {
	input := completeFixture()
	before, _ := json.Marshal(input)
	result, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("mutated original inventory")
	}
	for _, r := range result.Resources {
		if r.Kind == "subnet" || len(r.SubnetIDs) > 0 {
			t.Fatal("legacy subnet data retained")
		}
	}
	for _, c := range result.Categories {
		if c.Kind == "subnet" {
			t.Fatal("legacy subnet category retained")
		}
	}
	findings, review, err := Evaluate(t.Context(), 77, result, Autonomous)
	if err != nil || review.Status != Accepted {
		t.Fatalf("%v %+v %+v", err, review, findings)
	}
	if len(review.InputHash) != 64 || review.PolicyVersion != PolicyVersion {
		t.Fatal("unbound decision")
	}
	again, err := Normalize(t.Context(), result, 77)
	if err != nil || !reflect.DeepEqual(result, again) {
		t.Fatal("not idempotent")
	}
	_, pending, _ := Evaluate(t.Context(), 77, result, Assisted)
	if pending.Status != Pending {
		t.Fatal("assisted accepted")
	}
}
func TestStageBlockers(t *testing.T) {
	cases := []struct {
		name, code string
		change     func(*classic.Inventory)
	}{
		{"missing category", "inventory_incomplete", func(i *classic.Inventory) { i.Categories = i.Categories[:4] }},
		{"incomplete collection", "inventory_incomplete", func(i *classic.Inventory) { i.Categories[0].Complete = false }},
		{"count mismatch", "category_inconsistent", func(i *classic.Inventory) { i.Categories[0].Count = 8 }},
		{"missing os", "missing_os", func(i *classic.Inventory) { i.Resources[0].OS = "" }},
		{"missing vlan", "missing_vlan", func(i *classic.Inventory) { i.Resources[0].VLANIDs = nil }},
		{"missing reference", "missing_reference", func(i *classic.Inventory) { i.Resources[0].VLANIDs = []string{"absent"} }},
		{"unknown location", "datacenter_unknown", func(i *classic.Inventory) { i.Resources[4].DataCenter = "" }},
		{"conflicting location", "location_conflict", func(i *classic.Inventory) { i.Resources[0].DataCenter = "tor01" }},
		{"unverified account", "account_unverified", func(i *classic.Inventory) { i.Resources[4].AccountID = 0 }},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			input := completeFixture()
			tt.change(&input)
			normalized, err := Normalize(t.Context(), input, 77)
			if err != nil {
				t.Fatal(err)
			}
			findings, review, err := Evaluate(t.Context(), 77, normalized, Autonomous)
			if err != nil || review.Status != Blocked {
				t.Fatalf("not blocked %v %+v", err, review)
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
func TestInvalidInventory(t *testing.T) {
	for _, change := range []func(*classic.Inventory){
		func(i *classic.Inventory) { i.Resources[0].AccountID = 9 },
		func(i *classic.Inventory) {
			duplicate := i.Resources[0]
			duplicate.Name = "different"
			i.Resources = append(i.Resources, duplicate)
		},
		func(i *classic.Inventory) { i.Resources[0].ID = "" },
		func(i *classic.Inventory) {
			i.Categories = append(i.Categories, classic.Category{Kind: "vm", Count: 8})
		},
	} {
		input := completeFixture()
		change(&input)
		if _, err := Normalize(t.Context(), input, 77); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Normalize(ctx, completeFixture(), 77); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestCanonicalReorderedAndConcurrent(t *testing.T) {
	input := completeFixture()
	expected, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := Hash(77, expected)
	var wg sync.WaitGroup
	for seed := range 16 {
		wg.Go(func() {
			inv := completeFixture()
			random := rand.New(rand.NewSource(int64(seed)))
			random.Shuffle(len(inv.Resources), func(i, j int) { inv.Resources[i], inv.Resources[j] = inv.Resources[j], inv.Resources[i] })
			random.Shuffle(len(inv.Categories), func(i, j int) { inv.Categories[i], inv.Categories[j] = inv.Categories[j], inv.Categories[i] })
			normalized, err := Normalize(t.Context(), inv, 77)
			if err != nil {
				t.Error(err)
				return
			}
			actual, _ := Hash(77, normalized)
			if actual != hash {
				t.Error("unstable canonical facts")
			}
		})
	}
	wg.Wait()
}

func TestLegacySubnetsDoNotChangeCurrentFacts(t *testing.T) {
	input := completeFixture()
	// Invalid or incomplete legacy subnet evidence is outside the current scope.
	input.Resources[3].CIDR = "invalid"
	input.Resources[3].VLANIDs = []string{"missing"}
	for i := range input.Categories {
		if input.Categories[i].Kind == "subnet" {
			input.Categories[i].Complete = false
		}
	}
	before, _ := json.Marshal(input)
	legacy, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	current, err := Normalize(t.Context(), input.WithoutSubnets(), 77)
	if err != nil || !reflect.DeepEqual(legacy, current) {
		t.Fatal("legacy subnet data affected normalized facts")
	}
	legacyHash, err := Hash(77, legacy)
	if err != nil {
		t.Fatal(err)
	}
	currentHash, err := Hash(77, current)
	if err != nil || legacyHash != currentHash {
		t.Fatal("legacy subnet data affected the hash")
	}
	after, _ := json.Marshal(input)
	if string(before) != string(after) {
		t.Fatal("normalization mutated the caller's snapshot")
	}
}
