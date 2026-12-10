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

func TestTargetDesignToolAllowlist(t *testing.T) {
	mem := store.NewMemory()
	_, gw, _, _, _, _ := orchestrator.WireOrchestration(mem, toolgateway.DiscoveryDeps{}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: "t", Status: store.TenantActive})
	env := stageagent.ExecutionEnvelope{
		ExecutionID: "e1", TenantID: "t", ProjectID: "p", AgentID: stageagent.AgentTargetDesign,
		FencingToken: 1,
	}
	_, err := gw.InvokeFromEnvelope(t.Context(), env, stageagent.ProfileDesignReadonly, "classic.collect_inventory", map[string]any{})
	if err == nil {
		t.Fatal("target design must not call discovery credentialed tools")
	}
	_, err = gw.InvokeFromEnvelope(t.Context(), env, stageagent.ProfileDesignReadonly, "targetdesign.map_ips", map[string]any{
		"subnet_cidr": "10.240.0.0/24",
		"selected":    []any{},
	})
	if err != nil {
		t.Fatalf("map_ips should be allowed: %v", err)
	}
}

func TestApproveTargetDesignStoresSelections(t *testing.T) {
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

	out := stageagent.TargetDesignOutput{
		SchemaVersion:     stageagent.SchemaTargetDesignOutput,
		PolicyVersion:     "target-design-v4",
		RecommendedOption: "outbound_only_sg",
		Options: []stageagent.TargetDesignOptionDTO{
			{ID: "outbound_only_sg", Name: "outbound-sg"},
			{ID: "outbound_only_sg_acl", Name: "outbound-sg-acl"},
		},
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
		Blockers: store.MustJSON([]any{}), Warnings: store.MustJSON([]any{}),
	})
	_ = mem.CreateValidation(t.Context(), store.StageValidation{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
		ExecutionID: execID, ArtifactID: art.ID, ArtifactSHA256: art.SHA256,
		Verdict: stageagent.VerdictAccepted, Acceptance: stageagent.AcceptancePendingApproval,
		Report: store.MustJSON(map[string]any{"verdict": stageagent.VerdictAccepted}),
	})

	_, err := orch.ApproveTargetDesign(context.Background(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID, "outbound_only_sg_acl")
	if err != nil {
		t.Fatal(err)
	}
	handoffs, err := mem.ListHandoffs(t.Context(), tenantID, projectID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range handoffs {
		if h.FromStage == stageagent.StageTargetDesign && h.Status == store.HandoffActive {
			found = true
			var sel map[string]any
			if json.Unmarshal(h.Selections, &sel) != nil {
				t.Fatal("selections missing")
			}
			if sel["source"] != "APPROVER" {
				t.Fatalf("source=%v", sel["source"])
			}
			if sel["selected_option"] != "outbound_only_sg_acl" {
				t.Fatalf("selected_option=%v", sel["selected_option"])
			}
		}
	}
	if !found {
		t.Fatal("handoff not created")
	}
}
