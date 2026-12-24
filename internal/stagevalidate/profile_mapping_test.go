package stagevalidate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func TestValidateProfileMappingUnresolvedNeedsInput(t *testing.T) {
	out := stageagent.ProfileMappingOutput{
		SchemaVersion:      stageagent.SchemaProfileMappingOutput,
		PolicyVersion:      profilemapping.PolicyVersion,
		SourceDesignHash:   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		CatalogHash:        "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		ReadinessRulesHash: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		SelectedVMIDs:      []string{"1"},
		Mappings: []stageagent.ProfileMappingRow{{
			Resource: stageagent.ResourceInfoDTO{ID: "1", Kind: "vm"},
			Mapping:  stageagent.MappingMetaDTO{MappingStatus: "unresolved"},
		}},
		Readiness: []stageagent.ReadinessRowDTO{{
			ResourceID: "1", Score: 50, Status: profilemapping.ReadinessNotReady,
			Checks: []stageagent.ReadinessCheckDTO{{Category: "BOOT", Status: profilemapping.CheckFAIL, Code: "boot_disk_unknown"}},
		}},
	}
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	rep, err := ValidateProfileMapping(t.Context(), ProfileMappingInput{
		SourceVMIDs: []string{"1"}, ExecutionMode: stageagent.ModeGuided,
		ArtifactID: "a", ArtifactVersion: 1, ArtifactSHA256: hex.EncodeToString(sum[:]),
		ExecutionID: "e", Payload: payload,
		SourceDesignSHA256:  out.SourceDesignHash,
		ExpectedCatalogHash: out.CatalogHash,
		ExpectedRulesHash:   out.ReadinessRulesHash,
		ExpectedPolicy:      profilemapping.PolicyVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != stageagent.VerdictNeedsInput {
		t.Fatalf("verdict %s want NEEDS_INPUT report=%+v", rep.Verdict, rep)
	}
}

func TestValidateProfileMappingOSUnsupported(t *testing.T) {
	out := stageagent.ProfileMappingOutput{
		SchemaVersion:      stageagent.SchemaProfileMappingOutput,
		PolicyVersion:      profilemapping.PolicyVersion,
		SourceDesignHash:   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		CatalogHash:        "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		ReadinessRulesHash: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
		SelectedVMIDs:      []string{"1"},
		Mappings: []stageagent.ProfileMappingRow{{
			Resource:       stageagent.ResourceInfoDTO{ID: "1", Kind: "vm"},
			Mapping:        stageagent.MappingMetaDTO{MappingStatus: "mapped"},
			Selection:      stageagent.SelectionDTO{DefaultIntent: "balanced", SelectedIntent: "balanced", SelectedProfile: "cxf-2x4"},
			Options:        []stageagent.ProfileOptionDTO{{Intent: "balanced", Profile: "cxf-2x4", VCPUs: 2, RAMGB: 4, Family: "Compute"}},
			Recommendation: &stageagent.ProfileRecommendationDTO{Profile: "cxf-2x4", VCPUs: 2, RAMGB: 4},
		}},
		Readiness: []stageagent.ReadinessRowDTO{{
			ResourceID: "1", Score: 40, Status: profilemapping.ReadinessNotReady,
			Checks: []stageagent.ReadinessCheckDTO{{Category: "OS", Status: profilemapping.CheckFAIL, Code: "os_unsupported"}},
		}},
	}
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	rep, err := ValidateProfileMapping(t.Context(), ProfileMappingInput{
		SourceVMIDs: []string{"1"}, ExecutionMode: stageagent.ModeGuided,
		ArtifactID: "a", ArtifactVersion: 1, ArtifactSHA256: hex.EncodeToString(sum[:]),
		ExecutionID: "e", Payload: payload,
		SourceDesignSHA256:  out.SourceDesignHash,
		ExpectedCatalogHash: out.CatalogHash,
		ExpectedRulesHash:   out.ReadinessRulesHash,
		ExpectedPolicy:      profilemapping.PolicyVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != stageagent.VerdictUnsupported {
		t.Fatalf("verdict %s want UNSUPPORTED", rep.Verdict)
	}
}
