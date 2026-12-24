package stagevalidate

import (
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping/hyperv"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func hyperVHasBlocker(out stageagent.ProfileMappingOutput) bool {
	if out.TargetEnvironment != stageagent.TargetEnvironmentHyperV && out.Platform != stageagent.PlatformVMware {
		return false
	}
	for _, g := range out.Gaps {
		if g.Severity == hyperv.SeverityBlocker {
			return true
		}
	}
	for _, m := range out.Mappings {
		for _, g := range m.Gaps {
			if g.Severity == hyperv.SeverityBlocker {
				return true
			}
		}
	}
	return false
}

func bareVMID(id string) string {
	id = strings.TrimSpace(id)
	for _, p := range []string{"vm:", "virtual_guest:"} {
		if rest, ok := strings.CutPrefix(id, p); ok {
			return rest
		}
	}
	return id
}

func hyperVAliasMapped(id string, mapped map[string]stageagent.ProfileMappingRow, skipped map[string]bool) bool {
	for mappedID := range mapped {
		if strings.HasSuffix(mappedID, "/"+id) {
			return true
		}
	}
	for skippedID := range skipped {
		if strings.HasSuffix(skippedID, "/"+id) {
			return true
		}
	}
	return false
}

func hyperVMappingInvariants(out stageagent.ProfileMappingOutput, in ProfileMappingInput) ([]Check, string) {
	checks := []Check{}
	fail := func(id, code string) {
		checks = append(checks, Check{ID: id, Status: LevelFail, BlockerCode: code})
	}
	pass := func(id string) { checks = append(checks, Check{ID: id, Status: LevelPass}) }
	verdict := stageagent.VerdictAccepted
	bump := func(v string) {
		order := map[string]int{
			stageagent.VerdictAccepted: 0, stageagent.VerdictNeedsInput: 1,
			stageagent.VerdictUnsupported: 2, stageagent.VerdictRejected: 3,
		}
		if order[v] > order[verdict] {
			verdict = v
		}
	}

	if out.Platform != stageagent.PlatformVMware || out.TargetEnvironment != stageagent.TargetEnvironmentHyperV || out.MigrationPath != stageagent.MigrationPathVMwareToHyperV {
		fail("pm.hyperv.platform", "platform_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.hyperv.platform")
	}
	if in.SourceDesignSHA256 != "" && out.SourceDesignHash != in.SourceDesignSHA256 {
		fail("pm.source_design_hash", "source_design_hash_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.source_design_hash")
	}
	expectedPolicy := in.ExpectedPolicy
	if expectedPolicy == "" {
		expectedPolicy = hyperv.PolicyVersion
	}
	if out.PolicyVersion != expectedPolicy || out.PolicyVersion != hyperv.PolicyVersion {
		fail("pm.policy_version", "policy_version_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.policy_version")
	}
	cat, catErr := hyperv.Load()
	wantCat, wantRules := in.ExpectedCatalogHash, in.ExpectedRulesHash
	if catErr == nil {
		if wantCat == "" {
			wantCat = cat.CatalogHash
		}
		if wantRules == "" {
			wantRules = cat.RulesHash
		}
		if wantCat != cat.CatalogHash || wantRules != cat.RulesHash {
			fail("pm.hyperv.catalog_expected", "catalog_hash_mismatch")
			bump(stageagent.VerdictRejected)
		}
	}
	if wantCat != "" && out.CatalogHash != wantCat {
		fail("pm.catalog_hash", "catalog_hash_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.catalog_hash")
	}
	if wantRules != "" && out.ReadinessRulesHash != wantRules {
		fail("pm.readiness_hash", "readiness_rules_hash_mismatch")
		bump(stageagent.VerdictRejected)
	} else {
		pass("pm.readiness_hash")
	}

	mappedByID := map[string]stageagent.ProfileMappingRow{}
	for _, m := range out.Mappings {
		id := bareVMID(m.Resource.ID)
		if _, dup := mappedByID[id]; dup {
			fail("pm.hyperv.duplicate_mapping."+id, "duplicate_mapping")
			bump(stageagent.VerdictRejected)
		}
		mappedByID[id] = m
		if m.VSITarget != nil || m.Recommendations != nil {
			fail("pm.hyperv.classic_payload."+id, "platform_mismatch")
			bump(stageagent.VerdictRejected)
		}
	}
	skipped := map[string]bool{}
	for _, s := range out.SkippedResources {
		skipped[bareVMID(s.Resource.ID)] = true
	}
	selected := out.SelectedVMIDs
	if len(selected) == 0 {
		selected = in.SourceVMIDs
	}
	for _, id := range selected {
		id = bareVMID(id)
		if id == "" {
			continue
		}
		if _, ok := mappedByID[id]; ok || skipped[id] || hyperVAliasMapped(id, mappedByID, skipped) {
			continue
		}
		fail("pm.missing_mapping."+id, "mapping_missing")
		bump(stageagent.VerdictRejected)
	}
	pass("pm.mappings_present")

	readyByID := map[string]stageagent.ReadinessRowDTO{}
	for _, r := range out.Readiness {
		id := bareVMID(r.ResourceID)
		if _, dup := readyByID[id]; dup {
			fail("pm.hyperv.duplicate_readiness."+id, "duplicate_readiness")
			bump(stageagent.VerdictRejected)
		}
		readyByID[id] = r
	}

	missing := false
	for id, m := range mappedByID {
		r, ok := readyByID[id]
		if !ok {
			fail("pm.readiness_missing."+id, "readiness_missing")
			bump(stageagent.VerdictRejected)
			continue
		}
		cats := map[string]bool{}
		failed := false
		for _, c := range r.Checks {
			cats[c.Category] = true
			if c.Status != hyperv.CheckPASS && c.Status != hyperv.CheckWARN && c.Status != hyperv.CheckFAIL {
				fail("pm.hyperv.check_status."+id+"."+c.Category, "invalid_check_status")
				bump(stageagent.VerdictRejected)
			}
			if c.Status == hyperv.CheckFAIL {
				failed = true
			}
		}
		for _, cat := range []string{"OS", "DISK", "BOOT", "NETWORK", "WORKLOAD"} {
			if !cats[cat] {
				fail("pm.hyperv.category."+id+"."+cat, "readiness_category_missing")
				bump(stageagent.VerdictRejected)
			}
		}
		blocker := false
		bootUnknown := false
		gaps := append([]stageagent.HyperVGapDTO{}, m.Gaps...)
		for _, g := range out.Gaps {
			if bareVMID(g.ResourceID) == id {
				gaps = append(gaps, g)
			}
		}
		for _, g := range gaps {
			if g.Severity == hyperv.SeverityBlocker {
				blocker = true
			}
			if g.MissingInfo && g.Severity == hyperv.SeverityBlocker {
				missing = true
			}
			if g.Code == "boot_disk_unknown" {
				bootUnknown = true
			}
		}
		if (failed || blocker) && (r.Status == hyperv.Ready || r.Status == hyperv.ReadyWithWarnings) {
			fail("pm.hyperv.blocker_ready."+id, "blocker_marked_ready")
			bump(stageagent.VerdictRejected)
		}
		if m.HyperVTarget == nil {
			if m.Mapping.MappingStatus != "unresolved" {
				fail("pm.hyperv.target_missing."+id, "hyperv_target_missing")
				bump(stageagent.VerdictRejected)
			}
			continue
		}
		t := m.HyperVTarget
		if t.BootDiskID == "" {
			if !bootUnknown {
				fail("pm.hyperv.boot_disk."+id, "boot_disk_unrecorded")
				bump(stageagent.VerdictRejected)
			}
		} else if t.BootDiskSource != "evidence" && t.BootDiskSource != "operator" {
			fail("pm.hyperv.boot_disk."+id, "boot_disk_inferred")
			bump(stageagent.VerdictRejected)
		} else {
			bootDisks := 0
			for _, d := range t.Disks {
				if d.Boot {
					bootDisks++
					if d.SourceDiskID != t.BootDiskID || (d.BootSource != "evidence" && d.BootSource != "operator") {
						fail("pm.hyperv.boot_disk."+id, "boot_disk_inferred")
						bump(stageagent.VerdictRejected)
					}
					if t.Generation == 1 && d.Controller != "ide" {
						fail("pm.hyperv.gen1_boot."+id, "gen1_boot_not_ide")
						bump(stageagent.VerdictRejected)
					}
				}
			}
			if bootDisks != 1 {
				fail("pm.hyperv.boot_disk_count."+id, "boot_disk_inferred")
				bump(stageagent.VerdictRejected)
			}
		}
		sourceGen := 0
		for _, o := range m.HyperVOptions {
			if o.Intent == hyperv.IntentPreserveFirmware {
				sourceGen = o.Generation
			}
		}
		intent := m.Selection.SelectedIntent
		switch intent {
		case "", hyperv.IntentPreserveFirmware:
			if sourceGen != 0 && t.Generation != sourceGen {
				fail("pm.hyperv.generation."+id, "generation_firmware_mismatch")
				bump(stageagent.VerdictRejected)
			}
			fw := strings.ToLower(t.Firmware)
			if (t.Generation == 1 && fw != "bios") || (t.Generation == 2 && fw != "uefi" && fw != "efi") {
				fail("pm.hyperv.generation."+id, "generation_firmware_mismatch")
				bump(stageagent.VerdictRejected)
			}
		case hyperv.IntentConvertToGen2:
			if t.Generation != 2 || (sourceGen != 0 && sourceGen != 1) {
				fail("pm.hyperv.generation."+id, "generation_firmware_mismatch")
				bump(stageagent.VerdictRejected)
			}
		default:
			fail("pm.hyperv.intent."+id, "invalid_intent")
			bump(stageagent.VerdictRejected)
		}
		if t.Generation == 1 && t.SecureBoot {
			fail("pm.hyperv.secure_boot."+id, "secure_boot_on_gen1")
			bump(stageagent.VerdictRejected)
		}
	}
	for id := range readyByID {
		if _, ok := mappedByID[id]; !ok {
			fail("pm.hyperv.readiness_without_mapping."+id, "mapping_missing")
			bump(stageagent.VerdictRejected)
		}
	}
	pass("pm.hyperv.readiness")

	for _, ch := range in.Choices {
		if ch.Intent != hyperv.IntentPreserveFirmware && ch.Intent != hyperv.IntentConvertToGen2 {
			fail("pm.choice_intent."+ch.ResourceID, "invalid_intent")
			bump(stageagent.VerdictRejected)
			continue
		}
		if _, ok := mappedByID[bareVMID(ch.ResourceID)]; !ok && !skipped[bareVMID(ch.ResourceID)] {
			fail("pm.choice_scope."+ch.ResourceID, "choice_outside_selection")
			bump(stageagent.VerdictRejected)
		}
	}
	if missing {
		fail("pm.hyperv.missing_info", "missing_info")
		bump(stageagent.VerdictNeedsInput)
	} else {
		pass("pm.hyperv.missing_info")
	}
	return checks, verdict
}
