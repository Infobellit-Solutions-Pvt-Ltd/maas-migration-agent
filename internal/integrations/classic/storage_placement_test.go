package classic_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestStorageBillingPlacement(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, service, billing, catalogue, wantDC, wantSource string
		status                                                int
		wantComplete                                          bool
		wantEvidence, wantLookups                             int
	}{
		{name: "fallback", billing: `{"id":1,"name":"untrusted label"}`, catalogue: `[{"id":1,"name":"dal10"}]`, wantDC: "dal10", wantSource: "billing_location", wantComplete: true, wantEvidence: 1, wantLookups: 1},
		{name: "agreement", service: `{"id":1,"name":"dal10"}`, billing: `{"id":1}`, catalogue: `[{"id":1,"name":"dal10"}]`, wantDC: "dal10", wantSource: "service_resource", wantComplete: true, wantEvidence: 2, wantLookups: 1},
		{name: "conflict", service: `{"id":1,"name":"dal10"}`, billing: `{"id":2}`, catalogue: `[{"id":2,"name":"tor01"}]`, wantComplete: true, wantEvidence: 2, wantLookups: 1},
		{name: "not a datacenter", billing: `{"id":99,"name":"dal10"}`, catalogue: `[{"id":1,"name":"dal10"}]`, wantComplete: true, wantLookups: 1},
		{name: "no placement", wantComplete: true},
		{name: "service only", service: `{"id":1,"name":"dal10"}`, wantDC: "dal10", wantSource: "service_resource", wantComplete: true, wantEvidence: 1},
		{name: "lookup failure preserves service", service: `{"name":"dal10"}`, billing: `{"id":1}`, status: 403, wantDC: "dal10", wantSource: "service_resource", wantEvidence: 1, wantLookups: 1},
		{name: "malformed catalogue", billing: `{"id":1}`, catalogue: `{"error":"private-provider-secret"}`, wantLookups: 1},
		{name: "null catalogue", billing: `{"id":1}`, catalogue: `null`, wantLookups: 1},
		{name: "duplicate IDs", billing: `{"id":1}`, catalogue: `[{"id":1,"name":"dal10"},{"id":1,"name":"tor01"}]`, wantLookups: 1},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var lookups atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				user, key, ok := r.BasicAuth()
				if !ok || user != "apikey" || key != "fixture-key" || r.Method != http.MethodGet {
					t.Error("incorrect authentication/method")
				}
				switch r.URL.Path {
				case "/SoftLayer_Location/getDatacenters.json":
					lookups.Add(1)
					if r.URL.Query().Get("objectMask") != "mask[id,name]" || r.URL.Query().Has("resultLimit") {
						t.Error("incorrect catalogue request")
					}
					if tt.status != 0 {
						w.WriteHeader(tt.status)
						_, _ = w.Write([]byte(`{"error":"private-provider-secret"}`))
						return
					}
					_, _ = w.Write([]byte(tt.catalogue))
				case "/SoftLayer_Account/77/getNetworkStorage.json":
					mask := r.URL.Query().Get("objectMask")
					if !strings.Contains(mask, "billingItem[location[id,name]]") || !strings.Contains(mask, "storageType[keyName]") {
						t.Error("missing storage evidence mask")
					}
					if strings.Contains(mask, "password") || strings.Contains(mask, "username") {
						t.Error("requested credentials")
					}
					// Two pages verify catalogue reuse within this collection.
					page := r.URL.Query().Get("resultLimit")
					id := 1
					if strings.HasPrefix(page, "1,") {
						id = 2
					}
					service, billing := tt.service, tt.billing
					if service == "" {
						service = "null"
					}
					if billing == "" {
						billing = "null"
					}
					w.Header().Set("SoftLayer-Total-Items", "2")
					_, _ = fmt.Fprintf(w, `[{"id":%d,"accountId":77,"nasType":"NAS_CONTAINER","storageType":{"keyName":"FILE_STORAGE_fixture-key"},"serviceResource":{"datacenter":%s},"billingItem":{"location":%s}}]`, id, service, billing)
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			}))
			defer server.Close()
			client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client(), PageSize: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			inv, err := client.CollectInventory(t.Context(), 77, "fixture-key")
			if err != nil {
				t.Fatal(err)
			}
			if len(inv.Resources) != 2 {
				t.Fatalf("retained storage count=%d, want 2", len(inv.Resources))
			}
			category := inv.Categories[3]
			if category.Complete != tt.wantComplete {
				t.Fatalf("complete=%t, want %t", category.Complete, tt.wantComplete)
			}
			if !tt.wantComplete && (category.ErrorCode != "storage_location_lookup_failed" || category.ErrorDescription == "") {
				t.Fatalf("missing safe lookup diagnostic: %+v", category)
			}
			for _, resource := range inv.Resources {
				if resource.DataCenter != tt.wantDC || resource.PlacementSource != tt.wantSource || len(resource.PlacementEvidence) != tt.wantEvidence {
					t.Fatalf("placement DC=%q source=%q evidence=%d", resource.DataCenter, resource.PlacementSource, len(resource.PlacementEvidence))
				}
			}
			if got := int(lookups.Load()); got != tt.wantLookups {
				t.Fatalf("lookup calls=%d, want %d", got, tt.wantLookups)
			}
			data, _ := json.Marshal(inv)
			if strings.Contains(string(data), "fixture-key") || strings.Contains(string(data), "private-provider-secret") || strings.Contains(string(data), "untrusted label") {
				t.Fatal("unverified or secret provider content leaked")
			}
		})
	}
}

func TestCatalogueLimit(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SoftLayer_Location/getDatacenters.json":
			locations := make([]map[string]any, 10001)
			for i := range locations {
				locations[i] = map[string]any{"id": i + 1, "name": fmt.Sprintf("dc-%d", i)}
			}
			_ = json.NewEncoder(w).Encode(locations)
		case "/SoftLayer_Account/77/getNetworkStorage.json":
			_, _ = w.Write([]byte(`[{"id":1,"billingItem":{"location":{"id":1}}}]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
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
	if len(inv.Resources) != 1 || inv.Categories[3].Complete || inv.Categories[3].ErrorCode != "storage_location_lookup_failed" {
		t.Fatal("catalogue limit did not preserve blocked inventory")
	}
}

func TestCatalogueCancellationAndTimeout(t *testing.T) {
	for _, during := range []string{"cancellation", "timeout"} {
		t.Run(during, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/SoftLayer_Location/getDatacenters.json":
					if during == "cancellation" {
						cancel()
					}
					<-r.Context().Done()
				case "/SoftLayer_Account/77/getNetworkStorage.json":
					_, _ = w.Write([]byte(`[{"id":1,"billingItem":{"location":{"id":1}}}]`))
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			}))
			defer server.Close()
			client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client(), Timeout: 250 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			inv, err := client.CollectInventory(ctx, 77, "fixture-key")
			if during == "cancellation" && !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation error=%v", err)
			}
			if during == "timeout" && err != nil {
				t.Fatal(err)
			}
			if len(inv.Resources) != 1 || len(inv.Categories) < 4 || inv.Categories[3].Complete {
				t.Fatal("lost storage after interrupted enrichment")
			}
		})
	}
}
