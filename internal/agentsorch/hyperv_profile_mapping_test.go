package agentsorch_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping/hyperv"
	sdvmware "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
	"github.com/google/uuid"
)

func TestHyperVProfileMappingApprovalAndHandoff(t *testing.T) {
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

	exec, err := orch.RunProfileMapping(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	inArt, err := mem.GetArtifact(t.Context(), tenantID, st.LatestInputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	var input stageagent.ProfileMappingInput
	if err := json.Unmarshal(inArt.PayloadJSON, &input); err != nil {
		t.Fatal(err)
	}
	if input.Platform != stageagent.PlatformVMware || input.TargetEnvironment != stageagent.TargetEnvironmentHyperV {
		t.Fatalf("input platform=%s target=%s", input.Platform, input.TargetEnvironment)
	}
	if input.DiscoveryRef == nil || input.DiscoveryRef.ArtifactID == "" {
		t.Fatal("discovery_ref was not pinned")
	}

	if st.State == store.StageAwaitingInput {
		var sdOut stageagent.SourceDesignOutput
		_ = json.Unmarshal(sdArt.PayloadJSON, &sdOut)
		var entities []sdvmware.Entity
		_ = json.Unmarshal(sdOut.Topology.VMwareEntities, &entities)
		facts := []map[string]any{}
		for _, e := range entities {
			if e.Kind != sdvmware.KindVM || len(e.Disks) == 0 {
				continue
			}
			facts = append(facts, map[string]any{
				"resource_kind": "vm", "resource_id": e.ID,
				"boot_disk_id": e.Disks[0].ID, "boot_mode": "uefi",
				"guest_os": "Ubuntu Linux (64-bit)", "secure_boot": false,
			})
		}
		if _, err := orch.EditProfileMappingInput(t.Context(), tenantID, projectID, st.StateVersion, inArt.Version, map[string]any{
			"facts": facts,
		}, "supply boot facts", userID, true); err != nil {
			t.Fatal(err)
		}
		revs, err := orch.ListRevisions(t.Context(), tenantID, projectID)
		if err != nil {
			t.Fatal(err)
		}
		foundRev := false
		for _, rev := range revs {
			if rev.ChangedStage == stageagent.StageProfileMapping {
				foundRev = true
				break
			}
		}
		if !foundRev {
			t.Fatal("profile mapping fact edit did not record a revision")
		}
		st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
		exec, err = mem.GetExecution(t.Context(), tenantID, st.CurrentExecutionID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if st.State != store.StageAwaitingApproval {
		val, _ := mem.LatestValidation(t.Context(), tenantID, st.ID)
		t.Fatalf("profile mapping state=%s outcome=%s failure=%s blockers=%s report=%s", st.State, exec.Outcome, exec.FailureCategory, string(exec.Blockers), string(val.Report))
	}
	art, err := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	var out stageagent.ProfileMappingOutput
	if err := json.Unmarshal(art.PayloadJSON, &out); err != nil {
		t.Fatal(err)
	}
	if out.Platform != stageagent.PlatformVMware || out.TargetEnvironment != stageagent.TargetEnvironmentHyperV || out.MigrationPath != stageagent.MigrationPathVMwareToHyperV {
		t.Fatalf("output platform=%s target=%s path=%s", out.Platform, out.TargetEnvironment, out.MigrationPath)
	}
	cat, _ := hyperv.Load()
	if out.CatalogHash != cat.CatalogHash || out.ReadinessRulesHash != cat.RulesHash {
		t.Fatal("hyper-v catalog hashes were not recorded")
	}
	if len(out.Mappings) == 0 || out.Mappings[0].HyperVTarget == nil {
		t.Fatalf("hyper-v mapping missing: %+v", out.Mappings)
	}
	if out.Mappings[0].VSITarget != nil {
		t.Fatal("hyper-v mapping carries vsi target")
	}
	blockers := []string{}
	for _, g := range out.Gaps {
		if g.Severity == "blocker" {
			blockers = append(blockers, g.GapID)
		}
	}
	if len(blockers) > 0 {
		if _, err := orch.ApproveProfileMapping(t.Context(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID, nil); !errors.Is(err, agentsorch.ErrUnacknowledgedGaps) {
			t.Fatalf("approval without acknowledgment err=%v", err)
		}
	}
	if _, err := orch.ApproveProfileMappingWithGaps(t.Context(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID, nil, blockers); err != nil {
		t.Fatal(err)
	}
	handoffs, _ := mem.ListHandoffs(t.Context(), tenantID, projectID)
	found := false
	for _, h := range handoffs {
		if h.FromStage == stageagent.StageProfileMapping && h.ToStage == "TARGET_DESIGN" && h.Status == store.HandoffActive {
			found = true
			var sel map[string]any
			if json.Unmarshal(h.Selections, &sel) != nil {
				t.Fatal("selections missing")
			}
			if _, ok := sel["acknowledged_gaps"]; !ok {
				t.Fatalf("acknowledged_gaps not recorded: %s", string(h.Selections))
			}
		}
	}
	if !found {
		t.Fatal("target design handoff missing")
	}
	td, err := orch.RunTargetDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if td.Outcome == stageagent.OutcomeSucceeded {
		t.Fatal("hyper-v target design succeeded without cluster requirements")
	}
	if td.Outcome == stageagent.OutcomeFailed && td.FailureCategory == "platform_mismatch" {
		t.Fatal("hyper-v mapping was treated as a Classic requirements pause")
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	if st.State != store.StageAwaitingInput {
		t.Fatalf("target design state=%s outcome=%s failure=%s", st.State, td.Outcome, td.FailureCategory)
	}
	if !strings.Contains(string(td.Blockers), "Hyper-V cluster requirements are incomplete") {
		t.Fatalf("expected Hyper-V cluster pause, blockers=%s", string(td.Blockers))
	}
	decisions, _ := mem.ListDecisions(t.Context(), tenantID, projectID, store.DecisionOpen)
	var decision store.StageDecision
	for _, d := range decisions {
		if d.StageID == st.ID {
			decision = d
			break
		}
	}
	if decision.ID == "" {
		t.Fatal("missing hyper-v requirements decision")
	}
	reqs := map[string]any{
		"requirements": map[string]any{
			"hyperv": map[string]any{
				"cluster_name": "hv-lab",
				"nodes": []map[string]any{
					{"id": "n1", "logical_processors": 16, "memory_mib": 65536},
					{"id": "n2", "logical_processors": 16, "memory_mib": 65536},
				},
				"storage": map[string]any{"architecture": "CSV", "capacity_gb": 4000, "free_gb": 3000},
				"networks": []map[string]any{
					{"id": "mgmt", "name": "Management", "role": "management"},
					{"id": "cluster", "name": "Cluster", "role": "cluster"},
					{"id": "live", "name": "Live Migration", "role": "live_migration"},
					{"id": "vm", "name": "VM workload", "role": "vm_workload"},
				},
				"switches": []map[string]any{{"id": "vs1", "name": "VMSwitch"}},
			},
		},
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	if err := orch.AnswerTargetDesignDecision(t.Context(), tenantID, projectID, st, decision, st.StateVersion, reqs, userID, "cluster requirements"); err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	if st.State != store.StageAwaitingApproval {
		exec, _ := mem.GetExecution(t.Context(), tenantID, st.CurrentExecutionID)
		val, _ := mem.LatestValidation(t.Context(), tenantID, st.ID)
		t.Fatalf("target design state=%s outcome=%s failure=%s blockers=%s report=%s", st.State, exec.Outcome, exec.FailureCategory, string(exec.Blockers), string(val.Report))
	}
	exec, err = mem.GetExecution(t.Context(), tenantID, st.CurrentExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	outArt, err := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	var tdOut stageagent.TargetDesignOutput
	if err := json.Unmarshal(outArt.PayloadJSON, &tdOut); err != nil {
		t.Fatal(err)
	}
	if tdOut.TargetEnvironment != stageagent.TargetEnvironmentHyperV || len(tdOut.Options) < 2 || tdOut.RecommendedOption == "" {
		t.Fatalf("hyper-v output = %+v", tdOut)
	}
	if _, err := orch.ApproveTargetDesign(t.Context(), tenantID, projectID, outArt.ID, outArt.Version, outArt.SHA256, userID, tdOut.RecommendedOption); err != nil {
		t.Fatal(err)
	}
	handoffs, _ = mem.ListHandoffs(t.Context(), tenantID, projectID)
	pinned := false
	for _, h := range handoffs {
		if h.FromStage == stageagent.StageTargetDesign && h.Status == store.HandoffActive {
			pinned = true
			var sel map[string]any
			_ = json.Unmarshal(h.Selections, &sel)
			if sel["selected_option"] != tdOut.RecommendedOption {
				t.Fatalf("selected option not pinned: %s", string(h.Selections))
			}
		}
	}
	if !pinned {
		t.Fatal("approved hyper-v target design was not pinned")
	}
}

func TestHyperVTargetDesignRejectsClassicRequirements(t *testing.T) {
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
	exec, err := orch.RunProfileMapping(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	inArt, err := mem.GetArtifact(t.Context(), tenantID, st.LatestInputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if st.State == store.StageAwaitingInput {
		var sdOut stageagent.SourceDesignOutput
		_ = json.Unmarshal(sdArt.PayloadJSON, &sdOut)
		var entities []sdvmware.Entity
		_ = json.Unmarshal(sdOut.Topology.VMwareEntities, &entities)
		facts := []map[string]any{}
		for _, e := range entities {
			if e.Kind != sdvmware.KindVM || len(e.Disks) == 0 {
				continue
			}
			facts = append(facts, map[string]any{
				"resource_kind": "vm", "resource_id": e.ID,
				"boot_disk_id": e.Disks[0].ID, "boot_mode": "uefi",
				"guest_os": "Ubuntu Linux (64-bit)", "secure_boot": false,
			})
		}
		if _, err := orch.EditProfileMappingInput(t.Context(), tenantID, projectID, st.StateVersion, inArt.Version, map[string]any{
			"facts": facts,
		}, "supply boot facts", userID, true); err != nil {
			t.Fatal(err)
		}
		st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
		exec, err = mem.GetExecution(t.Context(), tenantID, st.CurrentExecutionID)
		if err != nil {
			t.Fatal(err)
		}
	}
	art, err := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	var out stageagent.ProfileMappingOutput
	if err := json.Unmarshal(art.PayloadJSON, &out); err != nil {
		t.Fatal(err)
	}
	blockers := []string{}
	for _, g := range out.Gaps {
		if g.Severity == "blocker" {
			blockers = append(blockers, g.GapID)
		}
	}
	if _, err := orch.ApproveProfileMappingWithGaps(t.Context(), tenantID, projectID, art.ID, art.Version, art.SHA256, userID, nil, blockers); err != nil {
		t.Fatal(err)
	}
	td, err := orch.RunTargetDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	inArt, err = mem.GetArtifact(t.Context(), tenantID, st.LatestInputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = orch.EditTargetDesignInput(t.Context(), tenantID, projectID, st.StateVersion, inArt.Version, map[string]any{
		"requirements": map[string]any{
			"name": "vpc", "access": "outbound_only", "address_prefix": "10.240.0.0/16",
			"subnet_cidr": "10.240.0.0/24", "ranges_reviewed": true,
			"placement": map[string]any{"classic_datacenter": "dal10", "region": "us-south", "zone": "us-south-1"},
		},
	}, "classic requirements on hyper-v project", userID, true)
	if err != nil {
		t.Fatal(err)
	}
	st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageTargetDesign)
	if st.State == store.StageAwaitingApproval {
		t.Fatal("classic VPC requirements were accepted on a Hyper-V project")
	}
	if td.Outcome == stageagent.OutcomeSucceeded {
		t.Fatal("target design succeeded before Classic requirements were rejected")
	}
}

func TestHyperVAutonomousBlockersWaitForApproval(t *testing.T) {
	mem, orch, tenantID, projectID, userID := vmwareSetup(t, stageagent.ModeAutonomous, nil, []string{"vm-1"})
	if _, _, _, err := orch.ImportRVTools(t.Context(), tenantID, projectID, 0, "export.xlsx", rvtoolsWorkbook(t), "", userID, false, false); err != nil {
		t.Fatal(err)
	}
	if _, err := orch.RunDiscovery(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := orch.RunSourceDesign(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0); err != nil {
		t.Fatal(err)
	}
	sd, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageSourceDesign)
	if sd.State != store.StageCompleted {
		t.Skipf("autonomous source design state=%s", sd.State)
	}
	exec, err := orch.RunProfileMapping(t.Context(), tenantID, projectID, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
	if st.State == store.StageAwaitingInput {
		inArt, _ := mem.GetArtifact(t.Context(), tenantID, st.LatestInputArtifactID)
		sdArt, _ := mem.GetArtifact(t.Context(), tenantID, sd.AcceptedOutputArtifactID)
		var sdOut stageagent.SourceDesignOutput
		_ = json.Unmarshal(sdArt.PayloadJSON, &sdOut)
		var entities []sdvmware.Entity
		_ = json.Unmarshal(sdOut.Topology.VMwareEntities, &entities)
		facts := []map[string]any{}
		for _, e := range entities {
			if e.Kind != sdvmware.KindVM || len(e.Disks) == 0 {
				continue
			}
			facts = append(facts, map[string]any{
				"resource_kind": "vm", "resource_id": e.ID,
				"boot_disk_id": e.Disks[0].ID, "boot_mode": "uefi",
				"guest_os": "Solaris 11", "secure_boot": false,
			})
		}
		if _, err := orch.EditProfileMappingInput(t.Context(), tenantID, projectID, st.StateVersion, inArt.Version, map[string]any{
			"facts": facts,
		}, "supply boot facts", userID, true); err != nil {
			t.Fatal(err)
		}
		st, _ = mem.GetStage(t.Context(), tenantID, projectID, stageagent.StageProfileMapping)
		exec, _ = mem.GetExecution(t.Context(), tenantID, st.CurrentExecutionID)
	}
	art, err := mem.GetArtifact(t.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	var out stageagent.ProfileMappingOutput
	_ = json.Unmarshal(art.PayloadJSON, &out)
	blockers := 0
	for _, g := range out.Gaps {
		if g.Severity == "blocker" {
			blockers++
		}
	}
	if blockers == 0 {
		t.Fatalf("expected blocker gaps, state=%s gaps=%+v", st.State, out.Gaps)
	}
	if st.State != store.StageAwaitingApproval {
		t.Fatalf("autonomous hyper-v blockers state=%s", st.State)
	}
}

func TestHyperVCatalogTool(t *testing.T) {
	mem := store.NewMemory()
	_, gw, _, _, _, _ := agentsorch.WireOrchestration(mem, toolgateway.DiscoveryDeps{}, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	tenantID := uuid.NewString()
	_ = mem.CreateTenant(t.Context(), store.Tenant{ID: tenantID, Status: store.TenantActive})
	env := stageagent.ExecutionEnvelope{
		ExecutionID: "e1", TenantID: tenantID, ProjectID: "p", AgentID: stageagent.AgentProfileMapping,
		FencingToken: 1,
	}
	if _, err := gw.InvokeFromEnvelope(t.Context(), env, stageagent.ProfileDesignReadonly, "profilemapping.load_catalog", map[string]any{
		"platform": stageagent.PlatformVMware,
	}); err != nil {
		t.Fatalf("load_catalog: %v", err)
	}
	if _, err := gw.InvokeFromEnvelope(t.Context(), env, stageagent.ProfileDesignReadonly, "profilemapping.map_profiles", map[string]any{
		"platform": stageagent.PlatformVMware, "source_design": map[string]any{}, "entities": []any{},
	}); err == nil {
		t.Fatal("classic payload accepted on hyper-v path")
	}
	if _, err := gw.InvokeFromEnvelope(t.Context(), env, stageagent.ProfileDesignReadonly, "profilemapping.map_profiles", map[string]any{
		"entities": []any{},
	}); err == nil {
		t.Fatal("vmware payload accepted on classic path")
	}
}
