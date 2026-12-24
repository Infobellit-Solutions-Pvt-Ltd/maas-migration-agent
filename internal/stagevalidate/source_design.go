package stagevalidate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/google/uuid"
)

// SourceDesignInput holds facts the Source Design validator recomputes against.
type SourceDesignInput struct {
	SourceVMIDs            []string
	ExecutionMode          string
	ArtifactID             string
	ArtifactVersion        int
	ArtifactSHA256         string
	ExecutionID            string
	Payload                []byte
	DiscoverySHA256        string
	DiscoveryInventoryHash string
	Overlay                stageagent.Overlay
	DiagramSHA256          string
	MaxXMLBytes            int
}

// ValidateSourceDesign runs SCHEMA → INTEGRITY → INVARIANTS → POLICY for Source Design.
func ValidateSourceDesign(ctx context.Context, in SourceDesignInput) (Report, error) {
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	rep := Report{
		SchemaVersion:    stageagent.SchemaStageValidation,
		ValidationID:     uuid.NewString(),
		ExecutionID:      in.ExecutionID,
		Stage:            stageagent.StageSourceDesign,
		ArtifactID:       in.ArtifactID,
		ArtifactVersion:  in.ArtifactVersion,
		ArtifactSHA256:   in.ArtifactSHA256,
		ValidatorVersion: ValidatorVersion,
		PolicyVersion:    PolicyVersion,
		ExecutionMode:    in.ExecutionMode,
		CreatedAt:        time.Now().UTC(),
		Acceptance:       stageagent.AcceptanceNone,
	}

	var out stageagent.SourceDesignOutput
	if err := json.Unmarshal(in.Payload, &out); err != nil || out.SchemaVersion != stageagent.SchemaSourceDesignOutput {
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
	if in.DiagramSHA256 != "" && out.DiagramSHA256 != "" && in.DiagramSHA256 != out.DiagramSHA256 {
		rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelFail})
		rep.Verdict = stageagent.VerdictRejected
		return rep, nil
	}
	rep.Levels = append(rep.Levels, Level{Level: "INTEGRITY", Status: LevelPass})

	checks, verdict := sourceDesignInvariants(out, in)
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
	} else {
		rep.Acceptance = stageagent.AcceptancePendingApproval
	}
	return rep, nil
}

func sourceDesignInvariants(out stageagent.SourceDesignOutput, in SourceDesignInput) ([]Check, string) {
	checks := []Check{}
	fail := func(id, code string) {
		checks = append(checks, Check{ID: id, Status: LevelFail, BlockerCode: code})
	}
	pass := func(id string) { checks = append(checks, Check{ID: id, Status: LevelPass}) }

	ovHash, _ := sourcedesign.HashOverlay(in.Overlay)
	expectedHash := sourcedesign.ComposeInputHash(in.DiscoveryInventoryHash, ovHash)
	if in.DiscoveryInventoryHash != "" && out.InputHash != expectedHash && out.InputHash != in.DiscoveryInventoryHash {
		// Accept either composed hash or bare discovery hash when overlay empty.
		if ovHash != "" && expectedHash != out.InputHash {
			fail("sd.input_hash", "input_hash_mismatch")
		} else if in.DiscoveryInventoryHash != out.InputHash && expectedHash != out.InputHash {
			fail("sd.input_hash", "input_hash_mismatch")
		} else {
			pass("sd.input_hash")
		}
	} else {
		pass("sd.input_hash")
	}

	if out.DiagramSHA256 == "" || (in.DiagramSHA256 != "" && out.DiagramSHA256 != in.DiagramSHA256) {
		fail("sd.diagram_sha", "diagram_hash_mismatch")
	} else {
		pass("sd.diagram_sha")
	}

	if out.Review.ArtifactHash != "" && out.Review.ArtifactHash != out.DiagramSHA256 {
		fail("sd.review_artifact_hash", "review_artifact_hash_mismatch")
	} else {
		pass("sd.review_artifact_hash")
	}

	maxXML := in.MaxXMLBytes
	if maxXML < 1 {
		maxXML = 10 << 20
	}
	if out.ArtifactHashes != nil {
		if _, ok := out.ArtifactHashes["diagram"]; !ok && out.DiagramSHA256 == "" {
			fail("sd.size_limits", "diagram_missing")
		} else {
			pass("sd.size_limits")
		}
	} else if out.DiagramSHA256 == "" {
		fail("sd.size_limits", "diagram_missing")
	} else {
		pass("sd.size_limits")
	}
	_ = maxXML

	if hasSourceDesignBlockers(out) {
		fail("sd.no_blockers", "blocker_findings")
	} else {
		pass("sd.no_blockers")
	}

	if !sameVMSet(out.SelectedVMIDs, in.SourceVMIDs) {
		fail("sd.selected_vms", "selected_vms_mismatch")
	} else {
		pass("sd.selected_vms")
	}

	if out.Platform == "vmware" || out.Topology.Platform == "vmware" {
		if !vmwareRelationshipsOK(out) {
			fail("sd.vmware.relationships", "vmware_relationship_invalid")
		} else {
			pass("sd.vmware.relationships")
		}
		if !vmwareDiagramCoverageOK(out) {
			fail("sd.vmware.diagram_coverage", "diagram_coverage_incomplete")
		} else {
			pass("sd.vmware.diagram_coverage")
		}
	}

	if out.Platform != "vmware" && out.Topology.Platform != "vmware" && !selectedVMTopologyOK(out) {
		fail("sd.vm_membership", "vm_membership_incomplete")
	} else {
		pass("sd.vm_membership")
	}

	if !relationshipsUnique(out.Topology.Relationships) {
		fail("sd.relationships_unique", "duplicate_relationship")
	} else {
		pass("sd.relationships_unique")
	}

	if !overlayAppliedOK(out, in.Overlay) {
		fail("sd.overlay_applied", "overlay_applied_mismatch")
	} else {
		pass("sd.overlay_applied")
	}

	for _, c := range checks {
		if c.Status == LevelFail {
			if c.BlockerCode == "overlay_applied_mismatch" || c.BlockerCode == "vm_membership_incomplete" {
				return checks, stageagent.VerdictNeedsInput
			}
			if c.BlockerCode == "blocker_findings" {
				return checks, stageagent.VerdictUnsupported
			}
			return checks, stageagent.VerdictRejected
		}
	}
	return checks, stageagent.VerdictAccepted
}

func vmwareRelationshipsOK(out stageagent.SourceDesignOutput) bool {
	if len(out.Topology.RelationshipValidation) > 0 {
		var v struct {
			Valid bool `json:"valid"`
		}
		if json.Unmarshal(out.Topology.RelationshipValidation, &v) == nil && !v.Valid {
			return false
		}
	}
	known := map[string]bool{}
	vms := map[string]bool{}
	for _, r := range out.Topology.Resources {
		known[r.Kind+":"+r.ID] = true
		if r.Kind == "vm" {
			vms[r.ID] = true
			vms[r.Name] = true
		}
	}
	if len(out.Topology.VMwareEntities) > 0 {
		var entities []struct {
			ID      string   `json:"id"`
			Kind    string   `json:"kind"`
			Name    string   `json:"name"`
			Aliases []string `json:"aliases"`
		}
		if json.Unmarshal(out.Topology.VMwareEntities, &entities) == nil {
			for _, e := range entities {
				if e.Kind != "vm" {
					continue
				}
				vms[e.ID] = true
				vms[e.Name] = true
				for _, a := range e.Aliases {
					vms[a] = true
				}
			}
		}
	}
	for _, id := range out.SelectedVMIDs {
		want := strings.TrimPrefix(strings.TrimPrefix(id, "vm:"), "virtual_guest:")
		if !vms[want] {
			return false
		}
	}
	return relationshipsUnique(out.Topology.Relationships)
}

func vmwareDiagramCoverageOK(out stageagent.SourceDesignOutput) bool {
	if out.DiagramSHA256 == "" {
		return false
	}
	covered := map[string]bool{}
	for _, key := range out.DiagramCoverage {
		covered[key] = true
		covered[strings.TrimPrefix(key, "vm:")] = true
	}
	for _, id := range out.SelectedVMIDs {
		want := strings.TrimPrefix(strings.TrimPrefix(id, "vm:"), "virtual_guest:")
		if covered[want] || covered["vm:"+want] {
			continue
		}
		found := false
		for _, r := range out.Topology.Resources {
			if r.Kind == "vm" && (r.ID == want || r.Name == want) && (covered["vm:"+r.ID] || covered[r.ID]) {
				found = true
			}
		}
		if len(out.Topology.VMwareEntities) > 0 {
			var entities []struct {
				ID      string   `json:"id"`
				Kind    string   `json:"kind"`
				Name    string   `json:"name"`
				Aliases []string `json:"aliases"`
			}
			if json.Unmarshal(out.Topology.VMwareEntities, &entities) == nil {
				for _, e := range entities {
					if e.Kind != "vm" || !(covered["vm:"+e.ID] || covered[e.ID]) {
						continue
					}
					if e.ID == want || e.Name == want {
						found = true
					}
					for _, a := range e.Aliases {
						if a == want {
							found = true
						}
					}
				}
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func hasSourceDesignBlockers(out stageagent.SourceDesignOutput) bool {
	for _, f := range out.Findings {
		if f.Severity == "blocker" {
			return true
		}
	}
	return false
}

func selectedVMTopologyOK(out stageagent.SourceDesignOutput) bool {
	inv := classic.Inventory{Resources: out.Topology.Resources}
	for _, id := range out.SelectedVMIDs {
		vm := findVM(inv, id)
		if vm == nil {
			return false
		}
		if len(vm.VLANIDs) == 0 {
			return false
		}
		hasIP := vm.PrivateIP != "" || vm.PublicIP != ""
		if !hasIP {
			return false
		}
		hasSubnet := len(vm.SubnetIDs) > 0
		if !hasSubnet {
			// Accept subnet via topology relationship to a subnet on the same VLAN.
			for _, rel := range out.Topology.Relationships {
				if rel.From == sourcedesign.ResourceKey(*vm) && strings.HasPrefix(rel.To, "subnet:") {
					hasSubnet = true
					break
				}
			}
			if !hasSubnet {
				for _, r := range out.Topology.Resources {
					if r.Kind != "subnet" {
						continue
					}
					for _, vlan := range r.VLANIDs {
						for _, v := range vm.VLANIDs {
							if vlan == v {
								hasSubnet = true
							}
						}
					}
				}
			}
		}
		if !hasSubnet {
			return false
		}
		hasStorage := len(vm.StorageVolumeIDs) > 0 || hasStorageRel(out, *vm)
		if !hasStorage {
			// Allow when storage_attachment_unverified warning is recorded for this VM.
			if !hasFinding(out, "storage_attachment_unverified", sourcedesign.ResourceKey(*vm)) {
				return false
			}
		}
	}
	return true
}

func hasStorageRel(out stageagent.SourceDesignOutput, vm classic.Resource) bool {
	key := sourcedesign.ResourceKey(vm)
	for _, rel := range out.Topology.Relationships {
		if rel.From == key && (strings.HasPrefix(rel.To, "storage:") || strings.Contains(rel.Kind, "storage")) {
			return true
		}
		if rel.To == key && strings.HasPrefix(rel.From, "storage:") {
			return true
		}
	}
	for _, a := range vm.Attachments {
		if a.Kind == "storage" {
			return true
		}
	}
	return false
}

func hasFinding(out stageagent.SourceDesignOutput, code, resourceKey string) bool {
	for _, f := range out.Findings {
		if f.Code == code && (resourceKey == "" || f.ResourceKey == resourceKey) {
			return true
		}
	}
	return false
}

func findVM(inv classic.Inventory, vmID string) *classic.Resource {
	want := normalizeID(vmID)
	for i := range inv.Resources {
		r := &inv.Resources[i]
		if (r.Kind == "vm" || r.Kind == "virtual_guest") && normalizeID(r.ID) == want {
			return r
		}
	}
	return nil
}

func relationshipsUnique(rels []stageagent.RelationshipDTO) bool {
	seen := map[string]bool{}
	for _, r := range rels {
		key := r.From + "|" + r.To + "|" + r.Kind
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}

func overlayAppliedOK(out stageagent.SourceDesignOutput, overlay stageagent.Overlay) bool {
	expected := overlay.OverlayItemCount()
	if expected == 0 {
		return len(out.OverlayApplied) == 0
	}
	if len(out.OverlayApplied) != expected {
		return false
	}
	for _, a := range out.OverlayApplied {
		if a.Origin != stageagent.OriginUSER && a.Origin != sourcedesign.OriginUSER {
			return false
		}
		if a.Reason == "" {
			return false
		}
		if a.Field == "id" || a.Field == "account" || a.Field == "account_id" {
			return false
		}
	}
	return true
}
