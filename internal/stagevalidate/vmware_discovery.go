package stagevalidate

import (
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func vmwareDiscoveryInvariants(out stageagent.DiscoveryOutput, sourceVMIDs []string) ([]Check, string) {
	checks := []Check{}
	fail := func(id, code string) {
		checks = append(checks, Check{ID: id, Status: LevelFail, BlockerCode: code})
	}
	pass := func(id string) { checks = append(checks, Check{ID: id, Status: LevelPass}) }

	canon := out.CanonicalInventory
	if canon == nil || canon.SchemaVersion != inventory.SchemaVersion || canon.Platform != inventory.PlatformVMware {
		fail("disc.vmware.canonical", "canonical_inventory_missing")
		return checks, stageagent.VerdictRejected
	}
	pass("disc.vmware.canonical")

	hash, err := inventory.Hash(*canon)
	if err != nil || hash != out.CanonicalInventoryHash || hash != out.InventoryHash {
		fail("disc.vmware.inventory_hash", "inventory_hash_mismatch")
	} else {
		pass("disc.vmware.inventory_hash")
	}

	switch canon.SourceKind {
	case inventory.SourceVCenter, inventory.SourceRVTools, inventory.SourceMixed:
		if canon.SourceKind != out.SourceKind {
			fail("disc.vmware.source_kind", "source_kind_mismatch")
		} else {
			pass("disc.vmware.source_kind")
		}
	default:
		fail("disc.vmware.source_kind", "source_kind_invalid")
	}

	if len(canon.Provenance.Sources) == 0 {
		fail("disc.vmware.provenance", "provenance_missing")
	} else {
		missing := false
		for _, e := range canon.Entities {
			if len(e.Provenance) == 0 {
				missing = true
				break
			}
		}
		if missing {
			fail("disc.vmware.provenance", "provenance_missing")
		} else {
			pass("disc.vmware.provenance")
		}
	}

	vms := canon.VMs()
	if len(vms) == 0 {
		fail("disc.vmware.vms", "no_vms")
	} else {
		pass("disc.vmware.vms")
	}

	if len(sourceVMIDs) > 0 {
		known := map[string]bool{}
		for _, vm := range vms {
			known[strings.ToLower(vm.ID)] = true
			known[strings.ToLower(vm.Name)] = true
			for _, a := range vm.Aliases {
				known[strings.ToLower(a)] = true
			}
		}
		missing := false
		for _, id := range sourceVMIDs {
			if !known[strings.ToLower(strings.TrimSpace(id))] {
				missing = true
				break
			}
		}
		if missing {
			fail("disc.vmware.selected_vms", "selected_vms_missing")
		} else {
			pass("disc.vmware.selected_vms")
		}
	}

	if canon.Completeness != inventory.Complete && canon.Completeness != inventory.Partial {
		fail("disc.vmware.completeness", "completeness_invalid")
	} else {
		pass("disc.vmware.completeness")
	}
	if canon.Completeness != out.Completeness {
		fail("disc.vmware.completeness_match", "completeness_mismatch")
	}

	if out.AnalysisStatus != "completed" {
		fail("disc.analysis_status", "analysis_incomplete")
	} else {
		pass("disc.analysis_status")
	}

	if hasBlockerFindings(out) {
		fail("disc.no_blockers", "blocker_findings")
	} else {
		pass("disc.no_blockers")
	}

	if out.CollectionSource == stageagent.CollectionIMPORT {
		found := false
		for _, w := range out.Warnings {
			if w.Code == "inventory_imported" {
				found = true
				break
			}
		}
		if !found {
			fail("disc.import_warning", "inventory_imported_missing")
		} else {
			pass("disc.import_warning")
		}
		if out.RVToolsWorkbookRef == nil || out.RVToolsReportRef == nil {
			fail("disc.vmware.rvtools_refs", "rvtools_artifacts_missing")
		} else {
			pass("disc.vmware.rvtools_refs")
		}
	}

	for _, c := range checks {
		if c.Status == LevelFail {
			if c.BlockerCode == "blocker_findings" || c.BlockerCode == "no_vms" {
				return checks, stageagent.VerdictUnsupported
			}
			return checks, stageagent.VerdictRejected
		}
	}
	return checks, stageagent.VerdictAccepted
}
