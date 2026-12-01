package classic_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestAccountAndCompleteInventory(t *testing.T) {
	t.Parallel()
	var vmPages atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, key, ok := r.BasicAuth()
		if !ok || user != "apikey" || key != "fixture-key" || r.Method != http.MethodGet {
			t.Error("request did not use API-key-only authentication")
		}
		if r.URL.Query().Get("objectMask") == "" || strings.Contains(r.URL.RawQuery, "fixture-key") {
			t.Error("missing object mask or credential in query")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/SoftLayer_Account/getObject.json" {
			_, _ = io.WriteString(w, `{"id":77}`)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/SoftLayer_Account/77/") && r.URL.Path != "/SoftLayer_Network_LBaaS_LoadBalancer/getAllObjects.json" {
			t.Error("inventory request did not use the supplied account")
		}
		w.Header().Set("SoftLayer-Total-Items", "1")
		var body string
		switch r.URL.Path {
		case "/SoftLayer_Account/77/getVirtualGuests.json":
			vmPages.Add(1)
			w.Header().Set("SoftLayer-Total-Items", "2")
			switch r.URL.Query().Get("resultLimit") {
			case "0,1":
				body = `[{"id":1,"accountId":77,"hostname":"vm-fixture-key","maxCpu":2,"maxMemory":4096,"primaryBackendIpAddress":"10.0.0.1","operatingSystem":{"softwareLicense":{"softwareDescription":{"name":"Linux","version":"9"}}},"networkVlans":[{"id":11}],"blockDevices":[{"diskImage":{"id":21,"capacity":1024,"units":"MB","type":{"keyName":"LOCAL"}}}]}]`
			case "1,1":
				body = `[{"id":2,"accountId":77,"hostname":"vm-b"}]`
			default:
				t.Error("unexpected VM pagination")
			}
		case "/SoftLayer_Account/77/getHardware.json":
			body = `[{"id":3,"accountId":77,"processorPhysicalCoreAmount":8,"memoryCapacity":16,"hardDrives":[{"id":22,"hardwareComponentModel":{"capacity":500}}]}]`
		case "/SoftLayer_Account/77/getNetworkVlans.json":
			if strings.Contains(r.URL.Query().Get("objectMask"), "subnet") {
				t.Error("subnets must not be requested")
			}
			body = `[{"id":11,"accountId":77,"networkSpace":"PRIVATE","subnets":[{"id":12}]}]`
		case "/SoftLayer_Account/77/getNetworkStorage.json":
			body = `[{"id":13,"accountId":77,"capacityGb":100,"nasType":"ISCSI","serviceResource":{"datacenter":{"name":"dal10"}}}]`
		case "/SoftLayer_Account/77/getRouters.json", "/SoftLayer_Account/77/getNetworkGateways.json", "/SoftLayer_Account/77/getApplicationDeliveryControllers.json", "/SoftLayer_Network_LBaaS_LoadBalancer/getAllObjects.json":
			w.Header().Set("SoftLayer-Total-Items", "0")
			body = "[]"
		default:
			t.Error("unexpected inventory endpoint")
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client(), PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	accountID, err := client.ValidateAccount(t.Context(), "fixture-key")
	if err != nil || accountID != 77 {
		t.Fatalf("account = %d, error = %v", accountID, err)
	}
	inv, err := client.CollectInventory(t.Context(), accountID, "fixture-key")
	if err != nil || len(inv.Resources) != 5 || len(inv.Categories) != 9 || vmPages.Load() != 2 || inv.CollectedAt.IsZero() {
		t.Fatalf("unexpected collection: resources=%d, categories=%d, error=%v", len(inv.Resources), len(inv.Categories), err)
	}
	for _, category := range inv.Categories {
		if !category.Complete || category.ErrorCode != "" {
			t.Errorf("category incomplete: %+v", category)
		}
	}
	vm, hardware, vlan, storage := inv.Resources[0], inv.Resources[2], inv.Resources[3], inv.Resources[4]
	if vm.Name != "vm-[REDACTED]" || vm.OS != "Linux" || vm.OSVersion != "9" || vm.CPU == nil || *vm.CPU != 2 || vm.Disks[0].CapacityGB == nil || *vm.Disks[0].CapacityGB != 1 {
		t.Fatal("VM facts were not normalized/redacted")
	}
	if hardware.MemoryMB == nil || *hardware.MemoryMB != 16384 || hardware.Disks[0].Type != "local" || len(vlan.SubnetIDs) != 0 || storage.DataCenter != "dal10" {
		t.Fatal("hardware/network/storage facts were not normalized")
	}
	data, err := json.Marshal(inv)
	if err != nil || strings.Contains(string(data), "fixture-key") {
		t.Fatal("inventory exposed API key")
	}
}

func TestInvalidInputsDoNotSendRequests(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(server.Close)
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	for _, key := range []string{"", " ", strings.Repeat("x", 4097)} {
		if _, err := client.ValidateAccount(t.Context(), key); !errors.Is(err, integrations.ErrInvalid) {
			t.Errorf("invalid key = %v", err)
		}
		if _, err := client.CollectInventory(t.Context(), 77, key); !errors.Is(err, integrations.ErrInvalid) {
			t.Errorf("invalid collection key = %v", err)
		}
	}
	if _, err := client.CollectInventory(t.Context(), 0, "fixture-key"); !errors.Is(err, integrations.ErrInvalid) || requests.Load() != 0 {
		t.Fatal("invalid input made a request or lost its category")
	}
}

func TestTimeoutAndBoundedResponse(t *testing.T) {
	t.Parallel()
	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
		t.Cleanup(server.Close)
		t.Cleanup(func() { close(release) })
		client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client(), Timeout: 100 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.Close)
		if _, err := client.ValidateAccount(t.Context(), "fixture-key"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("timeout = %v", err)
		}
	})
	t.Run("oversized body", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("x", (8<<20)+1))
		}))
		t.Cleanup(server.Close)
		client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(client.Close)
		if _, err := client.ValidateAccount(t.Context(), "fixture-key"); !errors.Is(err, integrations.ErrLimit) {
			t.Fatalf("oversized response = %v", err)
		}
	})
}
