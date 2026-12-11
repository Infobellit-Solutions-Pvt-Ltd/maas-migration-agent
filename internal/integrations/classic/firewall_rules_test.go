package classic_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func firewallVLANServer(t *testing.T, vlanBody string) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := "[]"
		if r.URL.Path == "/SoftLayer_Account/77/getNetworkVlans.json" {
			body = vlanBody
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func categoryFor(inv classic.Inventory, kind string) classic.Category {
	for _, c := range inv.Categories {
		if c.Kind == kind {
			return c
		}
	}
	return classic.Category{}
}

func TestFirewallRuleLimitMarksOnlyFirewallIncomplete(t *testing.T) {
	t.Parallel()
	var rules strings.Builder
	rules.WriteString("[")
	for i := 1; i <= 1001; i++ {
		if i > 1 {
			rules.WriteString(",")
		}
		fmt.Fprintf(&rules, `{"id":%d,"action":"permit"}`, i)
	}
	rules.WriteString("]")
	server := firewallVLANServer(t, `[{"id":2,"accountId":77,"networkVlanFirewall":{"id":6,"accountId":77,"rules":`+rules.String()+`}}]`)
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	inv, err := client.CollectInventory(t.Context(), 77, "fixture-key")
	if err != nil {
		t.Fatal(err)
	}
	if c := categoryFor(inv, "firewall"); c.Complete || c.ErrorCode != "collection_limit" {
		t.Fatalf("firewall category = %+v", c)
	}
	if c := categoryFor(inv, "vlan"); !c.Complete {
		t.Fatalf("vlan category was affected by firewall rule limit: %+v", c)
	}
	for _, r := range inv.Resources {
		if r.Kind == "firewall" {
			t.Fatal("over-limit firewall was retained")
		}
	}
}

func TestDuplicateFirewallRuleIDsAreIdentityConflicts(t *testing.T) {
	t.Parallel()
	server := firewallVLANServer(t, `[{"id":2,"accountId":77,"networkVlanFirewall":{"id":6,"accountId":77,"rules":[{"id":1,"action":"permit"},{"id":1,"action":"deny"}]}}]`)
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	inv, err := client.CollectInventory(t.Context(), 77, "fixture-key")
	if err != nil {
		t.Fatal(err)
	}
	if c := categoryFor(inv, "firewall"); c.Complete || c.ErrorCode == "" {
		t.Fatalf("duplicate rule IDs must leave firewall incomplete: %+v", c)
	}
	if c := categoryFor(inv, "vlan"); !c.Complete {
		t.Fatalf("vlan category was affected: %+v", c)
	}
}
