package orchestrator_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

func TestProfileMappingToolAllowlist(t *testing.T) {
	mem := store.NewMemory()
	_, gw, _, _, _, _ := orchestrator.WireOrchestration(mem, toolgateway.DiscoveryDeps{}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: "t", Status: store.TenantActive})
	env := stageagent.ExecutionEnvelope{
		ExecutionID: "e1", TenantID: "t", ProjectID: "p", AgentID: stageagent.AgentProfileMapping,
		FencingToken: 1,
	}
	_, err := gw.InvokeFromEnvelope(t.Context(), env, stageagent.ProfileDesignReadonly, "classic.collect_inventory", map[string]any{})
	if err == nil {
		t.Fatal("profile mapping must not call discovery credentialed tools")
	}
	_, err = gw.InvokeFromEnvelope(t.Context(), env, stageagent.ProfileDesignReadonly, "profilemapping.score_readiness", map[string]any{
		"resources": []any{}, "facts": []any{}, "selected_vm_ids": []string{},
	})
	if err != nil {
		t.Fatalf("score_readiness should be allowed: %v", err)
	}
}

func TestApproveProfileMappingStoresSelections(t *testing.T) {
	mem := store.NewMemory()
	orch, _, _, _, _, _ := orchestrator.WireOrchestration(mem, toolgateway.DiscoveryDeps{}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	tenantID := uuid.NewString()
	userID := uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenantID, Status: store.TenantActive})
	_ = mem.CreateMembership(t.Context(), store.Membership{ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Role: store.RoleAdmin})
	projectID := uuid.NewString()
	if err := orch.BootstrapProject(t.Context(), tenantID, projectID, "p", stageagent.ModeGuided, "acct", 77, []string{"111", "222"}, userID, ""); err != nil {
		t.Fatal(err)
	}

	out := stageagent.ProfileMappingOutput{
		SchemaVersion: stageagent.SchemaProfileMappingOutput,
		PolicyVersion: "classic-profile-mapping-v4",
		SelectedVMIDs: []string{"111"},
		Mappings: []stageagent.ProfileMappingRow{{
			Resource: stageagent.ResourceInfoDTO{ID: "111", Kind: "vm"},
			Mapping:  stageagent.MappingMetaDTO{MappingStatus: "mapped"},
			Selection: stageagent.SelectionDTO{DefaultIntent: "balanced", SelectedIntent: "balanced", SelectedProfile: "cxf-2x4"},
			Options: []stageagent.ProfileOptionDTO{
				{Intent: "balanced", Profile: "cxf-2x4", VCPUs: 2, RAMGB: 4, Family: "Compute"},
				{Intent: "compute", Profile: "cx2-2x4", VCPUs: 2, RAMGB: 4, Family: "Compute"},
			},
		}},
	}
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	art := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindProfileMappingOutput, Version: 1, SchemaName: stageagent.SchemaProfileMappingOutput,
		SHA256: hex.EncodeToString(sum[:]), PayloadJSON: payload, Sensitivity: "normal",
		Origin: store.OriginAgent, ContentType: "application/json",
	}
	if err := mem.CreateArtifact(t.Context(), art); err != nil {
		t.Fatal(err)
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	st.State = store.StageAwaitingApproval
	execID := uuid.NewString()
	st.CurrentExecutionID = execID
	_ = mem.UpdateStage(t.Context(), tenantID, st, st.StateVersion)
	_ = mem.CreateExecution(t.Context(), store.AgentExecution{
		ID: execID, TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		AgentID: stageagent.AgentProfileMapping, State: store.ExecCompleted, OutputArtifactID: art.ID,
		Blockers: store.MustJSON([]any{}), Warnings: store.MustJSON([]any{}),
	})
	_ = mem.CreateValidation(t.Context(), store.StageValidation{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		ExecutionID: execID, ArtifactID: art.ID, ArtifactSHA256: art.SHA256,
		Verdict: stageagent.VerdictAccepted, Acceptance: stageagent.AcceptancePendingApproval,
		Report: store.MustJSON(map[string]any{"verdict": stageagent.VerdictAccepted}),
	})

	_, err := orch.ApproveProfileMapping(context.Background(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID, []stageagent.ProfileIntentChoice{
		{ResourceID: "111", Intent: "compute"},
	})
	if err != nil {
		t.Fatal(err)
	}
	handoffs, err := mem.ListHandoffs(t.Context(), tenantID, projectID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range handoffs {
		if h.FromStage == stageagent.StageProfileMapping && h.Status == store.HandoffActive {
			found = true
			var sel map[string]any
			if json.Unmarshal(h.Selections, &sel) != nil {
				t.Fatal("selections missing")
			}
			if sel["source"] != "APPROVER" {
				t.Fatalf("source=%v", sel["source"])
			}
		}
	}
	if !found {
		t.Fatal("handoff not created")
	}
}
