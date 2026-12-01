package classic_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestPlacementAndNumericCapacityFixtures(t *testing.T) {
	for _, capacity := range []string{`"960"`, `960`, `"0.25"`, `0.25`, `null`, `"invalid-secret"`} {
		t.Run(capacity, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body := "[]"
				switch {
				case strings.Contains(r.URL.Path, "getHardware"):
					body = `[{"id":1,"accountId":77,"hardDrives":[{"id":8,"hardwareComponentModel":{"capacity":` + capacity + `}}]}]`
				case strings.Contains(r.URL.Path, "getNetworkVlans"):
					if !strings.Contains(r.URL.Query().Get("objectMask"), "datacenter[name]") {
						t.Error("VLAN placement not requested")
					}
					body = `[{"id":2,"accountId":77,"datacenter":{"name":"dal10"},"subnets":[{"id":3}]}]`
				case strings.Contains(r.URL.Path, "getNetworkStorage"):
					body = `[{"id":5,"accountId":77,"nasType":"NAS_CONTAINER"}]`
				}
				_, _ = w.Write([]byte(body))
			}))
			defer server.Close()
			client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			inv, err := client.CollectInventory(t.Context(), 77, "fixture-key")
			if err != nil {
				t.Fatal(err)
			}
			bad := strings.Contains(capacity, "invalid")
			hardwareCategory := inv.Categories[1]
			if bad {
				if hardwareCategory.Complete || hardwareCategory.ErrorCode != "provider_response_decode_failed" || hardwareCategory.ErrorDescription == "" {
					t.Fatalf("lost diagnostic %+v", hardwareCategory)
				}
			} else if !hardwareCategory.Complete {
				t.Fatal("numeric capacity rejected")
			}
			for _, resource := range inv.Resources {
				if resource.Kind == "vlan" && resource.DataCenter != "dal10" {
					t.Fatal("lost datacenter")
				}
				if resource.Kind == "storage" && resource.DataCenter != "" {
					t.Fatal("fabricated storage placement")
				}
				if resource.Kind == "hardware" {
					disk := resource.Disks[0]
					if capacity == "null" {
						if disk.CapacityGB != nil {
							t.Fatal("unknown became zero")
						}
					} else {
						want := 960.0
						if strings.Contains(capacity, "0.25") {
							want = 0.25
						}
						if disk.CapacityGB == nil || *disk.CapacityGB != want {
							t.Fatal("capacity changed")
						}
					}
				}
			}
			data, _ := json.Marshal(inv)
			if strings.Contains(string(data), "invalid-secret") || strings.Contains(string(data), "fixture-key") {
				t.Fatal("raw response or credential leaked")
			}
		})
	}
}
