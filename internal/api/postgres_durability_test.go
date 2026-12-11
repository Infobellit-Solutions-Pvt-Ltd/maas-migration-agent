package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/api"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
)

func TestPostgresAPIImportSurvivesReconnect(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := t.Context()
	pg, err := store.OpenPostgres(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	if err := pg.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	agent, err := discovery.NewAgent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	orch, _, _ := orchestrator.WireDiscovery(pg, toolgateway.DiscoveryDeps{
		Classic: fakeClassic{inv: classic.Inventory{}}, Managed: fakeManaged{}, Analyzer: agent,
		Resolve: func(context.Context, string) (string, error) {
			return "", fmt.Errorf("no key in durability test")
		},
	})
	srv := api.NewServer(pg, orch)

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

	projBody, _ := json.Marshal(map[string]any{
		"name": "pg-durable", "execution_mode": stageagent.ModeGuided, "account_ref": "file-ref",
		"account_id": 4242, "source_vm_ids": []string{"vm-a", "vm-b"},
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

	imp := stageagent.InventoryImport{
		SchemaVersion: stageagent.SchemaInventoryImport,
		AccountID:     4242,
		ExportedAt:    "2026-01-01T00:00:00Z",
		Inventory: classic.Inventory{
			Resources: []classic.Resource{
				{Kind: "vm", ID: "vm-a", AccountID: 4242, Name: "a", DataCenter: "dal13"},
				{Kind: "vm", ID: "vm-b", AccountID: 4242, Name: "b", DataCenter: "dal13"},
			},
		},
	}
	impBody, _ := json.Marshal(map[string]any{
		"expected_stage_version": stage.StateVersion,
		"inventory_import":       imp,
		"reason":                 "pg durable",
		"then_rerun":             false,
	})
	req = httptest.NewRequest(http.MethodPost, "/v1/projects/"+created.ProjectID+"/stages/discovery/import", bytes.NewReader(impBody))
	req.Header.Set(api.HeaderTenantID, tenant.TenantID)
	req.Header.Set(api.HeaderUserID, tenant.UserID)
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatal(rr.Body.String())
	}
	var importResp struct {
		ImportArtifactID string `json:"import_artifact_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &importResp)
	if importResp.ImportArtifactID == "" {
		t.Fatal("missing import artifact")
	}

	pg.Close()
	pg2, err := store.OpenPostgres(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pg2.Close()
	art, err := pg2.GetArtifact(ctx, tenant.TenantID, importResp.ImportArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if art.Kind != stageagent.KindInventoryImport {
		t.Fatalf("kind=%s", art.Kind)
	}
}
