package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/api"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

type fakeClassic struct{ inv classic.Inventory }

func (f fakeClassic) ValidateAccount(context.Context, string) (int64, error) { return 77, nil }
func (f fakeClassic) CollectInventory(context.Context, int64, string) (classic.Inventory, error) {
	return f.inv, nil
}

type fakeManaged struct{}

func (fakeManaged) CollectInventory(context.Context, string) (classic.Inventory, error) {
	return classic.Inventory{}, nil
}

func TestDiscoveryAPIHappyPath(t *testing.T) {
	mem := store.NewMemory()
	agent, err := discovery.NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Minimal inventory reused from orchestrator tests shape via empty collect + import path.
	orch, _, _ := agentsorch.WireDiscovery(mem, toolgateway.DiscoveryDeps{
		Classic: fakeClassic{inv: classic.Inventory{}}, Managed: fakeManaged{}, Analyzer: agent,
		Resolve: func(context.Context, string) (string, error) { return "k", nil },
	})
	srv := api.NewServer(mem, orch)

	// bootstrap tenant
	body := bytes.NewBufferString(`{"role":"Project Operator"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/tenants", body)
	rr := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatal(rr.Body.String())
	}
	var tenant struct {
		TenantID string `json:"tenant_id"`
		UserID   string `json:"user_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &tenant)
	_ = mem.CreateMembership(t.Context(), store.Membership{ID: uuid.NewString(), TenantID: tenant.TenantID, UserID: tenant.UserID, Role: store.RoleApprover})

	projBody, _ := json.Marshal(map[string]any{
		"name": "p", "execution_mode": stageagent.ModeGuided, "account_ref": "ref", "account_id": 77,
		"source_vm_ids": []string{"vm-111", "vm-222"},
	})
	req = httptest.NewRequest(http.MethodPost, "/v1/projects", bytes.NewReader(projBody))
	req.Header.Set(api.HeaderTenantID, tenant.TenantID)
	req.Header.Set(api.HeaderUserID, tenant.UserID)
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatal(rr.Body.String())
	}
	var created struct {
		ProjectID string `json:"project_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &created)

	req = httptest.NewRequest(http.MethodGet, "/v1/projects/"+created.ProjectID+"/stages/discovery", nil)
	req.Header.Set(api.HeaderTenantID, tenant.TenantID)
	req.Header.Set(api.HeaderUserID, tenant.UserID)
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatal(rr.Body.String())
	}
	var stage map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &stage)
	if stage["state"] != store.StageReady {
		t.Fatalf("%v", stage)
	}
}

func TestImportInventoryFileXLSX(t *testing.T) {
	mem := store.NewMemory()
	agent, err := discovery.NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	orch, _, _ := agentsorch.WireDiscovery(mem, toolgateway.DiscoveryDeps{
		Classic: fakeClassic{inv: classic.Inventory{}}, Managed: fakeManaged{}, Analyzer: agent,
		Resolve: func(context.Context, string) (string, error) {
			return "", fmt.Errorf("IBM_API_KEY not set (import path must not need key)")
		},
	})
	srv := api.NewServer(mem, orch)

	body := bytes.NewBufferString(`{"role":"Project Operator"}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/tenants", body)
	rr := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	var tenant struct {
		TenantID string `json:"tenant_id"`
		UserID   string `json:"user_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &tenant)

	projBody, _ := json.Marshal(map[string]any{
		"name": "import-file", "execution_mode": stageagent.ModeGuided, "account_ref": "file-ref",
		"account_id": 999001, "source_vm_ids": []string{"111", "222"},
		"collection_preference": stageagent.CollectionIMPORT,
	})
	req = httptest.NewRequest(http.MethodPost, "/v1/projects", bytes.NewReader(projBody))
	req.Header.Set(api.HeaderTenantID, tenant.TenantID)
	req.Header.Set(api.HeaderUserID, tenant.UserID)
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatal(rr.Body.String())
	}
	var created struct {
		ProjectID string `json:"project_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &created)

	req = httptest.NewRequest(http.MethodGet, "/v1/projects/"+created.ProjectID+"/stages/discovery", nil)
	req.Header.Set(api.HeaderTenantID, tenant.TenantID)
	req.Header.Set(api.HeaderUserID, tenant.UserID)
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	var stage struct {
		StateVersion int `json:"state_version"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &stage)

	xlsxPath := filepath.Join("..", "..", "testdata", "discovery_import_fixture.xlsx")
	xlsx, err := os.ReadFile(xlsxPath)
	if err != nil {
		// Fixture was never committed on feature/agents (blocked by *.json/*.xlsx ignores).
		t.Skip("discovery_import_fixture.xlsx not present:", err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("expected_stage_version", strconv.Itoa(stage.StateVersion))
	_ = mw.WriteField("account_id", "999001")
	_ = mw.WriteField("reason", "discovery import fixture")
	_ = mw.WriteField("then_rerun", "false")
	part, _ := mw.CreateFormFile("file", filepath.Base(xlsxPath))
	_, _ = part.Write(xlsx)
	_ = mw.Close()

	req = httptest.NewRequest(http.MethodPost, "/v1/projects/"+created.ProjectID+"/stages/discovery/import-file", &buf)
	req.Header.Set(api.HeaderTenantID, tenant.TenantID)
	req.Header.Set(api.HeaderUserID, tenant.UserID)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("%s", rr.Body.String())
	}
	var out map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if out["import_artifact_id"] == nil || out["import_artifact_id"] == "" {
		t.Fatalf("%v", out)
	}
}
