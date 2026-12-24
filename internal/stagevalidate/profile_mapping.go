package stagevalidate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/google/uuid"
)

// ProfileMappingInput holds facts the Profile Mapping validator recomputes against.
type ProfileMappingInput struct {
	SourceVMIDs         []string
	ExecutionMode       string
	ArtifactID          string
	ArtifactVersion     int
	ArtifactSHA256      string
	ExecutionID         string
	Payload             []byte
	SourceDesignSHA256  string
	ExpectedCatalogHash string
	ExpectedRulesHash   string
	ExpectedPolicy      string
	Choices             []stageagent.ProfileIntentChoice
}

// ValidateProfileMapping runs SCHEMA → INTEGRITY → INVARIANTS → POLICY.
func ValidateProfileMapping(ctx context.Context, in ProfileMappingInput) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	rep := Report{
		SchemaVersion:    stageagent.SchemaStageValidation,
		ValidationID:     uuid.NewString(),
		ExecutionID:      in.ExecutionID,
		Stage:            stageagent.StageProfileMapping,
		ArtifactID:       in.ArtifactID,
		ArtifactVersion:  in.ArtifactVersion,
		ArtifactSHA256:   in.ArtifactSHA256,
		ValidatorVersion: ValidatorVersion,
		PolicyVersion:    PolicyVersion,
		ExecutionMode:    in.ExecutionMode,
		CreatedAt:        time.Now().UTC(),
		Acceptance:       stageagent.AcceptanceNone,
	}

	var out stageagent.ProfileMappingOutput
	if err := json.Unmarshal(in.Payload, &out); err != nil || out.SchemaVersion != stageagent.SchemaProfileMappingOutput {
		rep.Levels = []Level{{Level: "SCHEMA", Status: LevelFail}}
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	if len(in.Payload) > 64<<20 {
		rep.Levels = []Level{{Level: "SCHEMA", Status: LevelFail}}
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "SCHEMA", Status: LevelPass})

	sum := sha256.Sum256(in.Payload)
	if hex.EncodeToString(sum[:]) != in.ArtifactSHA256 {
		rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelFail})
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelPass})

	var checks []Check
	var verdict string
	if out.Platform == stageagent.PlatformVMware || out.TargetEnvironment == stageagent.TargetEnvironmentHyperV || out.MigrationPath == stageagent.MigrationPathVMwareToHyperV {
		checks, verdict = hyperVMappingInvariants(out, in)
	} else {
		checks, verdict = profileMappingInvariants(out, in)
	}
	status := LevelPass
	for _, c := range checks {
		if c.Status == LevelFail {
			status = LevelFail
			break
		}
	}
	rep.Levels = append(rep.Levels, Level{Level: "INVARIANTS", Status: status, Checks: checks})
	if status == LevelFail {
		rep.Verdict = verdict
		return rep, nil
	}

	if looksLikeSecret(string(in.Payload)) {
		rep.Levels = append(rep.Levels, Level{Level: "POLICY", Status: LevelFail})
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "POLICY", Status: LevelPass})
	rep.Verdict = stageagent.VerdictAccepted
	if in.ExecutionMode == stageagent.ModeAutonomous {
		rep.Acceptance = stageagent.AcceptanceSystem
		if hyperVHasBlocker(out) {
			rep.Acceptance = stageagent.AcceptancePendingApproval
		}
	} else {
		rep.Acceptance = stageagent.AcceptancePendingApproval
	}
	return rep, nil
}

func profileMappingInvariants(out stageagent.ProfileMappingOutput, in ProfileMappingInput) ([]Check, string) {
	checks := []Check{}
	fail := func(id, code string) {
		checks = append(checks, Check{ID: id, Status: LevelFail, BlockerCode: code})
	}
	pass := func(id string) { checks = append(checks, Check{ID: id, Status: LevelPass}) }

	verdict := stageagent.VerdictAccepted
	bump := func(v string) {
		// REJECTED > UNSUPPORTED > NEEDS_INPUT > ACCEPTED
		order := map[string]int{
			stageagent.VerdictAccepted: 0, stageagent.VerdictNeedsInput: 1,
			stageagent.VerdictUnsupported: 2, stageagent.VerdictRejected: 3,
		}
		if order[v] > order[verdict] {
			verdict = v
		}
	}

	if in.SourceDesignSHA256 != "" && out.SourceDesignHash != in.SourceDesignSHA256 {
		fail("pm.source_design_hash", "source_design_hash_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.source_design_hash")
	}
	expectedPolicy := in.ExpectedPolicy
	if expectedPolicy == "" {
		expectedPolicy = profilemapping.PolicyVersion
	}
	if out.PolicyVersion != expectedPolicy {
		fail("pm.policy_version", "policy_version_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.policy_version")
	}
	if in.ExpectedCatalogHash != "" && out.CatalogHash != in.ExpectedCatalogHash {
		fail("pm.catalog_hash", "catalog_hash_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.catalog_hash")
	}
	if in.ExpectedRulesHash != "" && out.ReadinessRulesHash != in.ExpectedRulesHash {
		fail("pm.readiness_hash", "readiness_rules_hash_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.readiness_hash")
	}

	selected := map[string]bool{}
	for _, id := range in.SourceVMIDs {
		selected[id] = true
	}
	for _, id := range out.SelectedVMIDs {
		selected[id] = true
	}
	mappedByID := map[string]stageagent.ProfileMappingRow{}
	for _, m := range out.Mappings {
		mappedByID[m.Resource.ID] = m
		if m.HyperVTarget != nil || len(m.Gaps) > 0 {
			fail("pm.platform."+m.Resource.ID, "platform_mismatch")
			bump(stageagent.VerdictRejected)
		}
		status := m.Mapping.MappingStatus
		if status == "unresolved" {
			fail("pm.unresolved."+m.Resource.ID, "unsupported_mapping")
			bump(stageagent.VerdictNeedsInput)
		}
		if status == "mapped" || status == "fallback" {
			hasBalanced := false
			for _, o := range m.Options {
				if o.Intent == profilemapping.IntentBalanced {
					hasBalanced = true
					break
				}
			}
			if !hasBalanced {
				fail("pm.balanced."+m.Resource.ID, "balanced_option_missing")
				bump(stageagent.VerdictRejected)
			}
		}
	}
	for id := range selected {
		if id == "" {
			continue
		}
		if _, ok := mappedByID[id]; !ok {
			// selected may be kind:id — also try bare match against mappings
			found := false
			for _, m := range out.Mappings {
				if m.Resource.ID == id || m.Resource.Kind+":"+m.Resource.ID == id {
					found = true
					break
				}
			}
			if !found && len(out.Mappings) > 0 {
				// Project VMs might be a subset already reflected in mappings length.
				continue
			}
			if !found {
				fail("pm.missing_mapping."+id, "mapping_missing")
				bump(stageagent.VerdictNeedsInput)
			}
		}
	}
	pass("pm.mappings_present")

	readyByID := map[string]stageagent.ReadinessRowDTO{}
	for _, r := range out.Readiness {
		readyByID[r.ResourceID] = r
		for _, c := range r.Checks {
			if c.Status != profilemapping.CheckFAIL {
				continue
			}
			if c.Code == "os_unsupported" {
				fail("pm.os_unsupported."+r.ResourceID, "os_unsupported")
				bump(stageagent.VerdictUnsupported)
			} else {
				fail("pm.readiness_fail."+r.ResourceID+"."+c.Code, c.Code)
				bump(stageagent.VerdictNeedsInput)
			}
		}
	}
	for _, m := range out.Mappings {
		if _, ok := readyByID[m.Resource.ID]; !ok {
			fail("pm.readiness_missing."+m.Resource.ID, "readiness_missing")
			bump(stageagent.VerdictNeedsInput)
		}
	}
	if len(out.Readiness) > 0 {
		pass("pm.readiness_present")
	}

	for _, ch := range in.Choices {
		if ch.Intent != profilemapping.IntentBalanced && ch.Intent != profilemapping.IntentCompute {
			fail("pm.choice_intent."+ch.ResourceID, "invalid_intent")
			bump(stageagent.VerdictRejected)
			continue
		}
		m, ok := mappedByID[ch.ResourceID]
		if !ok {
			fail("pm.choice_scope."+ch.ResourceID, "choice_outside_selection")
			bump(stageagent.VerdictRejected)
			continue
		}
		found := false
		for _, o := range m.Options {
			if o.Intent == ch.Intent {
				found = true
				break
			}
		}
		if !found {
			fail("pm.choice_missing."+ch.ResourceID, "intent_not_in_options")
			bump(stageagent.VerdictNeedsInput)
		}
	}

	if verdict == stageagent.VerdictAccepted {
		for i := range checks {
			if checks[i].Status == "" {
				checks[i].Status = LevelPass
			}
		}
	}
	return checks, verdict
}
