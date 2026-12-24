package stagevalidate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping/hyperv"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func hyperVOutput(t *testing.T) stageagent.ProfileMappingOutput {
	t.Helper()
	cat, err := hyperv.Load()
	if err != nil {
		t.Fatal(err)
	}
	checks := []stageagent.ReadinessCheckDTO{}
	for _, c := range []string{"OS", "DISK", "BOOT", "NETWORK", "WORKLOAD"} {
		checks = append(checks, stageagent.ReadinessCheckDTO{Category: c, Status: hyperv.CheckPASS, Code: "ok"})
	}
	return stageagent.ProfileMappingOutput{
		SchemaVersion:      stageagent.SchemaProfileMappingOutput,
		PolicyVersion:      hyperv.PolicyVersion,
		SourceDesignHash:   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		CatalogHash:        cat.CatalogHash,
		ReadinessRulesHash: cat.RulesHash,
		SelectedVMIDs:      []string{"1"},
		Platform:           stageagent.PlatformVMware,
		TargetEnvironment:  stageagent.TargetEnvironmentHyperV,
		MigrationPath:      stageagent.MigrationPathVMwareToHyperV,
		Mappings: []stageagent.ProfileMappingRow{{
			Resource:  stageagent.ResourceInfoDTO{ID: "1", Kind: "vm"},
			Mapping:   stageagent.ProfileMappingRow{}.Mapping,
			Selection: stageagent.SelectionDTO{DefaultIntent: hyperv.IntentPreserveFirmware, SelectedIntent: hyperv.IntentPreserveFirmware},
			HyperVTarget: &stageagent.HyperVTargetDTO{
				ProfileID: "hyperv-gen1-windows", Generation: 1, Firmware: "bios",
				BootDiskID: "d0", BootDiskSource: "evidence",
				Disks: []stageagent.HyperVDiskDTO{{SourceDiskID: "d0", Boot: true, BootSource: "evidence", Controller: "ide", Format: "vhdx"}},
			},
			HyperVOptions: []stageagent.HyperVOptionDTO{{Intent: hyperv.IntentPreserveFirmware, ProfileID: "hyperv-gen1-windows", Generation: 1, Firmware: "bios"}},
		}},
		Readiness: []stageagent.ReadinessRowDTO{{
			ResourceID: "1", Score: 100, Status: hyperv.Ready, Checks: checks,
		}},
	}
}

func validateHyperV(t *testing.T, out stageagent.ProfileMappingOutput, mode string) Report {
	t.Helper()
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	rep, err := ValidateProfileMapping(t.Context(), ProfileMappingInput{
		SourceVMIDs: []string{"1"}, ExecutionMode: mode,
		ArtifactID: "a", ArtifactVersion: 1, ArtifactSHA256: hex.EncodeToString(sum[:]),
		ExecutionID: "e", Payload: payload,
		SourceDesignSHA256: out.SourceDesignHash,
	})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestValidateHyperVAcceptsMapping(t *testing.T) {
	out := hyperVOutput(t)
	out.Mappings[0].Mapping.MappingStatus = "mapped"
	rep := validateHyperV(t, out, stageagent.ModeGuided)
	if rep.Verdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict %s report=%+v", rep.Verdict, rep)
	}
}

func TestValidateHyperVBlockerDoesNotFailStage(t *testing.T) {
	out := hyperVOutput(t)
	out.Mappings[0].Mapping.MappingStatus = "mapped"
	gap := stageagent.HyperVGapDTO{GapID: "1:workload:passthrough_devices", ResourceID: "1", Category: "WORKLOAD", Severity: "blocker", Code: "passthrough_devices"}
	out.Gaps = []stageagent.HyperVGapDTO{gap}
	out.Mappings[0].Gaps = []stageagent.HyperVGapDTO{gap}
	out.Readiness[0].Status = hyperv.NotReady
	out.Readiness[0].Checks[4].Status = hyperv.CheckFAIL
	out.Readiness[0].Checks[4].Code = "passthrough_devices"
	rep := validateHyperV(t, out, stageagent.ModeAutonomous)
	if rep.Verdict != stageagent.VerdictAccepted {
		t.Fatalf("verdict %s report=%+v", rep.Verdict, rep)
	}
	if rep.Acceptance != stageagent.AcceptancePendingApproval {
		t.Fatalf("acceptance %s", rep.Acceptance)
	}
}

func TestValidateHyperVBlockerCannotBeReady(t *testing.T) {
	out := hyperVOutput(t)
	out.Mappings[0].Mapping.MappingStatus = "mapped"
	out.Gaps = []stageagent.HyperVGapDTO{{GapID: "1:os:os_unsupported", ResourceID: "1", Category: "OS", Severity: "blocker", Code: "os_unsupported"}}
	rep := validateHyperV(t, out, stageagent.ModeGuided)
	if rep.Verdict != stageagent.VerdictRejected {
		t.Fatalf("verdict %s", rep.Verdict)
	}
}

func TestValidateHyperVHashMismatch(t *testing.T) {
	out := hyperVOutput(t)
	out.Mappings[0].Mapping.MappingStatus = "mapped"
	out.CatalogHash = "bad"
	rep := validateHyperV(t, out, stageagent.ModeGuided)
	if rep.Verdict != stageagent.VerdictRejected {
		t.Fatalf("verdict %s", rep.Verdict)
	}
}

func TestValidateHyperVPlatformMismatch(t *testing.T) {
	out := hyperVOutput(t)
	out.Mappings[0].Mapping.MappingStatus = "mapped"
	out.TargetEnvironment = stageagent.TargetEnvironmentVPC
	rep := validateHyperV(t, out, stageagent.ModeGuided)
	if rep.Verdict != stageagent.VerdictRejected {
		t.Fatalf("verdict %s", rep.Verdict)
	}
}

func TestValidateHyperVInferredBootDisk(t *testing.T) {
	out := hyperVOutput(t)
	out.Mappings[0].Mapping.MappingStatus = "mapped"
	out.Mappings[0].HyperVTarget.BootDiskSource = "inferred"
	rep := validateHyperV(t, out, stageagent.ModeGuided)
	if rep.Verdict != stageagent.VerdictRejected {
		t.Fatalf("verdict %s", rep.Verdict)
	}
}

func TestValidateHyperVGenerationMismatch(t *testing.T) {
	out := hyperVOutput(t)
	out.Mappings[0].Mapping.MappingStatus = "mapped"
	out.Mappings[0].HyperVTarget.Generation = 2
	out.Mappings[0].HyperVTarget.Firmware = "uefi"
	rep := validateHyperV(t, out, stageagent.ModeGuided)
	if rep.Verdict != stageagent.VerdictRejected {
		t.Fatalf("verdict %s", rep.Verdict)
	}
}

func TestValidateHyperVMissingInfoNeedsInput(t *testing.T) {
	out := hyperVOutput(t)
	out.Mappings[0].Mapping.MappingStatus = "unresolved"
	out.Mappings[0].HyperVTarget = nil
	gap := stageagent.HyperVGapDTO{GapID: "1:boot:firmware_unknown", ResourceID: "1", Category: "BOOT", Severity: "blocker", Code: "firmware_unknown", MissingInfo: true}
	out.Gaps = []stageagent.HyperVGapDTO{gap}
	out.Mappings[0].Gaps = []stageagent.HyperVGapDTO{gap}
	out.Readiness[0].Status = hyperv.NotReady
	rep := validateHyperV(t, out, stageagent.ModeGuided)
	if rep.Verdict != stageagent.VerdictNeedsInput {
		t.Fatalf("verdict %s report=%+v", rep.Verdict, rep)
	}
}

func TestValidateClassicRejectsHyperVPayload(t *testing.T) {
	out := hyperVOutput(t)
	out.Platform = ""
	out.TargetEnvironment = ""
	out.MigrationPath = ""
	out.PolicyVersion = ""
	payload, _ := json.Marshal(out)
	sum := sha256.Sum256(payload)
	rep, err := ValidateProfileMapping(t.Context(), ProfileMappingInput{
		SourceVMIDs: []string{"1"}, ExecutionMode: stageagent.ModeGuided,
		ArtifactID: "a", ArtifactVersion: 1, ArtifactSHA256: hex.EncodeToString(sum[:]),
		ExecutionID: "e", Payload: payload,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != stageagent.VerdictRejected {
		t.Fatalf("verdict %s", rep.Verdict)
	}
}
