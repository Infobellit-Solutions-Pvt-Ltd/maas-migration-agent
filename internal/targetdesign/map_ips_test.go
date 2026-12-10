package targetdesign

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestMapIPsSequentialAndOverride(t *testing.T) {
	selected := []classic.Resource{
		{Kind: "vm", ID: "2", PrivateIP: "10.1.1.12", VLANIDs: []string{"10"}},
		{Kind: "vm", ID: "1", PrivateIP: "10.1.1.11", VLANIDs: []string{"10"}},
	}
	got := MapIPs(MapIPsArgs{
		SubnetCIDR:  "10.240.0.0/26",
		Selected:    selected,
		SelectedIDs: []string{"vm:1", "vm:2"},
		Overrides:   []IPOverride{{SourceResourceID: "vm:2", TargetIP: "10.240.0.20"}},
	})
	if len(got.Blockers) != 0 || len(got.Mappings) != 2 {
		t.Fatalf("unexpected: %+v", got)
	}
	if got.Mappings[0].SourceResourceID != "vm:1" || got.Mappings[0].Method != MethodSequential || got.Mappings[0].TargetIP != "10.240.0.4" {
		t.Fatalf("first mapping: %+v", got.Mappings[0])
	}
	if got.Mappings[1].Method != MethodOverride || got.Mappings[1].TargetIP != "10.240.0.20" {
		t.Fatalf("override mapping: %+v", got.Mappings[1])
	}
}

func TestMapIPsRejectsReservedOverride(t *testing.T) {
	got := MapIPs(MapIPsArgs{
		SubnetCIDR:  "10.240.0.0/26",
		Selected:    []classic.Resource{{Kind: "vm", ID: "1", PrivateIP: "10.1.1.11"}},
		SelectedIDs: []string{"vm:1"},
		Overrides:   []IPOverride{{SourceResourceID: "vm:1", TargetIP: "10.240.0.1"}},
	})
	if len(got.Blockers) == 0 {
		t.Fatal("expected ip_unmappable")
	}
}
