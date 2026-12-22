package revision

import "testing"

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func TestImpactSelectsDependentStages(t *testing.T) {
	nic, _ := Impact(Change{Stage: StageSourceDesign, DependencyKeys: []string{"network:vm-1"}})
	if !contains(nic, StageProfileMapping) || !contains(nic, StageTargetDesign) {
		t.Fatalf("NIC correction impact = %v", nic)
	}
	label, preserved := Impact(Change{Stage: StageSourceDesign, ChangeType: "label", DependencyKeys: []string{"label:vm-1"}})
	if contains(label, StageProfileMapping) || contains(label, StageTargetDesign) {
		t.Fatalf("label impact = %v", label)
	}
	if !contains(preserved, StageTargetDesign) {
		t.Fatalf("label preserved = %v", preserved)
	}
	target, _ := Impact(Change{Stage: StageTargetDesign, ChangeType: "subnet"})
	if contains(target, StageSourceDesign) || !contains(target, StageTargetDesign) {
		t.Fatalf("target impact = %v", target)
	}
	discovery, _ := Impact(Change{Stage: StageDiscovery})
	if !contains(discovery, StageTargetDesign) || !contains(discovery, StageSourceDesign) {
		t.Fatalf("discovery impact = %v", discovery)
	}
	visual, _ := Impact(Change{Stage: StageSourceDesign, VisualOnly: true, DependencyKeys: []string{"network:vm-1"}})
	if contains(visual, StageTargetDesign) {
		t.Fatalf("visual impact = %v", visual)
	}
}

func TestDependencyKeysFromOverlay(t *testing.T) {
	keys := DependencyKeysFromOverlay([]OverlayField{
		{ResourceKey: "nic-1", Field: "port_group"},
		{ResourceKey: "vm-1", Field: "cpu"},
		{ResourceKey: "vm-1", Field: "name"},
	})
	if !contains(keys, "network:nic-1") || !contains(keys, "compute:vm-1") || !contains(keys, "label:vm-1") {
		t.Fatalf("keys = %v", keys)
	}
}
