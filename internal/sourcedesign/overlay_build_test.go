package sourcedesign_test

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestOverlayThenBuildRender(t *testing.T) {
	cpu, mem := 2, 4096
	cap := 100.0
	inv := classic.Inventory{
		SubnetScope: true,
		Resources: []classic.Resource{
			{Kind: "vm", ID: "111", AccountID: 77, Name: "a", DataCenter: "dal10", OS: "Linux", OSVersion: "9",
				CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.11", VLANIDs: []string{"2"},
				Disks: []classic.Disk{{ID: "d1", CapacityGB: &cap}}},
			{Kind: "vm", ID: "222", AccountID: 77, Name: "b", DataCenter: "dal10", OS: "Linux", OSVersion: "9",
				CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.12", VLANIDs: []string{"2"},
				Disks: []classic.Disk{{ID: "d2", CapacityGB: &cap}}},
			{Kind: "vlan", ID: "2", AccountID: 77, DataCenter: "dal10"},
			{Kind: "subnet", ID: "31", AccountID: 77, DataCenter: "dal10", VLANIDs: []string{"2"}, CIDR: "10.10.1.0/24"},
			{Kind: "firewall", ID: "6", AccountID: 77, DataCenter: "dal10", VLANIDs: []string{"2"}},
			{Kind: "gateway", ID: "5", AccountID: 77, DataCenter: "dal10", VLANIDs: []string{"2"}},
			{Kind: "router", ID: "4", AccountID: 77, DataCenter: "dal10"},
			{Kind: "storage", ID: "8", AccountID: 77, DataCenter: "dal10"},
			{Kind: "adc", ID: "7", AccountID: 77, DataCenter: "dal10"},
			{Kind: "load_balancer", ID: "9", AccountID: 77, DataCenter: "dal10"},
			{Kind: "hardware", ID: "3", AccountID: 77, DataCenter: "dal10", OS: "Linux", OSVersion: "9", VLANIDs: []string{"2"}},
			{Kind: "managed_service", ID: "12", AccountID: 0, ManagedService: &classic.ManagedService{
				CloudAccountID: "cloud-account", CRN: "crn:service:1", Region: "us-south", ServiceID: "catalog-id", Type: "service_instance"}},
		},
	}
	counts := map[string]int{}
	for _, r := range inv.Resources {
		counts[r.Kind]++
	}
	for _, kind := range append(classic.InventoryKinds(), "subnet") {
		inv.Categories = append(inv.Categories, classic.Category{Kind: kind, Complete: true, Count: counts[kind]})
	}

	ov, err := sourcedesign.ApplyOverlay(t.Context(), inv, stageagent.Overlay{
		AddedComponents: []stageagent.OverlayComponent{{
			ID: "nas-01", Kind: "network_storage", Name: "nas-01",
			Attributes: map[string]any{"capacity_gb": 500, "datacenter": "dal10"},
			Relations:  []stageagent.OverlayRelation{{Type: "attached_to", Target: "vm:111"}},
			Reason:     "attachment is not discoverable",
		}},
	}, []string{"vm-111", "vm-222"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Blockers) > 0 {
		t.Fatalf("blockers %+v", ov.Blockers)
	}
	topo, err := sourcedesign.NewBuilder().Build(t.Context(), ov.Inventory)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	topo.Findings = append(topo.Findings, ov.Findings...)
	if err := sourcedesign.ValidateTopology(t.Context(), topo); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if _, err := drawio.NewRenderer().Render(t.Context(), topo); err != nil {
		t.Fatalf("render: %v", err)
	}
}
