package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/api"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

type fakeClassicAPI struct{ inv classic.Inventory }

func (f fakeClassicAPI) ValidateAccount(context.Context, string) (int64, error) { return 77, nil }
func (f fakeClassicAPI) CollectInventory(context.Context, int64, string) (classic.Inventory, error) {
	return f.inv, nil
}

type fakeManagedAPI struct{}

func (fakeManagedAPI) CollectInventory(context.Context, string) (classic.Inventory, error) {
	return classic.Inventory{}, nil
}

func intP(v int) *int          { return &v }
func f64p(v float64) *float64  { return &v }

func richInv() classic.Inventory {
	cpu, mem := 2, 4096
	inv := classic.Inventory{
		SubnetScope: true,
		Resources: []classic.Resource{
			{Kind: "vm", ID: "111", AccountID: 77, Name: "a", DataCenter: "dal10", OS: "Linux", OSVersion: "9",
				CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.11", VLANIDs: []string{"2"},
				Disks: []classic.Disk{{ID: "d1", CapacityGB: f64p(100)}}},
			{Kind: "vm", ID: "222", AccountID: 77, Name: "b", DataCenter: "dal10", OS: "Linux", OSVersion: "9",
				CPU: &cpu, MemoryMB: &mem, PrivateIP: "10.10.1.12", VLANIDs: []string{"2"},
				Disks: []classic.Disk{{ID: "d2", CapacityGB: f64p(100)}}},
			{Kind: "vlan", ID: "2", AccountID: 77, DataCenter: "dal10"},
			{Kind: "subnet", ID: "31", AccountID: 77, DataCenter: "dal10", VLANIDs: []string{"2"}, CIDR: "10.10.1.0/24"},
			{Kind: "firewall", ID: "6", AccountID: 77, DataCenter: "dal10", VLANIDs: []string{"2"},
				FirewallRules: []classic.FirewallRule{{ID: "61", Action: "permit", Protocol: "tcp", Status: "active",
					SourceIPAddress: "10.10.1.11", DestinationIPAddress: "10.10.1.12", DestinationPortStart: intP(8080), DestinationPortEnd: intP(8080)}}},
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
	return inv
}

func TestSourceDesignAPIRunAndCompanion(t *testing.T) {
	mem := store.NewMemory()
	agent, err := discovery.NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	orch, _, _, _, _, _ := orchestrator.WireOrchestration(mem, toolgateway.DiscoveryDeps{
		Classic: fakeClassicAPI{inv: richInv()}, Managed: fakeManagedAPI{}, Analyzer: agent,
		Resolve: func(context.Context, string) (string, error) { return "k", nil },
	}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	srv := api.NewServer(mem, orch)

	tenant := postJSON(t, srv, "POST", "/v1/tenants", "", "", map[string]string{"role": "Tenant Administrator"})
	tenantID, userID := tenant["tenant_id"].(string), tenant["user_id"].(string)
	projectID := uuid.NewString()
	postJSON(t, srv, "POST", "/v1/projects", tenantID, userID, map[string]any{
		"id": projectID, "name": "p", "execution_mode": stageagent.ModeGuided,
		"account_ref": "acct", "account_id": 77, "source_vm_ids": []string{"vm-111", "vm-222"},
	})

	// Supply communication then run discovery + approve.
	st := getJSON(t, srv, "/v1/projects/"+projectID+"/stages/discovery", tenantID, userID)
	latest := st["latest_input_artifact_id"].(string)
	art := mustGetArt(t, mem, tenantID, latest)
	postJSON(t, srv, "PUT", "/v1/projects/"+projectID+"/stages/discovery/input", tenantID, userID, map[string]any{
		"expected_stage_version": int(st["state_version"].(float64)),
		"base_artifact_version":  art.Version,
		"patch": map[string]any{"communication_inputs": []map[string]any{
			{"from": "vm-111", "to": "vm-222", "protocol": "tcp", "port": 8080, "purpose": "api"},
		}},
		"reason": "flows",
	})
	run := postJSON(t, srv, "POST", "/v1/projects/"+projectID+"/stages/discovery/run", tenantID, userID, map[string]any{})
	discArtID := run["output_artifact_id"].(string)
	discArt := mustGetArt(t, mem, tenantID, discArtID)
	postJSON(t, srv, "POST", "/v1/projects/"+projectID+"/stages/discovery/approve", tenantID, userID, map[string]any{
		"artifact_id": discArt.ID, "artifact_version": discArt.Version, "artifact_sha256": discArt.SHA256,
	})

	sdRun := postJSON(t, srv, "POST", "/v1/projects/"+projectID+"/stages/source_design/run", tenantID, userID, map[string]any{})
	if sdRun["validation_verdict"] != stageagent.VerdictAccepted {
		t.Fatalf("sd run=%+v", sdRun)
	}
	eid := sdRun["execution_id"].(string)

	req := httptest.NewRequest("GET", "/v1/projects/"+projectID+"/stages/source_design/executions/"+eid+"/result?companion=diagram", nil)
	req.Header.Set(api.HeaderTenantID, tenantID)
	req.Header.Set(api.HeaderUserID, userID)
	rr := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("diagram status=%d body=%s", rr.Code, rr.Body.String())
	}
	if !bytes.Contains(rr.Body.Bytes(), []byte("mxfile")) && !bytes.Contains(rr.Body.Bytes(), []byte("mxGraphModel")) && rr.Body.Len() == 0 {
		t.Fatalf("empty diagram body")
	}

	edited := []byte(`<?xml version="1.0"?><mxfile><diagram id="u"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="x" value="ui-replaced" vertex="1" parent="1"/></root></mxGraphModel></diagram></mxfile>`)
	req = httptest.NewRequest("PUT", "/v1/projects/"+projectID+"/stages/source_design/diagram?reason=test", bytes.NewReader(edited))
	req.Header.Set(api.HeaderTenantID, tenantID)
	req.Header.Set(api.HeaderUserID, userID)
	req.Header.Set("Content-Type", "application/xml")
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("replace diagram status=%d body=%s", rr.Code, rr.Body.String())
	}
	var replaced map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &replaced)
	if replaced["diagram_artifact_id"] == nil {
		t.Fatalf("missing diagram_artifact_id: %+v", replaced)
	}
	req = httptest.NewRequest("GET", "/v1/projects/"+projectID+"/stages/source_design/executions/"+eid+"/result?companion=diagram", nil)
	req.Header.Set(api.HeaderTenantID, tenantID)
	req.Header.Set(api.HeaderUserID, userID)
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK || !bytes.Contains(rr.Body.Bytes(), []byte("ui-replaced")) {
		t.Fatalf("companion after replace status=%d body=%s", rr.Code, rr.Body.String())
	}
}

func postJSON(t *testing.T, srv *api.Server, method, path, tenantID, userID string, body any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	if tenantID != "" {
		req.Header.Set(api.HeaderTenantID, tenantID)
		req.Header.Set(api.HeaderUserID, userID)
	}
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code >= 300 {
		t.Fatalf("%s %s -> %d %s", method, path, rr.Code, rr.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if path == "/v1/tenants" {
		return out
	}
	return out
}

func getJSON(t *testing.T, srv *api.Server, path, tenantID, userID string) map[string]any {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set(api.HeaderTenantID, tenantID)
	req.Header.Set(api.HeaderUserID, userID)
	rr := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("GET %s -> %d %s", path, rr.Code, rr.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return out
}

func mustGetArt(t *testing.T, mem *store.Memory, tenantID, id string) store.Artifact {
	t.Helper()
	a, err := mem.GetArtifact(t.Context(), tenantID, id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
