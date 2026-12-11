package discovery

import (
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestServiceRetainsSubnetsOnlyForSubnetScopedCollection(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	inventory := fixture()
	inventory.SubnetScope = true
	var vlan classic.Resource
	resources := []classic.Resource{}
	for _, r := range inventory.Resources {
		if r.Kind == "vlan" && vlan.ID == "" {
			vlan = r
		}
		if r.Kind != "subnet" {
			resources = append(resources, r)
		}
	}
	if vlan.ID == "" {
		t.Fatal("fixture has no VLAN")
	}
	inventory.Resources = append(resources, classic.Resource{Kind: "subnet", ID: "31", AccountID: 77, DataCenter: vlan.DataCenter, VLANIDs: []string{vlan.ID}, CIDR: "10.0.0.0/26", SubnetType: "PRIMARY", RoutingType: "PRIMARY"})
	categories := []classic.Category{}
	for _, c := range inventory.Categories {
		if c.Kind != "subnet" {
			categories = append(categories, c)
		}
	}
	inventory.Categories = append(categories, classic.Category{Kind: "subnet", Complete: true, Count: 1})

	service, err := NewService(Dependencies{Classic: &fakeClassic{inventory: inventory}, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Timeout: time.Minute, Mode: evidence.Autonomous})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Discover(t.Context(), "fixture-key")
	if err != nil || !result.Inventory.SubnetScope || result.Review.Status != evidence.Accepted {
		t.Fatalf("scoped discovery: status=%s error=%v scope=%v findings=%+v", result.Review.Status, err, result.Inventory.SubnetScope, result.Findings)
	}
	found := false
	for _, r := range result.Inventory.Resources {
		if r.Kind == "subnet" && r.CIDR == "10.0.0.0/26" {
			found = true
		}
	}
	if !found {
		t.Fatal("subnet fact missing from subnet-scoped discovery result")
	}
}
