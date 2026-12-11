package orchestrator_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
)

func prepareDiscoveryAccepted(t *testing.T, mode string) (*store.Memory, *orchestrator.Orchestrator, string, string, string) {
	t.Helper()
	mem, orch, tenantID, projectID, userID := setup(t, mode)
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	latest, _ := mem.GetArtifact(t.Context(), tenantID, st.LatestInputArtifactID)
	_, err := orch.EditDiscoveryInput(t.Context(), tenantID, projectID, st.StateVersion, latest.Version, map[string]any{
		"communication_inputs": []map[string]any{
			{"from": "vm-111", "to": "vm-222", "protocol": "tcp", "port": 8080, "purpose": "api"},
		},
	}, "flows", userID, false)
	if err != nil {
		t.Fatal(err)
	}
	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictAccepted && mode == stageagent.ModeAutonomous {
		t.Fatalf("discovery verdict=%s outcome=%s blockers=%s", exec.ValidationVerdict, exec.Outcome, string(exec.Blockers))
	}
	if mode == stageagent.ModeGuided {
		st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
		if st.State != store.StageAwaitingApproval {
			t.Fatalf("expected awaiting approval, got %s", st.State)
		}
		art, _ := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
		if _, err := orch.ApproveDiscovery(t.Context(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID); err != nil {
			t.Fatal(err)
		}
	}
	return mem, orch, tenantID, projectID, userID
}

func TestAutonomousSourceDesignHandoff(t *testing.T) {
	mem, _, tenantID, projectID, _ := prepareDiscoveryAccepted(t, stageagent.ModeAutonomous)
	sd, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	if sd.State != store.StageCompleted {
		t.Fatalf("expected source design completed after autonomous discovery, got %s pause=%s", sd.State, sd.PauseReason)
	}
	if sd.AcceptedOutputArtifactID == "" {
		t.Fatal("missing accepted source design output")
	}
	handoffs, _ := mem.ListHandoffs(t.Context(), tenantID, projectID)
	foundPM, foundTD := false, false
	for _, h := range handoffs {
		if h.FromStage == stageagent.StageSourceDesign && h.Status == store.HandoffActive {
			if h.ToStage == "PROFILE_MAPPING" {
				foundPM = true
			}
			if h.ToStage == "TARGET_DESIGN" {
				foundTD = true
			}
		}
	}
	if !foundPM || !foundTD {
		t.Fatalf("missing SD handoffs: %+v", handoffs)
	}
	pm, _ := mem.GetStage(t.Context(), tenantID, projectID, "PROFILE_MAPPING")
	if pm.State != store.StageReady {
		t.Fatalf("profile mapping state=%s", pm.State)
	}
}

func TestGuidedSourceDesignApproveAndOverlay(t *testing.T) {
	mem, orch, tenantID, projectID, userID := prepareDiscoveryAccepted(t, stageagent.ModeGuided)
	sd, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	if sd.State != store.StageReady {
		t.Fatalf("expected READY after discovery approve, got %s", sd.State)
	}
	exec, err := orch.RunSourceDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict=%s outcome=%s blockers=%s", exec.ValidationVerdict, exec.Outcome, string(exec.Blockers))
	}
	sd, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	if sd.State != store.StageAwaitingApproval {
		t.Fatalf("guided expect awaiting approval, got %s", sd.State)
	}
	art, _ := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	var out stageagent.SourceDesignOutput
	_ = json.Unmarshal(art.PayloadJSON, &out)
	if out.DiagramRef == nil || out.DiagramSHA256 == "" {
		t.Fatal("missing diagram companion ref")
	}
	diag, err := mem.GetArtifact(t.Context(), tenantID, out.DiagramRef.ArtifactID)
	if err != nil || len(diag.PayloadBytes) == 0 {
		t.Fatalf("diagram bytes missing: err=%v len=%d", err, len(diag.PayloadBytes))
	}

	// Overlay edit + rerun.
	sd, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	latest, _ := mem.GetArtifact(t.Context(), tenantID, sd.LatestInputArtifactID)
	_, err = orch.EditSourceDesignInput(t.Context(), tenantID, projectID, sd.StateVersion, latest.Version, map[string]any{
		"overlay": map[string]any{
			"added_components": []map[string]any{{
				"id": "nas-01", "kind": "network_storage", "name": "nas-01",
				"attributes": map[string]any{"capacity_gb": 500, "datacenter": "dal10"},
				"relations":  []map[string]any{{"type": "attached_to", "target": "vm:111"}},
				"reason":     "attachment is not discoverable",
			}},
			"corrections": []map[string]any{},
		},
	}, "add storage", userID, true)
	if err != nil {
		t.Fatal(err)
	}
	sd, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	exec2, _ := mem.GetExecution(t.Context(), tenantID, sd.CurrentExecutionID)
	if exec2.ValidationVerdict != stageagent.VerdictAccepted {
		t.Fatalf("overlay rerun verdict=%s blockers=%s", exec2.ValidationVerdict, string(exec2.Blockers))
	}
	art2, _ := mem.GetArtifact(t.Context(), tenantID, exec2.OutputArtifactID)
	var out2 stageagent.SourceDesignOutput
	_ = json.Unmarshal(art2.PayloadJSON, &out2)
	if len(out2.OverlayApplied) == 0 {
		t.Fatal("expected overlay_applied")
	}

	if _, err := orch.ApproveSourceDesign(t.Context(), tenantID, projectID, art2.ID, art2.Version, art2.SHA256, userID); err != nil {
		t.Fatal(err)
	}
	sd, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	if sd.State != store.StageCompleted {
		t.Fatalf("expected completed, got %s", sd.State)
	}
}

func TestGuidedSourceDesignReplaceDiagram(t *testing.T) {
	mem, orch, tenantID, projectID, userID := prepareDiscoveryAccepted(t, stageagent.ModeGuided)
	exec, err := orch.RunSourceDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	edited := []byte(`<?xml version="1.0"?><mxfile><diagram id="edited"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/><mxCell id="n1" value="edited-vm" vertex="1" parent="1"/></root></mxGraphModel></diagram></mxfile>`)
	diag, outArt, err := orch.ReplaceSourceDesignDiagram(t.Context(), tenantID, projectID, edited, "ui edit", userID)
	if err != nil {
		t.Fatal(err)
	}
	if diag.Origin != store.OriginUserEdit || !bytes.Contains(diag.PayloadBytes, []byte("edited-vm")) {
		t.Fatalf("diagram not replaced: origin=%s", diag.Origin)
	}
	loaded, _ := mem.GetArtifact(t.Context(), tenantID, outArt.ID)
	var out stageagent.SourceDesignOutput
	_ = json.Unmarshal(loaded.PayloadJSON, &out)
	if out.DiagramRef == nil || out.DiagramRef.ArtifactID != diag.ID || out.DiagramSHA256 != diag.SHA256 {
		t.Fatalf("output diagram_ref mismatch: %+v", out.DiagramRef)
	}
	exec2, _ := mem.GetExecution(t.Context(), tenantID, exec.ID)
	if exec2.OutputArtifactID != outArt.ID || exec2.OutputSHA256 != outArt.SHA256 {
		t.Fatalf("execution not pointed at new output")
	}
	if _, _, err := orch.ReplaceSourceDesignDiagram(t.Context(), tenantID, projectID, []byte("not xml"), "bad", userID); err == nil {
		t.Fatal("expected invalid xml reject")
	}
	if _, err := orch.ApproveSourceDesign(t.Context(), tenantID, projectID, outArt.ID, outArt.Version, outArt.SHA256, userID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := orch.ReplaceSourceDesignDiagram(t.Context(), tenantID, projectID, edited, "again", userID); err == nil {
		t.Fatal("expected reject after completed")
	}
}

func TestSourceDesignToolAllowlist(t *testing.T) {
	mem := store.NewMemory()
	_, gw, _, _, _, _ := orchestrator.WireOrchestration(mem, toolgateway.DiscoveryDeps{}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	env := stageagent.ExecutionEnvelope{
		ExecutionID: "e1", TenantID: "t", ProjectID: "p", AgentID: stageagent.AgentSourceDesign,
		FencingToken: 1,
	}
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: "t", Status: store.TenantActive})
	_, err := gw.InvokeFromEnvelope(t.Context(), env, stageagent.ProfileDesignReadonly, "classic.collect_inventory", map[string]any{})
	if err == nil {
		t.Fatal("source design must not call discovery credentialed tools")
	}
}
