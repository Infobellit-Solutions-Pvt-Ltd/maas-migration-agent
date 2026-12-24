package profilemapping

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestScoreReadinessWeightsAndStatuses(t *testing.T) {
	gb := 50.0
	resources := []classic.Resource{{
		Kind: "vm", ID: "1", OS: "Ubuntu", OSVersion: "22.04",
		PrivateIP: "10.0.0.1", VLANIDs: []string{"10"}, SubnetIDs: []string{"20"},
		Disks: []classic.Disk{{ID: "disk-1", CapacityGB: &gb}},
	}}

	got, hash, err := ScoreReadiness(resources, nil, []string{"1"})
	if err != nil || hash == "" || len(got) != 1 {
		t.Fatalf("score: %+v %v", got, err)
	}
	if got[0].Status != ReadinessNotReady || got[0].Score >= 100 {
		t.Fatalf("expected NOT_READY incomplete score, got %+v", got[0])
	}

	facts := []WorkloadFacts{{ResourceKind: "vm", ResourceID: "1", BootDiskID: "disk-1", BootMode: "bios"}}
	got, _, err = ScoreReadiness(resources, facts, []string{"1"})
	if err != nil || got[0].Status != ReadinessReady || got[0].Score != 100 {
		t.Fatalf("expected READY 100, got %+v err=%v", got, err)
	}

	resources[0].OS = "ObscureOS"
	got, _, err = ScoreReadiness(resources, facts, []string{"1"})
	if err != nil || got[0].Status != ReadinessNotReady {
		t.Fatalf("expected os_unsupported NOT_READY, got %+v", got)
	}
	found := false
	for _, c := range got[0].Checks {
		if c.Code == "os_unsupported" && c.Status == CheckFAIL {
			found = true
		}
	}
	if !found {
		t.Fatal("missing os_unsupported check")
	}
}

func TestScoreReadinessAppliesClassicVolumeLimits(t *testing.T) {
	boot, data := 2500.0, 17000.0
	resources := []classic.Resource{{
		Kind: "vm", ID: "1", OS: "Ubuntu", OSVersion: "22.04",
		PrivateIP: "10.0.0.1", VLANIDs: []string{"10"}, SubnetIDs: []string{"20"},
		Disks: []classic.Disk{{ID: "disk-1", CapacityGB: &boot}},
	}}
	facts := []WorkloadFacts{{ResourceKind: "vm", ResourceID: "1", BootDiskID: "disk-1", BootMode: "bios"}}
	got, _, err := ScoreReadiness(resources, facts, []string{"1"})
	if err != nil || len(got) != 1 {
		t.Fatalf("score: %+v %v", got, err)
	}
	found := false
	for _, c := range got[0].Checks {
		if c.Category == "DISK" && c.Status == CheckFAIL && c.Code == "disk_exceeds_volume_limit" {
			found = true
		}
	}
	if !found || got[0].Status != ReadinessNotReady {
		t.Fatalf("boot volume limit not applied: %+v", got[0])
	}
	resources[0].Disks = []classic.Disk{{ID: "disk-1", CapacityGB: &data}}
	got, _, err = ScoreReadiness(resources, []WorkloadFacts{{ResourceKind: "vm", ResourceID: "1", BootMode: "bios"}}, []string{"1"})
	if err != nil || got[0].Status != ReadinessNotReady {
		t.Fatalf("data volume limit not applied: %+v err=%v", got, err)
	}
}

func TestBuildViewHyperV(t *testing.T) {
	out := stageagent.ProfileMappingOutput{
		Platform: stageagent.PlatformVMware, TargetEnvironment: stageagent.TargetEnvironmentHyperV,
		MigrationPath: stageagent.MigrationPathVMwareToHyperV,
		Mappings: []stageagent.ProfileMappingRow{{
			Resource:     stageagent.ResourceInfoDTO{ID: "1", Kind: "vm"},
			HyperVTarget: &stageagent.HyperVTargetDTO{ProfileID: "hyperv-gen2-linux", Generation: 2},
			Gaps:         []stageagent.HyperVGapDTO{{GapID: "1:os:os_eol", ResourceID: "1", Severity: "warning", Code: "os_eol"}},
		}},
		Gaps:      []stageagent.HyperVGapDTO{{GapID: "1:os:os_eol", ResourceID: "1", Severity: "warning", Code: "os_eol"}},
		Readiness: []stageagent.ReadinessRowDTO{{ResourceID: "1", Status: ReadinessReadyWithWarn}},
	}
	view := BuildView(out, nil, nil)
	if view.Platform != stageagent.PlatformVMware || view.TargetEnvironment != stageagent.TargetEnvironmentHyperV {
		t.Fatalf("view platform=%+v", view)
	}
	if view.Summary.OpenGaps != 1 || view.Servers[0].HyperVTarget == nil {
		t.Fatalf("hyper-v view=%+v", view)
	}
}

func TestBuildViewSummary(t *testing.T) {
	cpu := 2
	out := BuildStageOutput(
		stageagent.NewProfileMappingInput(stageagent.ArtifactRef{ArtifactID: "a", Version: 1, SHA256: "x"}, 77, []string{"1"}),
		Result{
			PolicyVersion: PolicyVersion,
			Mappings: []Mapping{{
				Resource:       ResourceInfo{ID: "1", Kind: "vm"},
				Mapping:        MappingMeta{MappingStatus: "mapped"},
				Recommendation: &Recommendation{Profile: "cxf-2x4", VCPUs: 2, RAMGB: 4, Family: "Compute"},
				Options:        []ProfileOption{{Intent: IntentBalanced, Profile: "cxf-2x4", VCPUs: 2, RAMGB: 4, Family: "Compute"}},
				Selection:      Selection{DefaultIntent: IntentBalanced, SelectedIntent: IntentBalanced, SelectedProfile: "cxf-2x4"},
				View:           &MappingView{SourceLabel: "Classic VSI", SourceVCPUs: &cpu, MappingGuidance: "ok"},
			}},
			Readiness: []ReadinessAssessment{{
				ResourceID: "1", ResourceKind: "vm", Score: 80, Status: ReadinessReadyWithWarn,
				Checks: []ReadinessCheck{{Category: "BOOT", Status: CheckWARN, Code: "boot_mode_unknown"}},
			}},
		},
	)
	view := BuildView(out, map[string]string{"1": "ubuntu-test"}, map[string]string{"1": "Ubuntu"})
	if view.Summary.TotalServers != 1 || view.Summary.NeedsAttention != 1 || len(view.Servers) != 1 {
		t.Fatalf("view summary: %+v", view.Summary)
	}
	if view.Servers[0].ServerName != "ubuntu-test" || view.Servers[0].Compute == nil {
		t.Fatalf("server view: %+v", view.Servers[0])
	}
}
