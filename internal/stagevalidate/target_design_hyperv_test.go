package stagevalidate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestHyperVOutputFailsClassicValidation(t *testing.T) {
	out := hyperVFixture()
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	rep, err := ValidateTargetDesign(t.Context(), TargetDesignInput{
		ExecutionMode: stageagent.ModeGuided, ArtifactID: "a1", ArtifactVersion: 1,
		ArtifactSHA256: hex.EncodeToString(sum[:]), ExecutionID: "e1", Payload: payload,
		ExpectedPolicyVersion: "target-design-v4",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict == stageagent.VerdictAccepted {
		t.Fatal("hyper-v output accepted by classic policy")
	}
}

func TestClassicOutputFailsHyperVValidation(t *testing.T) {
	out := stageagent.TargetDesignOutput{
		SchemaVersion: stageagent.SchemaTargetDesignOutput, Status: "PASS", PolicyVersion: "target-design-v4",
		Requirements:      stageagent.TargetDesignRequirements{Name: "migration", Access: "outbound_only", RangesReviewed: true, SubnetCIDR: "10.240.0.0/26", AddressPrefix: "10.240.0.0/24"},
		Options:           []stageagent.TargetDesignOptionDTO{{ID: "outbound_only_sg", SubnetCIDR: "10.240.0.0/26", AddressPrefix: "10.240.0.0/24", DefaultSGAction: "deny", Workloads: []stageagent.TargetDesignWorkloadDTO{{SourceKey: "vm:1", ID: "planned-1"}}}},
		OptionComparison:  []stageagent.TargetDesignOptionComparisonDTO{{OptionID: "outbound_only_sg", Recommended: true}},
		IPMappings:        []stageagent.TargetDesignIPMappingDTO{{SourceResourceID: "vm:1", TargetIP: "10.240.0.4"}},
		RecommendedOption: "outbound_only_sg", SGPolicyHash: "abc",
	}
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	rep, err := ValidateTargetDesign(t.Context(), TargetDesignInput{
		ExecutionMode: stageagent.ModeGuided, ArtifactID: "a1", ArtifactVersion: 1,
		ArtifactSHA256: hex.EncodeToString(sum[:]), ExecutionID: "e1", Payload: payload,
		ExpectedPolicyVersion: "hyperv-target-design-v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict == stageagent.VerdictAccepted {
		t.Fatal("classic output accepted as hyper-v")
	}
}

func TestHyperVOutputAccepted(t *testing.T) {
	out := hyperVFixture()
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	rep, err := ValidateTargetDesign(t.Context(), TargetDesignInput{
		ExecutionMode: stageagent.ModeGuided, ArtifactID: "a1", ArtifactVersion: 1,
		ArtifactSHA256: hex.EncodeToString(sum[:]), ExecutionID: "e1", Payload: payload,
		ExpectedPolicyVersion: "hyperv-target-design-v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict=%s levels=%+v", rep.Verdict, rep.Levels)
	}
}

func hyperVFixture() stageagent.TargetDesignOutput {
	opt := func(id string, rec bool) (stageagent.TargetDesignOptionDTO, stageagent.TargetDesignOptionComparisonDTO) {
		return stageagent.TargetDesignOptionDTO{
			ID: id, Name: id, Workloads: []stageagent.TargetDesignWorkloadDTO{{SourceKey: "vm-1", ID: "vm-1"}},
			HyperV: &stageagent.TargetDesignHyperVOptionDTO{
				ClusterName: "hv-lab", StorageArchitecture: "CSV",
				Sizing:   stageagent.TargetDesignHyperVSizingDTO{PolicyID: "hyperv-cluster-sizing", PolicyVersion: "hyperv-target-design-v1", PolicyHash: "abc", Fits: true},
				Failover: stageagent.TargetDesignHyperVFailoverDTO{Tolerance: 1, Passed: true, Evidence: []string{"ok"}},
			},
		}, stageagent.TargetDesignOptionComparisonDTO{OptionID: id, Recommended: rec}
	}
	a, ac := opt("hv_balanced", true)
	b, bc := opt("hv_headroom", false)
	return stageagent.TargetDesignOutput{
		SchemaVersion: stageagent.SchemaTargetDesignOutput, Status: "PASS", PolicyVersion: "hyperv-target-design-v1",
		TargetEnvironment: stageagent.TargetEnvironmentHyperV, MigrationPath: stageagent.MigrationPathVMwareToHyperV,
		SizingPolicyHash: "abc",
		Requirements: stageagent.TargetDesignRequirements{HyperV: &stageagent.TargetDesignHyperVRequirements{
			ClusterName: "hv-lab", Storage: stageagent.TargetDesignHyperVStorage{Architecture: "CSV", CapacityGB: 1000},
		}},
		Options: []stageagent.TargetDesignOptionDTO{a, b}, OptionComparison: []stageagent.TargetDesignOptionComparisonDTO{ac, bc},
		RecommendedOption: "hv_balanced",
	}
}
