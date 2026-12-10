package sourcedesign

import (
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// BuildStageOutput assembles source-design-output.v1 from graph results.
func BuildStageOutput(
	input stageagent.SourceDesignInput,
	discovery stageagent.DiscoveryOutput,
	topology Topology,
	ov overlayToolResult,
	artifact Artifact,
	diagramRef stageagent.ArtifactRef,
	inputHash string,
) stageagent.SourceDesignOutput {
	findings := make([]stageagent.FindingDTO, 0, len(topology.Findings)+len(ov.Findings))
	seen := map[string]bool{}
	addFinding := func(f Finding) {
		key := f.Code + "|" + f.ResourceKey + "|" + f.Message
		if seen[key] {
			return
		}
		seen[key] = true
		findings = append(findings, stageagent.FindingDTO{
			Code: f.Code, ResourceKey: f.ResourceKey, ResourceKind: f.ResourceKind,
			ResourceID: f.ResourceID, Message: f.Message, Severity: f.Severity,
		})
	}
	for _, f := range ov.Findings {
		addFinding(f)
	}
	for _, f := range topology.Findings {
		addFinding(f)
	}

	rels := make([]stageagent.RelationshipDTO, 0, len(topology.Relationships))
	for _, r := range topology.Relationships {
		rels = append(rels, stageagent.RelationshipDTO{From: r.From, To: r.To, Kind: r.Kind, Origin: r.Origin})
	}
	applied := make([]stageagent.OverlayApplied, 0, len(ov.OverlayApplied))
	for _, a := range ov.OverlayApplied {
		applied = append(applied, stageagent.OverlayApplied{
			ResourceKey: a.ResourceKey, Field: a.Field, Kind: a.Kind, Origin: a.Origin,
			BeforeHash: a.BeforeHash, AfterHash: a.AfterHash, Reason: a.Reason,
		})
	}

	review := stageagent.ReviewDTO{
		Mode: discovery.Review.Mode, Status: discovery.Review.Status,
		PolicyVersion: discovery.Review.PolicyVersion, InputHash: inputHash,
		ArtifactHash: artifact.SHA256,
	}
	if review.Mode == "" {
		review.Mode = "assisted"
	}
	if review.Status == "" {
		review.Status = "pending"
	}

	return stageagent.SourceDesignOutput{
		SchemaVersion: stageagent.SchemaSourceDesignOutput,
		Review:        review,
		InputHash:     inputHash,
		OverlayHash:   ov.OverlayHash,
		SelectedVMIDs: append([]string(nil), input.SelectedVMIDs...),
		Topology: stageagent.SourceDesignTopology{
			Review: review, Resources: topology.Resources, Categories: topology.Categories,
			Relationships: rels, Findings: findings, Highlighted: append([]string(nil), topology.Highlighted...),
		},
		OverlayApplied: applied,
		Findings:       findings,
		DiagramRef:     &diagramRef,
		DiagramSHA256:  artifact.SHA256,
		ArtifactHashes: map[string]string{
			"diagram":  artifact.SHA256,
			"rules":    artifact.RulesSHA256,
			"renderer": artifact.RendererVersion,
		},
	}
}
