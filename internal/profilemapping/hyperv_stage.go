package profilemapping

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping/hyperv"
	sdvmware "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func isVMwareSource(sd stageagent.SourceDesignOutput) bool {
	return sd.Platform == stageagent.PlatformVMware || sd.Topology.Platform == stageagent.PlatformVMware
}

func (a StageAgent) runHyperV(ctx context.Context, env stageagent.ExecutionEnvelope, base stageagent.ResultEnvelope, profile string, input stageagent.ProfileMappingInput, sdOut stageagent.SourceDesignOutput, sdSHA string) (stageagent.ResultEnvelope, error) {
	var entities []sdvmware.Entity
	if len(sdOut.Topology.VMwareEntities) == 0 || json.Unmarshal(sdOut.Topology.VMwareEntities, &entities) != nil {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "vmware_entities_missing", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "VMware source design has no VMware entities", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}
	if input.DiscoveryRef != nil && input.DiscoveryRef.ArtifactID != "" {
		discArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.read", map[string]any{
			"artifact_id": input.DiscoveryRef.ArtifactID,
		})
		if err == nil {
			entities = fillFromDiscovery(entities, discArt, input.DiscoveryRef.SHA256)
		}
	}

	catRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "profilemapping.load_catalog", map[string]any{
		"platform": stageagent.PlatformVMware,
	})
	if err != nil {
		return failEnv(base, "catalog_unavailable"), err
	}
	var cat hyperv.Catalog
	if err := decodeAny(catRaw, &cat); err != nil || cat.CatalogHash == "" {
		return failEnv(base, "catalog_unavailable"), nil
	}

	facts := hypervFacts(input.Facts)
	choices := hypervChoices(input.Choices)
	selected := input.SelectedVMIDs
	if len(selected) == 0 {
		selected = sdOut.SelectedVMIDs
	}
	args := map[string]any{
		"platform": stageagent.PlatformVMware, "entities": entities,
		"facts": facts, "choices": choices, "selected_vm_ids": selected,
	}
	scoreRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "profilemapping.score_readiness", args)
	if err != nil {
		return failEnv(base, "score_readiness_failed"), err
	}
	var scored hyperv.Result
	if err := decodeAny(scoreRaw, &scored); err != nil {
		return failEnv(base, "readiness_decode_failed"), nil
	}
	mapRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "profilemapping.map_profiles", args)
	if err != nil {
		return failEnv(base, "map_profiles_failed"), err
	}
	var mapped hyperv.Result
	if err := decodeAny(mapRaw, &mapped); err != nil {
		return failEnv(base, "map_decode_failed"), nil
	}
	if scored.Catalog.CatalogHash != "" && mapped.Catalog.CatalogHash != scored.Catalog.CatalogHash {
		return failEnv(base, "catalog_hash_mismatch"), nil
	}

	sdHash := input.SourceDesignRef.SHA256
	if sdHash == "" {
		sdHash = sdSHA
	}
	output := BuildHyperVOutput(input, mapped, sdHash, entities, facts, choices, selected)
	outWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
		"kind": stageagent.KindProfileMappingOutput, "schema_name": stageagent.SchemaProfileMappingOutput,
		"sensitivity": "normal", "origin": "AGENT", "payload": output,
	})
	if err != nil {
		return failEnv(base, "artifact_write_failed"), err
	}
	outRef := artifactRefFromAny(outWrite)

	outcome := stageagent.OutcomeSucceeded
	blockers := []stageagent.Blocker{}
	warnings := []stageagent.Blocker{}
	for _, g := range output.Gaps {
		catg, by := stageagent.MapFindingCategory(g.Code)
		if g.MissingInfo && g.Severity == hyperv.SeverityBlocker {
			blockers = append(blockers, stageagent.Blocker{
				Code: g.Code, Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				ResourceKey: "vm:" + g.ResourceID, Message: g.Message, ResolvableBy: stageagent.ResolvableOperator,
			})
			outcome = stageagent.OutcomeNeedsInput
			continue
		}
		warnings = append(warnings, stageagent.Blocker{
			Code: g.Code, Severity: stageagent.SeverityWarning, Category: catg,
			ResourceKey: "vm:" + g.ResourceID, Message: g.Message, ResolvableBy: by,
		})
	}
	base.Outcome = outcome
	base.Summary = "Hyper-V profile mapping and readiness complete"
	if outcome == stageagent.OutcomeNeedsInput {
		base.Summary = profileMappingSummary(outcome, len(blockers))
	} else if output.GapSummary != nil && output.GapSummary.Blockers > 0 {
		base.Summary = "Hyper-V profile mapping complete with flagged gaps"
	}
	base.Blockers = blockers
	base.Warnings = warnings
	base.OutputSchema = stageagent.SchemaProfileMappingOutput
	base.OutputArtifactRef = outRef.ArtifactID
	base.OutputSHA256 = outRef.SHA256
	base.CompletedAt = time.Now().UTC()
	return base, nil
}

func decodeAny(raw any, dst any) error {
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func hypervFacts(in []stageagent.ProfileMappingFact) []hyperv.Fact {
	out := make([]hyperv.Fact, 0, len(in))
	for _, f := range in {
		out = append(out, hyperv.Fact{
			ResourceKind: f.ResourceKind, ResourceID: f.ResourceID, BootDiskID: f.BootDiskID,
			BootMode: f.BootMode, GuestOS: f.GuestOS, Architecture: f.Architecture, SecureBoot: f.SecureBoot,
		})
	}
	return out
}

func hypervChoices(in []stageagent.ProfileIntentChoice) []hyperv.Choice {
	out := make([]hyperv.Choice, 0, len(in))
	for _, c := range in {
		out = append(out, hyperv.Choice{ResourceID: c.ResourceID, Intent: c.Intent})
	}
	return out
}

// BuildHyperVOutput assembles profile-mapping-output.v1 for the Hyper-V path.
func BuildHyperVOutput(input stageagent.ProfileMappingInput, mapped hyperv.Result, sdHash string, entities []sdvmware.Entity, facts []hyperv.Fact, choices []hyperv.Choice, selected []string) stageagent.ProfileMappingOutput {
	cat := mapped.Catalog
	summary := mapped.Summary
	findings := make([]stageagent.ProfileMappingFinding, 0, len(mapped.Gaps))
	for _, g := range mapped.Gaps {
		findings = append(findings, stageagent.ProfileMappingFinding{
			Code: g.Code, ResourceKey: "vm:" + g.ResourceID, Message: g.Message,
		})
	}
	deps := []string{}
	seen := map[string]bool{}
	for _, m := range mapped.Mappings {
		for _, key := range []string{"compute:" + m.Resource.ID, "storage:" + m.Resource.ID, "network:" + m.Resource.ID} {
			if !seen[key] {
				seen[key] = true
				deps = append(deps, key)
			}
		}
	}
	return stageagent.ProfileMappingOutput{
		SchemaVersion:    stageagent.SchemaProfileMappingOutput,
		PolicyVersion:    hyperv.PolicyVersion,
		AccountID:        input.AccountID,
		InputHash:        hyperv.InputHash(sdHash, entities, facts, choices, selected, cat),
		SourceDesignHash: sdHash,
		CatalogHash:      cat.CatalogHash,
		Catalogs: []stageagent.CatalogRefDTO{
			{MappingVersion: cat.ProfileVersion, SourceSHA256: cat.CatalogHash},
			{MappingVersion: cat.GuestVersion, SourceSHA256: cat.CatalogHash},
		},
		ReadinessRulesHash: cat.RulesHash,
		SelectedVMIDs:      mappedHyperVIDs(mapped),
		Mappings:           mapped.Mappings,
		Readiness:          mapped.Readiness,
		SkippedResources:   mapped.Skipped,
		Findings:           findings,
		SupplementalFacts:  append([]stageagent.ProfileMappingFact{}, input.Facts...),
		RequiresReview:     true,
		Platform:           stageagent.PlatformVMware,
		TargetEnvironment:  stageagent.TargetEnvironmentHyperV,
		MigrationPath:      stageagent.MigrationPathVMwareToHyperV,
		Gaps:               mapped.Gaps,
		GapSummary:         &summary,
		DependencyKeys:     deps,
	}
}

func mappedHyperVIDs(mapped hyperv.Result) []string {
	ids := make([]string, 0, len(mapped.Mappings))
	for _, m := range mapped.Mappings {
		ids = append(ids, m.Resource.ID)
	}
	return ids
}

// fillFromDiscovery copies VMware compatibility facts that an older Source
// Design did not store. Values already on the Source Design win.
func fillFromDiscovery(entities []sdvmware.Entity, discArt any, expectedSHA string) []sdvmware.Entity {
	b, err := json.Marshal(discArt)
	if err != nil {
		return entities
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
		SHA256  string          `json:"sha256"`
	}
	if json.Unmarshal(b, &wrap) != nil || len(wrap.Payload) == 0 {
		return entities
	}
	if expectedSHA != "" && wrap.SHA256 != "" && expectedSHA != wrap.SHA256 {
		return entities
	}
	var disc stageagent.DiscoveryOutput
	if json.Unmarshal(wrap.Payload, &disc) != nil || disc.CanonicalInventory == nil {
		return entities
	}
	byID := map[string]inventory.CanonicalEntity{}
	for _, e := range disc.CanonicalInventory.Entities {
		if e.Kind == inventory.KindVM {
			byID[e.ID] = e
		}
	}
	ext := disc.CanonicalInventory.Extensions.VMware
	out := make([]sdvmware.Entity, len(entities))
	for i, e := range entities {
		out[i] = e
		if e.Kind != sdvmware.KindVM || e.VMwareFactsKnown {
			continue
		}
		src, ok := byID[e.ID]
		if !ok {
			continue
		}
		if src.VMware != nil {
			f := src.VMware
			out[i].VMwareFactsKnown = true
			out[i].GuestID, out[i].Architecture = f.GuestID, f.Architecture
			out[i].SecureBoot, out[i].SecureBootKnown = f.SecureBoot, f.SecureBootKnown
			out[i].HardwareVersion = f.HardwareVersion
			out[i].ToolsStatus, out[i].ToolsRunningStatus = f.ToolsStatus, f.ToolsRunningStatus
			out[i].SnapshotCount, out[i].PassthroughDevices = f.SnapshotCount, f.PassthroughDevices
			out[i].CoresPerSocket = f.CoresPerSocket
			out[i].Template = out[i].Template || src.Template
		} else if ext != nil {
			for _, vm := range ext.VMs {
				if vm.Name != e.Name && !aliasMatch(e.Aliases, vm.Key, vm.InstanceUUID) {
					continue
				}
				out[i].VMwareFactsKnown = true
				out[i].GuestID = vm.GuestID
				out[i].Architecture = vm.Architecture
				out[i].HardwareVersion = vm.HardwareVersion
				out[i].ToolsStatus, out[i].ToolsRunningStatus = vm.ToolsStatus, vm.ToolsRunningStatus
				if vm.SecureBootKnown || vm.SecureBoot {
					sb := vm.SecureBoot
					out[i].SecureBoot, out[i].SecureBootKnown = &sb, true
				}
				if vm.SnapshotCount > 0 || vm.SnapshotsKnown {
					n := vm.SnapshotCount
					out[i].SnapshotCount = &n
				}
				if vm.PassthroughDevices > 0 || vm.PassthroughKnown {
					n := vm.PassthroughDevices
					out[i].PassthroughDevices = &n
				}
				break
			}
		}
		if out[i].Firmware == "" {
			out[i].Firmware = src.Firmware
		}
		if out[i].GuestOS == "" {
			out[i].GuestOS = src.GuestOS
		}
		out[i].Disks = mergeDiskFacts(e.Disks, src.Disks)
		out[i].NICs = mergeNICFacts(e.NICs, src.NICs)
	}
	return out
}

func aliasMatch(aliases []string, keys ...string) bool {
	for _, a := range aliases {
		for _, k := range keys {
			if a != "" && a == k {
				return true
			}
		}
	}
	return false
}

func mergeDiskFacts(dst, src []inventory.Disk) []inventory.Disk {
	out := append([]inventory.Disk(nil), dst...)
	for i := range out {
		for _, s := range src {
			if s.ID != out[i].ID {
				continue
			}
			if out[i].RDMCompatibility == "" {
				out[i].RDMCompatibility = s.RDMCompatibility
			}
			if out[i].Controller == "" {
				out[i].Controller = s.Controller
			}
		}
	}
	return out
}

func mergeNICFacts(dst, src []inventory.NIC) []inventory.NIC {
	nics := append([]inventory.NIC(nil), dst...)
	for i := range nics {
		for _, s := range src {
			if s.ID != nics[i].ID {
				continue
			}
			nics[i].Trunk = nics[i].Trunk || s.Trunk
			nics[i].PrivateVLAN = nics[i].PrivateVLAN || s.PrivateVLAN
			nics[i].Opaque = nics[i].Opaque || s.Opaque
			if nics[i].AdapterType == "" {
				nics[i].AdapterType = s.AdapterType
			}
		}
	}
	return nics
}
