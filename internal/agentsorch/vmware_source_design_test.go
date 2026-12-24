package agentsorch_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/revision"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

func prepareVMwareDiscoveryAccepted(t *testing.T) (*store.Memory, *agentsorch.Orchestrator, string, string, string, store.Artifact) {
	t.Helper()
	mem, orch, tenantID, projectID, userID := vmwareSetup(t, stageagent.ModeGuided, nil, []string{"vm-1"})
	if _, _, _, err := orch.ImportRVTools(t.Context(), tenantID, projectID, 0, "export.xlsx", rvtoolsWorkbook(t), "", userID, false, false); err != nil {
		t.Fatal(err)
	}
	exec, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictAccepted {
		t.Fatalf("discovery verdict=%s outcome=%s blockers=%s", exec.ValidationVerdict, exec.Outcome, string(exec.Blockers))
	}
	art, err := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.ApproveDiscovery(t.Context(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID); err != nil {
		t.Fatal(err)
	}
	return mem, orch, tenantID, projectID, userID, art
}

func TestVMwareSourceDesignAcceptsAllDiscoveredVMs(t *testing.T) {
	mem, orch, tenantID, projectID, userID := vmwareSetup(t, stageagent.ModeGuided, nil, nil)
	if _, _, _, err := orch.ImportRVTools(t.Context(), tenantID, projectID, 0, "export.xlsx", rvtoolsWorkbook(t), "", userID, false, false); err != nil {
		t.Fatal(err)
	}
	disc, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if disc.ValidationVerdict != stageagent.VerdictAccepted {
		t.Fatalf("discovery verdict=%s", disc.ValidationVerdict)
	}
	discArt, err := mem.GetArtifact(t.Context(), tenantID, disc.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.ApproveDiscovery(t.Context(), tenantID, projectID, discArt.ID, discArt.Version, discArt.SHA256, userID); err != nil {
		t.Fatal(err)
	}
	var discovery stageagent.DiscoveryOutput
	if err := json.Unmarshal(discArt.PayloadJSON, &discovery); err != nil {
		t.Fatal(err)
	}
	if len(discovery.SelectedVMs) < 2 {
		t.Fatalf("discovery selected %v", discovery.SelectedVMs)
	}

	exec, err := orch.RunSourceDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictAccepted {
		st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
		val, _ := mem.LatestValidation(t.Context(), tenantID, st.ID)
		t.Fatalf("verdict=%s outcome=%s validation=%s", exec.ValidationVerdict, exec.Outcome, string(val.Report))
	}
	art, err := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	var out stageagent.SourceDesignOutput
	if err := json.Unmarshal(art.PayloadJSON, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.SelectedVMIDs) != len(discovery.SelectedVMs) {
		t.Fatalf("source design selected %v, discovery selected %v", out.SelectedVMIDs, discovery.SelectedVMs)
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	if st.State != store.StageAwaitingApproval {
		t.Fatalf("state=%s", st.State)
	}
}

func TestVMwareSourceDesignApprovalHandoff(t *testing.T) {
	mem, orch, tenantID, projectID, userID, discoveryArt := prepareVMwareDiscoveryAccepted(t)
	before := append([]byte(nil), discoveryArt.PayloadJSON...)

	exec, err := orch.RunSourceDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if exec.ValidationVerdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict=%s outcome=%s blockers=%s", exec.ValidationVerdict, exec.Outcome, string(exec.Blockers))
	}
	art, err := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Platform string `json:"platform"`
		Topology struct {
			Platform       string `json:"platform"`
			VMwareEntities []struct {
				ID   string `json:"id"`
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"vmware_entities"`
			RelationshipValidation struct {
				Valid bool `json:"valid"`
			} `json:"relationship_validation"`
		} `json:"topology"`
		DiagramRef *stageagent.ArtifactRef `json:"diagram_ref"`
	}
	if err := json.Unmarshal(art.PayloadJSON, &out); err != nil {
		t.Fatal(err)
	}
	if out.Platform != "vmware" || out.Topology.Platform != "vmware" {
		t.Fatalf("platform = %q / %q", out.Platform, out.Topology.Platform)
	}
	names := map[string]bool{}
	kinds := map[string]bool{}
	for _, e := range out.Topology.VMwareEntities {
		names[e.Name] = true
		kinds[e.Kind] = true
	}
	if !names["web01"] {
		t.Fatalf("selected VM missing from topology: %v", names)
	}
	if names["db01"] {
		t.Fatalf("unselected VM included: %v", names)
	}
	for _, kind := range []string{"host", "cluster", "datastore", "network"} {
		if !kinds[kind] {
			t.Errorf("topology missing %s: %v", kind, kinds)
		}
	}
	if !out.Topology.RelationshipValidation.Valid {
		t.Fatal("relationship validation failed")
	}
	if out.DiagramRef == nil {
		t.Fatal("diagram reference missing")
	}
	diag, err := mem.GetArtifact(t.Context(), tenantID, out.DiagramRef.ArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	xml := string(diag.PayloadBytes)
	if len(xml) == 0 {
		xml = string(diag.PayloadJSON)
	}
	if !strings.Contains(xml, "web01") || !strings.Contains(xml, "data-resource-key") {
		t.Fatalf("VMware diagram does not cover selected VM: %s", xml)
	}

	sd, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	if sd.State != store.StageAwaitingApproval {
		t.Fatalf("state = %s", sd.State)
	}
	if _, err := orch.ApproveSourceDesign(t.Context(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID); err != nil {
		t.Fatal(err)
	}
	handoffs, _ := mem.ListHandoffs(t.Context(), tenantID, projectID)
	found := false
	for _, h := range handoffs {
		if h.FromStage == stageagent.StageSourceDesign && h.ToStage == stageagent.StageProfileMapping && h.Status == store.HandoffActive {
			found = true
		}
	}
	if !found {
		t.Fatalf("profile mapping handoff missing: %+v", handoffs)
	}
	after, _ := mem.GetArtifact(t.Context(), tenantID, discoveryArt.ID)
	if !bytes.Equal(before, after.PayloadJSON) || after.SHA256 != discoveryArt.SHA256 {
		t.Fatal("discovery artifact changed")
	}
}

func TestVMwareOverlayRevisionKeepsDiscoveryAndInvalidatesSelectively(t *testing.T) {
	mem, orch, tenantID, projectID, userID, discoveryArt := prepareVMwareDiscoveryAccepted(t)
	before := append([]byte(nil), discoveryArt.PayloadJSON...)
	if _, err := orch.RunSourceDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0); err != nil {
		t.Fatal(err)
	}
	sd, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	latest, _ := mem.GetArtifact(t.Context(), tenantID, sd.LatestInputArtifactID)

	dout := outputOf(t, mem, tenantID, discoveryArt.ID)
	nic := ""
	for _, vm := range dout.CanonicalInventory.VMs() {
		if vm.Name == "web01" && len(vm.NICs) > 0 {
			nic = vm.ID + "/nic/" + vm.NICs[0].ID
		}
	}
	_, err := orch.EditSourceDesignInput(t.Context(), tenantID, projectID, sd.StateVersion, latest.Version, map[string]any{
		"overlay": map[string]any{
			"added_components": []map[string]any{},
			"corrections": []map[string]any{{
				"resource_key": nic, "field": "vlan_id", "value": 121, "reason": "correct VLAN",
			}},
		},
	}, "nic correction", userID, true)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := mem.GetArtifact(t.Context(), tenantID, discoveryArt.ID)
	if !bytes.Equal(before, after.PayloadJSON) || after.SHA256 != discoveryArt.SHA256 {
		t.Fatal("overlay changed discovery artifact")
	}

	revs, err := orch.ListRevisions(t.Context(), tenantID, projectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) == 0 {
		t.Fatal("overlay edit did not create a revision")
	}
	last := revs[len(revs)-1]
	if last.ChangedStage != stageagent.StageSourceDesign {
		t.Fatalf("changed stage = %s", last.ChangedStage)
	}

	label, err := orch.CreateRevision(t.Context(), tenantID, projectID, userID, agentsorch.RevisionRequest{
		ParentRevisionID: last.RevisionID,
		Stage:            stageagent.StageSourceDesign,
		ChangeType:       "label",
		Reason:           "rename label",
		DependencyKeys:   []string{"label:vm-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range label.ImpactedStages {
		if s == stageagent.StageProfileMapping || s == stageagent.StageTargetDesign {
			t.Fatalf("label change impacted %s", s)
		}
	}

	if _, err := orch.CreateRevision(t.Context(), tenantID, projectID, userID, agentsorch.RevisionRequest{
		ParentRevisionID: last.RevisionID,
		Stage:            stageagent.StageTargetDesign,
		Reason:           "stale parent",
	}); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale parent error = %v", err)
	}

	all, _ := orch.ListRevisions(t.Context(), tenantID, projectID)
	if len(all) != len(revs)+1 {
		t.Fatalf("revision history count = %d", len(all))
	}
	if all[0].RevisionID != revs[0].RevisionID {
		t.Fatal("earlier revision changed")
	}
	cmp, err := orch.CompareRevisions(t.Context(), tenantID, projectID, all[0].RevisionID, label.RevisionID)
	if err != nil {
		t.Fatal(err)
	}
	if cmp.From != all[0].RevisionID || cmp.To != label.RevisionID {
		t.Fatalf("comparison = %+v", cmp)
	}
	_ = revision.ApprovalInvalidated
}

func TestFailureRouteAndResumeFromResponsibleStage(t *testing.T) {
	mem, orch, tenantID, projectID, userID, _ := prepareVMwareDiscoveryAccepted(t)
	route, err := orch.RouteFailure(t.Context(), tenantID, projectID, "check-1", userID, agentsorch.RouteFailureRequest{
		SourceStage:       stageagent.StageTargetDesign,
		Codes:             []string{"relationship_invalid"},
		AffectedEntityIDs: []string{"vm-1"},
		Message:           "NIC relationship missing",
	})
	if err != nil {
		t.Fatal(err)
	}
	if route.ResponsibleStage != stageagent.StageSourceDesign {
		t.Fatalf("responsible = %s", route.ResponsibleStage)
	}
	if len(route.AffectedEntityIDs) != 1 || route.AffectedEntityIDs[0] != "vm-1" {
		t.Fatalf("affected = %v", route.AffectedEntityIDs)
	}
	disc, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageDiscovery)
	if disc.State != store.StageCompleted {
		t.Fatalf("discovery state changed to %s", disc.State)
	}
	report, err := orch.ResumeProject(t.Context(), tenantID, projectID, userID, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, step := range report.Steps {
		if step.Action == "ROUTED_FAILURE" && step.Stage == stageagent.StageSourceDesign {
			found = true
		}
		if step.Stage == stageagent.StageDiscovery {
			t.Fatalf("resume restarted discovery: %+v", report.Steps)
		}
	}
	if !found {
		t.Fatalf("resume did not start from responsible stage: %+v", report.Steps)
	}
	routes, _ := orch.ListFailureRoutes(t.Context(), tenantID, projectID)
	if len(routes) != 1 {
		t.Fatalf("routes = %d", len(routes))
	}
}

func TestFailureRouteToTargetDesignPreservesSourceDesign(t *testing.T) {
	mem, orch, tenantID, projectID, userID, _ := prepareVMwareDiscoveryAccepted(t)
	sdExec, err := orch.RunSourceDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	sdArt, err := mem.GetArtifact(t.Context(), tenantID, sdExec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := orch.ApproveSourceDesign(t.Context(), tenantID, projectID, sdArt.ID, sdArt.Version, sdArt.SHA256, userID); err != nil {
		t.Fatal(err)
	}
	before, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	route, err := orch.RouteFailure(t.Context(), tenantID, projectID, "td-check-1", userID, agentsorch.RouteFailureRequest{
		SourceStage:       stageagent.StageTargetDesign,
		Codes:             []string{"subnet_invalid", "nacl"},
		AffectedEntityIDs: []string{"subnet-web"},
		Message:           "subnet ACL check failed",
	})
	if err != nil {
		t.Fatal(err)
	}
	if route.ResponsibleStage != stageagent.StageTargetDesign {
		t.Fatalf("responsible = %s", route.ResponsibleStage)
	}
	revs, err := orch.ListRevisions(t.Context(), tenantID, projectID)
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) == 0 {
		t.Fatal("failure route did not record a revision")
	}
	last := revs[len(revs)-1]
	if last.ChangedStage != stageagent.StageTargetDesign {
		t.Fatalf("changed stage = %s", last.ChangedStage)
	}
	after, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	if after.State != before.State || after.AcceptedOutputArtifactID != before.AcceptedOutputArtifactID {
		t.Fatalf("source design changed: before=%s/%s after=%s/%s", before.State, before.AcceptedOutputArtifactID, after.State, after.AcceptedOutputArtifactID)
	}
	td, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	if td.PauseReason != "REAPPROVAL_REQUIRED" {
		t.Fatalf("target design pause = %s state=%s", td.PauseReason, td.State)
	}
}
