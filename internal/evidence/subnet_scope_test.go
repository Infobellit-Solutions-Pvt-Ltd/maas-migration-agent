package evidence

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func scopedSubnetFixture() classic.Inventory {
	inv := completeFixture()
	inv.SubnetScope = true
	for i := range inv.Resources {
		if inv.Resources[i].Kind == "subnet" {
			inv.Resources[i].DataCenter = "dal10"
			inv.Resources[i].VLANIDs = []string{"2"}
			inv.Resources[i].SubnetType = "PRIMARY"
			inv.Resources[i].RoutingType = "PRIMARY"
		}
	}
	return inv
}

func hasFinding(findings []Finding, code, severity string) bool {
	for _, f := range findings {
		if f.Code == code && f.Severity == severity {
			return true
		}
	}
	return false
}

func TestSubnetScopeKeepsCompleteSubnets(t *testing.T) {
	result, err := Normalize(t.Context(), scopedSubnetFixture(), 77)
	if err != nil {
		t.Fatal(err)
	}
	if !result.SubnetScope {
		t.Fatal("subnet scope lost during normalization")
	}
	found := false
	for _, r := range result.Resources {
		if r.Kind == "subnet" {
			found = true
		}
	}
	if !found {
		t.Fatal("subnet facts dropped from a subnet-scoped snapshot")
	}
	findings, review, err := Evaluate(t.Context(), 77, result, Autonomous)
	if err != nil || review.Status != Accepted {
		t.Fatalf("review=%s error=%v findings=%+v", review.Status, err, findings)
	}
}

func TestSubnetScopeRequiresCompleteSubnetCategory(t *testing.T) {
	input := scopedSubnetFixture()
	kept := input.Categories[:0]
	for _, c := range input.Categories {
		if c.Kind != "subnet" {
			kept = append(kept, c)
		}
	}
	input.Categories = kept
	result, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	findings, review, err := Evaluate(t.Context(), 77, result, Autonomous)
	if err != nil || review.Status != Blocked || !hasFinding(findings, "inventory_incomplete", Blocker) {
		t.Fatalf("missing subnet category must block: review=%s error=%v", review.Status, err)
	}
}

func TestSubnetWithoutVLANBlocks(t *testing.T) {
	input := scopedSubnetFixture()
	for i := range input.Resources {
		if input.Resources[i].Kind == "subnet" {
			input.Resources[i].VLANIDs = nil
		}
	}
	result, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	findings, review, err := Evaluate(t.Context(), 77, result, Autonomous)
	if err != nil || review.Status != Blocked || !hasFinding(findings, "missing_vlan", Blocker) {
		t.Fatalf("subnet without VLAN must block: review=%s error=%v", review.Status, err)
	}
}
