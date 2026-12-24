package stagevalidate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestValidateTargetDesignNeedsIPMappings(t *testing.T) {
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
		OptionComparison:  []stageagent.TargetDesignOptionComparisonDTO{{OptionID: "outbound_only_sg", Recommended: true}},
		RecommendedOption: "outbound_only_sg",
		SGPolicyHash:      "abc",
	}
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
	if rep.Verdict != stageagent.VerdictNeedsInput {
		t.Fatalf("verdict=%s want NEEDS_INPUT", rep.Verdict)
	}
}

func TestValidateTargetDesignAccepted(t *testing.T) {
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
	rep, err := ValidateTargetDesign(t.Context(), TargetDesignInput{
		ExecutionMode: stageagent.ModeAutonomous, ArtifactID: "a1", ArtifactVersion: 1,
		ArtifactSHA256: hex.EncodeToString(sum[:]), ExecutionID: "e1", Payload: payload,
		ExpectedPolicyVersion: "target-design-v4",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict=%s", rep.Verdict)
	}
}
