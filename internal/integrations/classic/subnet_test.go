package classic_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

const subnetFixture = `[{"id":31,"networkIdentifier":"10.0.0.0","cidr":26,"subnetType":"PRIMARY","routingTypeKeyName":"PRIMARY","boundRouterFlag":true,"networkVlanId":2,"datacenter":{"name":"dal10"},"endPointIpAddress":{"ipAddress":"10.0.0.1"}}]`

func subnetTestServer(t *testing.T, subnetRequests *atomic.Int32, subnetMask *string) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/SoftLayer_Account/77/getSubnets.json" {
			subnetRequests.Add(1)
			*subnetMask = r.URL.Query().Get("objectMask")
			_, _ = io.WriteString(w, subnetFixture)
			return
		}
		w.Header().Set("SoftLayer-Total-Items", "0")
		_, _ = io.WriteString(w, "[]")
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSubnetCollectionIsOptIn(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	var mask string
	server := subnetTestServer(t, &requests, &mask)
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	inv, err := client.CollectInventory(t.Context(), 77, "fixture-key")
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 0 || inv.SubnetScope || len(inv.Categories) != 9 {
		t.Fatalf("default collection requested subnets: requests=%d scope=%v categories=%d", requests.Load(), inv.SubnetScope, len(inv.Categories))
	}
}

func TestSubnetCollectionWhenEnabled(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	var mask string
	server := subnetTestServer(t, &requests, &mask)
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client(), IncludeSubnets: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	inv, err := client.CollectInventory(t.Context(), 77, "fixture-key")
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || !inv.SubnetScope || len(inv.Categories) != 10 {
		t.Fatalf("requests=%d scope=%v categories=%d", requests.Load(), inv.SubnetScope, len(inv.Categories))
	}
	for _, forbidden := range []string{"password", "credential", "notes", "ipaddresses"} {
		if strings.Contains(strings.ToLower(mask), forbidden) {
			t.Fatalf("unsafe subnet mask field %q", forbidden)
		}
	}
	var subnetCategory classic.Category
	for _, category := range inv.Categories {
		if category.Kind == "subnet" {
			subnetCategory = category
		}
	}
	if !subnetCategory.Complete || subnetCategory.Count != 1 {
		t.Fatalf("subnet category = %+v", subnetCategory)
	}
	var subnet *classic.Resource
	for i := range inv.Resources {
		if inv.Resources[i].Kind == "subnet" {
			subnet = &inv.Resources[i]
		}
	}
	if subnet == nil {
		t.Fatal("subnet resource missing")
	}
	if subnet.CIDR != "10.0.0.0/26" || subnet.SubnetType != "PRIMARY" || subnet.RoutingType != "PRIMARY" || subnet.BoundRouter == nil || !*subnet.BoundRouter ||
		subnet.EndpointIP != "10.0.0.1" || subnet.DataCenter != "dal10" || subnet.AccountID != 77 || len(subnet.VLANIDs) != 1 || subnet.VLANIDs[0] != "2" {
		t.Fatalf("subnet facts = %+v", subnet)
	}
	scoped := inv.WithoutSubnets()
	if len(scoped.Categories) != 10 || !scoped.SubnetScope {
		t.Fatal("subnet-scoped snapshot lost its subnet category")
	}
}

func TestLegacySnapshotStillDropsSubnets(t *testing.T) {
	t.Parallel()
	legacy := classic.Inventory{
		Resources:  []classic.Resource{{Kind: "subnet", ID: "old", CIDR: "10.1.0.0/24"}, {Kind: "vm", ID: "1", SubnetIDs: []string{"old"}}},
		Categories: []classic.Category{{Kind: "subnet", Complete: true}, {Kind: "vm", Complete: true}},
	}
	scoped := legacy.WithoutSubnets()
	if len(scoped.Resources) != 1 || scoped.Resources[0].Kind != "vm" || len(scoped.Resources[0].SubnetIDs) != 0 || len(scoped.Categories) != 1 {
		t.Fatalf("legacy scope = %+v", scoped)
	}
}
