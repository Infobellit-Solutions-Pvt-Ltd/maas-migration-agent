package agentsorch_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

func TestTargetDesignToolAllowlist(t *testing.T) {
	mem := store.NewMemory()
	_, gw, _, _, _, _ := agentsorch.WireOrchestration(mem, toolgateway.DiscoveryDeps{}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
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

func TestReplaceTargetDesignDiagram(t *testing.T) {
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

	oldDrawio := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindTargetDesignDrawio, Version: 1, SchemaName: stageagent.SchemaTargetDesignDrawio,
		SHA256: "old", PayloadBytes: []byte(`<mxfile><diagram id="old"/></mxfile>`),
		Origin: store.OriginAgent, ContentType: "application/xml",
	}
	if err := mem.CreateArtifact(t.Context(), oldDrawio); err != nil {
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
			DrawioRef: &stageagent.ArtifactRef{ArtifactID: oldDrawio.ID, Version: 1, SHA256: "old"},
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

	edited := []byte(`<?xml version="1.0"?><mxfile><diagram id="edited"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="n1" value="edited-vsi" vertex="1" parent="1"/></root></mxGraphModel></diagram></mxfile>`)
	diag, outArt, err := orch.ReplaceTargetDesignDiagram(t.Context(), tenantID, projectID, "outbound_only_sg", edited, "ui edit", userID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Origin != store.OriginUserEdit || !bytes.Contains(diag.PayloadBytes, []byte("edited-vsi")) {
		t.Fatalf("drawio not replaced: origin=%s", diag.Origin)
	}
	loaded, _ := mem.GetArtifact(t.Context(), tenantID, outArt.ID)
	var next stageagent.TargetDesignOutput
	_ = json.Unmarshal(loaded.PayloadJSON, &next)
	if next.Options[0].DrawioRef == nil || next.Options[0].DrawioRef.ArtifactID != diag.ID {
		t.Fatalf("drawio_ref mismatch: %+v", next.Options[0].DrawioRef)
	}
	exec2, _ := mem.GetExecution(t.Context(), tenantID, execID)
	if exec2.OutputArtifactID != outArt.ID {
		t.Fatalf("execution not pointed at new output")
	}
	if _, _, err := orch.ReplaceTargetDesignDiagram(t.Context(), tenantID, projectID, "outbound_only_sg", []byte("not xml"), "bad", userID); err == nil {
		t.Fatal("expected invalid xml reject")
	}
	if _, err := orch.ApproveTargetDesign(t.Context(), tenantID, projectID, outArt.ID, outArt.Version, outArt.SHA256, userID, "outbound_only_sg"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := orch.ReplaceTargetDesignDiagram(t.Context(), tenantID, projectID, "outbound_only_sg", edited, "again", userID); err == nil {
		t.Fatal("expected reject after completed")
	}
}
