package api_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/api"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

func TestTargetDesignAPIReplaceDiagram(t *testing.T) {
	mem := store.NewMemory()
	orch, _, _, _, _, _ := agentsorch.WireOrchestration(mem, toolgateway.DiscoveryDeps{}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	tenantID := uuid.NewString()
	userID := uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenantID, Status: store.TenantActive})
	_ = mem.CreateMembership(t.Context(), store.Membership{ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Role: store.RoleAdmin})
	projectID := uuid.NewString()
	if err := orch.BootstrapProject(t.Context(), tenantID, projectID, "p", stageagent.ModeGuided, "acct", 77, []string{"111", "222"}, userID, ""); err != nil {
		t.Fatal(err)
	}

	out := stageagent.TargetDesignOutput{
		SchemaVersion: stageagent.SchemaTargetDesignOutput,
		Status:        "PASS",
		PolicyVersion: "target-design-v4",
		Requirements: stageagent.TargetDesignRequirements{
			Name: "migration", Access: "outbound_only", RangesReviewed: true,
			Placement:     stageagent.TargetDesignPlacement{ClassicDatacenter: "dal10", Region: "us-south", Zone: "us-south-1"},
			AddressPrefix: "10.240.0.0/24", SubnetCIDR: "10.240.0.0/26",
		},
		Options: []stageagent.TargetDesignOptionDTO{{
			ID: "outbound_only_sg", Name: "migration", SubnetCIDR: "10.240.0.0/26", AddressPrefix: "10.240.0.0/24",
			SecurityPolicyStatus: "authored", DefaultSGAction: "deny",
			Workloads: []stageagent.TargetDesignWorkloadDTO{{SourceKey: "vm:1", ID: "planned-1", Profile: "bx2-2x8"}},
		}},
		OptionComparison:       []stageagent.TargetDesignOptionComparisonDTO{{OptionID: "outbound_only_sg", Recommended: true}},
		IPMappings:             []stageagent.TargetDesignIPMappingDTO{{SourceResourceID: "vm:1", TargetIP: "10.240.0.4", Method: "SEQUENTIAL"}},
		RecommendedOption:      "outbound_only_sg",
		SGPolicyHash:           "abc",
		SecurityGroupPolicyRef: &stageagent.ArtifactRef{ArtifactID: "sg1", SHA256: "abc"},
	}
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	art := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindTargetDesignOutput, Version: 1, SchemaName: stageagent.SchemaTargetDesignOutput,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: store.OriginAgent, ContentType: "application/json",
	}
	if err := mem.CreateArtifact(t.Context(), art); err != nil {
		t.Fatal(err)
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	st.State = store.StageAwaitingApproval
	execID := uuid.NewString()
	st.CurrentExecutionID = execID
	_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
	_ = mem.CreateExecution(t.Context(), store.AgentExecution{
		ID: execID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		AgentID: stageagent.AgentTargetDesign, State: store.ExecCompleted, OutputArtifactID: art.ID,
		OutputSHA256: art.SHA256, Blockers: store.MustJSON([]any{}), Warnings: store.MustJSON([]any{}),
	})

	srv := api.NewServer(mem, orch)
	edited := []byte(`<?xml version="1.0"?><mxfile><diagram id="u"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="x" value="ui-replaced" vertex="1" parent="1"/></root></mxGraphModel></diagram></mxfile>`)
	req := httptest.NewRequest("PUT", "/v1/projects/"+projectID+"/stages/target_design/diagram?option_id=outbound_only_sg&reason=test", bytes.NewReader(edited))
	req.Header.Set("Content-Type", "application/xml")
	req.Header.Set("X-Tenant-Id", tenantID)
	req.Header.Set("X-User-Id", userID)
	rr := httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("replace diagram status=%d body=%s", rr.Code, rr.Body.String())
	}
	var replaced map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &replaced)
	if replaced["diagram_artifact_id"] == nil || replaced["output_artifact_id"] == nil {
		t.Fatalf("missing ids: %+v", replaced)
	}

	req = httptest.NewRequest("GET", "/v1/projects/"+projectID+"/stages/target_design/executions/"+execID+"/result?companion=drawio&option_id=outbound_only_sg", nil)
	req.Header.Set("X-Tenant-Id", tenantID)
	req.Header.Set("X-User-Id", userID)
	rr = httptest.NewRecorder()
	srv.Mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("get drawio status=%d body=%s", rr.Code, rr.Body.String())
	}
	if !bytes.Contains(rr.Body.Bytes(), []byte("ui-replaced")) {
		t.Fatalf("drawio body missing edit: %s", rr.Body.String())
	}
}
