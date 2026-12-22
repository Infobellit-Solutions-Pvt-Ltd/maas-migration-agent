package sourcedesign

import (
	"context"
	"encoding/json"
	"time"

	sdvmware "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func decodeAny(raw any, dst any) error {
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

// runVMware builds the editable VMware source design from the canonical inventory.
func (a StageAgent) runVMware(ctx context.Context, env stageagent.ExecutionEnvelope, base stageagent.ResultEnvelope, profile string, input stageagent.SourceDesignInput, discovery stageagent.DiscoveryOutput) (stageagent.ResultEnvelope, error) {
	if discovery.CanonicalInventory == nil {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "canonical_inventory_missing", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "VMware discovery output has no canonical inventory", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}
	selected := input.SelectedVMIDs
	if len(selected) == 0 {
		selected = discovery.SelectedVMs
	}

	ovRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "sourcedesign.apply_overlay", map[string]any{
		"platform": sdvmware.Platform, "canonical_inventory": discovery.CanonicalInventory,
		"overlay": input.Overlay, "selected_vm_ids": selected,
	})
	if err != nil {
		return failEnv(base, "overlay_failed"), err
	}
	var ov sdvmware.OverlayResult
	if err := decodeAny(ovRaw, &ov); err != nil {
		return failEnv(base, "overlay_decode_failed"), nil
	}
	if len(ov.Blockers) > 0 {
		base.Outcome = stageagent.OutcomeNeedsInput
		base.Summary = "source design needs overlay corrections"
		base.Blockers = ov.Blockers
		base.CompletedAt = time.Now().UTC()
		return base, nil
	}

	topoRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "sourcedesign.build_topology", map[string]any{
		"platform": sdvmware.Platform, "canonical_inventory": ov.Inventory,
		"selected_vm_ids": selected, "vmware_findings": ov.Findings,
	})
	if err != nil {
		return failEnv(base, "topology_failed"), err
	}
	var topology sdvmware.Topology
	if err := decodeAny(topoRaw, &topology); err != nil {
		return failEnv(base, "topology_decode_failed"), nil
	}

	valRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "sourcedesign.validate_relationships", map[string]any{
		"platform": sdvmware.Platform, "topology": topology,
	})
	if err != nil {
		return failEnv(base, "relationship_validation_failed"), err
	}
	var validation sdvmware.ValidationResult
	if err := decodeAny(valRaw, &validation); err != nil {
		return failEnv(base, "relationship_validation_failed"), nil
	}
	topology.Validation = validation

	if input.Limits.MaxResources > 0 && len(topology.Resources) > input.Limits.MaxResources {
		return failEnv(base, "limit_exceeded"), nil
	}
	maxXML := input.Limits.MaxXMLBytes
	if maxXML < 1 {
		maxXML = stageagent.DefaultSourceDesignLimits().MaxXMLBytes
	}
	artRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "sourcedesign.render_diagram", map[string]any{
		"platform": sdvmware.Platform, "profile": sdvmware.Platform, "topology": topology, "max_xml_bytes": maxXML,
	})
	if err != nil {
		return failEnv(base, "render_failed"), err
	}
	artifact, err := decodeArtifact(artRaw)
	if err != nil {
		return failEnv(base, "render_decode_failed"), nil
	}

	diagWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
		"kind": stageagent.KindSourceDesignDiagram, "schema_name": stageagent.SchemaSourceDesignDiagram,
		"sensitivity": "restricted", "origin": "AGENT", "content_type": "application/xml",
		"payload_text": artifact.XML,
	})
	if err != nil {
		return failEnv(base, "diagram_write_failed"), err
	}
	diagRef := artifactRefFromAny(diagWrite)

	discHash := discovery.InventoryHash
	if discovery.CanonicalInventoryHash != "" {
		discHash = discovery.CanonicalInventoryHash
	}
	inputHash := ComposeInputHash(discHash, ov.OverlayHash)

	rels := make([]stageagent.RelationshipDTO, 0, len(topology.Relationships))
	for _, r := range topology.Relationships {
		rels = append(rels, stageagent.RelationshipDTO{From: r.From, To: r.To, Kind: r.Kind, Origin: r.Origin})
	}
	findings := make([]stageagent.FindingDTO, 0, len(topology.Findings)+len(validation.Findings))
	seen := map[string]bool{}
	addFinding := func(f sdvmware.Finding) {
		key := f.Code + "|" + f.ResourceKey + "|" + f.Message
		if seen[key] {
			return
		}
		seen[key] = true
		findings = append(findings, stageagent.FindingDTO{Code: f.Code, ResourceKey: f.ResourceKey, Message: f.Message, Severity: f.Severity})
	}
	for _, f := range topology.Findings {
		addFinding(f)
	}
	for _, f := range validation.Findings {
		addFinding(f)
	}
	applied := make([]stageagent.OverlayApplied, 0, len(ov.OverlayApplied))
	for _, item := range ov.OverlayApplied {
		applied = append(applied, stageagent.OverlayApplied{
			ResourceKey: item.ResourceKey, Field: item.Field, Kind: item.Kind, Origin: item.Origin,
			BeforeHash: item.BeforeHash, AfterHash: item.AfterHash, Reason: item.Reason,
			DependencyKeys: item.DependencyKeys,
		})
	}
	entitiesJSON, _ := json.Marshal(topology.Entities)
	validationJSON, _ := json.Marshal(validation)
	review := stageagent.ReviewDTO{
		Mode: discovery.Review.Mode, Status: "pending", PolicyVersion: "vmware-source-design.v1",
		InputHash: inputHash, ArtifactHash: artifact.SHA256,
	}
	if review.Mode == "" {
		review.Mode = "assisted"
	}
	output := stageagent.SourceDesignOutput{
		SchemaVersion: stageagent.SchemaSourceDesignOutput,
		Review:        review,
		InputHash:     inputHash,
		OverlayHash:   ov.OverlayHash,
		SelectedVMIDs: append([]string(nil), selected...),
		Topology: stageagent.SourceDesignTopology{
			Review: review, Resources: topology.Resources, Categories: topology.Categories,
			Relationships: rels, Findings: findings, Platform: sdvmware.Platform,
			VMwareEntities: entitiesJSON, RelationshipValidation: validationJSON,
		},
		OverlayApplied: applied,
		Findings:       findings,
		DiagramRef:     &diagRef,
		DiagramSHA256:  artifact.SHA256,
		ArtifactHashes: map[string]string{
			"diagram": artifact.SHA256, "rules": artifact.RulesSHA256, "renderer": artifact.RendererVersion,
		},
		Platform:        sdvmware.Platform,
		SourceKind:      discovery.SourceKind,
		DependencyKeys:  ov.DependencyKeys,
		DiagramCoverage: topology.DiagramCoverage,
	}

	outWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
		"kind": stageagent.KindSourceDesignOutput, "schema_name": stageagent.SchemaSourceDesignOutput,
		"sensitivity": "restricted", "origin": "AGENT", "payload": output,
	})
	if err != nil {
		return failEnv(base, "artifact_write_failed"), err
	}
	outRef := artifactRefFromAny(outWrite)

	outcome := stageagent.OutcomeSucceeded
	blockers := []stageagent.Blocker{}
	for _, f := range output.Findings {
		if f.Severity == "blocker" {
			cat, by := stageagent.MapFindingCategory(f.Code)
			blockers = append(blockers, stageagent.Blocker{
				Code: f.Code, Severity: stageagent.SeverityBlocker, Category: cat,
				ResourceKey: f.ResourceKey, Message: f.Message, ResolvableBy: by,
			})
			outcome = stageagent.OutcomeBlocked
		}
	}
	base.Outcome = outcome
	base.Summary = sourceDesignSummary(outcome, len(blockers))
	if outcome == stageagent.OutcomeSucceeded {
		base.Summary = "VMware source topology generated"
	}
	base.Blockers = blockers
	base.OutputSchema = stageagent.SchemaSourceDesignOutput
	base.OutputArtifactRef = outRef.ArtifactID
	base.OutputSHA256 = outRef.SHA256
	base.CompletedAt = time.Now().UTC()
	return base, nil
}
