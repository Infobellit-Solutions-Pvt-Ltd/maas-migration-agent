package classic_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// subnetRelation matches a subnet object relation token, not fields such as sourceIpSubnetMask.
var subnetRelation = regexp.MustCompile(`(^|[\[,])subnets?([\[,\]]|$)`)

func TestNetworkServicesAndObservedAttachments(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, key, ok := r.BasicAuth()
		if !ok || username != "apikey" || key != "fixture-secret" {
			t.Error("invalid authentication")
		}
		mask := r.URL.Query().Get("objectMask")
		for _, forbidden := range []string{"password", "credential", "notes"} {
			if strings.Contains(strings.ToLower(mask), forbidden) {
				t.Errorf("unsafe mask: %s", forbidden)
			}
		}
		if subnetRelation.MatchString(strings.ToLower(mask)) {
			t.Error("subnet relation requested")
		}
		body := "[]"
		switch r.URL.Path {
		case "/SoftLayer_Account/77/getVirtualGuests.json":
			body = `[{"id":1,"hostname":"app","datacenter":{"name":"dal10"},"networkVlans":[{"id":2}],"operatingSystem":{"softwareLicense":{"softwareDescription":{"name":"Linux","version":"9"}}}}]`
		case "/SoftLayer_Account/77/getHardware.json":
			body = `[{"id":3,"datacenter":{"name":"dal10"},"networkVlans":[{"id":2}],"operatingSystem":{"softwareLicense":{"softwareDescription":{"name":"Linux","version":"9"}}}}]`
		case "/SoftLayer_Account/77/getNetworkVlans.json":
			body = `[{"id":2,"datacenter":{"name":"dal10"},"primaryRouter":{"id":4},"attachedNetworkGateway":{"id":5},"networkVlanFirewall":{"id":6,"fullyQualifiedDomainName":"firewall-fixture-secret","datacenter":{"name":"dal10"},"networkVlan":{"id":2},"networkGateway":{"id":5},"rules":[{"id":61,"orderValue":1,"action":"permit","protocol":"tcp","version":4,"status":"active","sourceIpAddress":"203.0.113.0","sourceIpSubnetMask":"255.255.255.0","sourceIpCidr":24,"destinationPortRangeStart":22,"destinationPortRangeEnd":22,"notes":"do-not-keep"}]}}]`
		case "/SoftLayer_Account/77/getRouters.json":
			body = `[{"id":4,"accountId":999,"hostname":"provider-router","datacenter":{"name":"dal10"}}]`
		case "/SoftLayer_Account/77/getNetworkGateways.json":
			body = `[{"id":5,"accountId":77,"name":"gateway","privateVlanId":2,"insideVlans":[{"networkVlanId":2}],"members":[{"id":90,"hardwareId":3}]}]`
		case "/SoftLayer_Account/77/getApplicationDeliveryControllers.json":
			body = `[{"id":7,"name":"adc","datacenter":{"name":"dal10"},"networkVlan":{"id":2}}]`
		case "/SoftLayer_Network_LBaaS_LoadBalancer/getAllObjects.json":
			body = `[{"id":8,"accountId":77,"name":"lb","datacenter":{"name":"dal10"},"members":[{"id":80,"address":"10.0.0.1","provisioningStatus":"ACTIVE"}]}]`
		case "/SoftLayer_Account/77/getNetworkStorage.json":
		default:
			t.Error("unexpected endpoint")
		}
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	inventory, err := client.CollectInventory(t.Context(), 77, "fixture-secret")
	if err != nil {
		t.Fatal(err)
	}
	if len(inventory.Categories) != 9 || len(inventory.Resources) != 8 {
		t.Fatalf("categories=%d resources=%d", len(inventory.Categories), len(inventory.Resources))
	}
	for _, category := range inventory.Categories {
		if !category.Complete {
			t.Fatalf("incomplete: %+v", category)
		}
	}
	inventory.Categories = append(inventory.Categories, classic.Category{Kind: "managed_service", Complete: true})
	canonical, err := evidence.Normalize(t.Context(), inventory, 77)
	if err != nil {
		t.Fatal(err)
	}
	findings, review, err := evidence.Evaluate(t.Context(), 77, canonical, evidence.Autonomous)
	if err != nil || review.Status != evidence.Accepted {
		t.Fatalf("review %s error %v findings %+v", review.Status, err, findings)
	}
	kinds := map[string]classic.Resource{}
	for _, r := range canonical.Resources {
		kinds[r.Kind] = r
	}
	if !kinds["router"].ProviderManaged || kinds["router"].OwnerAccountID != 999 {
		t.Fatal("router ownership was fabricated")
	}
	if kinds["gateway"].DataCenter != "dal10" || len(kinds["gateway"].Attachments) != 2 {
		t.Fatal("gateway relationships lost")
	}
	if len(kinds["load_balancer"].BackendMembers) != 1 || len(kinds["load_balancer"].Attachments) != 0 {
		t.Fatal("backend address was lost or converted into a workload edge")
	}
	data, _ := json.Marshal(canonical)
	if strings.Contains(string(data), "fixture-secret") || strings.Contains(string(data), `"kind":"subnet"`) {
		t.Fatal("secret or subnet retained")
	}
	rules := kinds["firewall"].FirewallRules
	if len(rules) != 1 || rules[0].ID != "61" || rules[0].SourceIPAddress != "203.0.113.0" || rules[0].DestinationPortStart == nil || *rules[0].DestinationPortStart != 22 {
		t.Fatalf("observed firewall rules were not retained: %+v", rules)
	}
	if strings.Contains(string(data), "do-not-keep") {
		t.Fatal("firewall rule notes retained")
	}
}

func TestNetworkCollectionErrorsRemainVisible(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "getRouters") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	inventory, err := client.CollectInventory(t.Context(), 77, "fixture-secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, category := range inventory.Categories {
		if category.Kind == "router" {
			if category.Complete || category.ErrorCode != "permission_denied" {
				t.Fatal(category)
			}
			return
		}
	}
	t.Fatal("missing router category")
}
