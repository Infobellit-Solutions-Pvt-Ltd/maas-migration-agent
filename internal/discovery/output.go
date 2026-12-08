package discovery

import (
	"strconv"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// BuildOutput assembles discovery-output.v1 from analysis and communication results.
func BuildOutput(
	accountID int64,
	selectedVMs []string,
	inventory classic.Inventory,
	findings []Finding,
	review evidence.Review,
	analysisStatus AnalysisStatus,
	collectionSource string,
	comms CommunicationResult,
	attempts []Attempt,
) (stageagent.DiscoveryOutput, error) {
	hash, err := evidence.Hash(accountID, inventory)
	if err != nil {
		return stageagent.DiscoveryOutput{}, err
	}
	out := stageagent.DiscoveryOutput{
		SchemaVersion:             stageagent.SchemaDiscoveryOutput,
		AccountID:                 strconv.FormatInt(accountID, 10),
		SelectedVMs:               append([]string(nil), selectedVMs...),
		InventoryHash:             hash,
		CommunicationRequirements: append([]stageagent.CommunicationRequirement(nil), comms.Requirements...),
		Warnings:                  append([]stageagent.Blocker(nil), comms.Warnings...),
		Blockers:                  append([]stageagent.Blocker(nil), comms.Blockers...),
		Inventory:                 inventory,
		Findings:                  toFindingDTOs(findings),
		AnalysisStatus:            string(analysisStatus),
		RulesEngine:               evidence.RulesEngine,
		Review: stageagent.ReviewDTO{
			Mode: string(review.Mode), Status: review.Status,
			PolicyVersion: review.PolicyVersion, InputHash: review.InputHash, ArtifactHash: review.ArtifactHash,
		},
		CollectionSource: collectionSource,
	}
	if collectionSource == stageagent.CollectionIMPORT {
		out.Warnings = append(out.Warnings, stageagent.Blocker{
			Code: "inventory_imported", Severity: stageagent.SeverityWarning,
			Category: stageagent.CategoryMissingInfo, Message: "inventory loaded from import",
			ResolvableBy: stageagent.ResolvableOperator,
		})
	}
	hasFW := false
	for _, r := range inventory.Resources {
		if r.Kind == "firewall" {
			hasFW = true
			break
		}
	}
	if !hasFW {
		out.Warnings = append(out.Warnings, stageagent.Blocker{
			Code: "no_firewall_observed", Severity: stageagent.SeverityWarning,
			Category: stageagent.CategoryEvidenceGap, Message: "no firewall observed for selected VMs",
			ResolvableBy: stageagent.ResolvableEngineer,
		})
	}
	for _, f := range findings {
		if f.Severity != evidence.Blocker {
			continue
		}
		cat, by := stageagent.MapFindingCategory(f.Code)
		out.Blockers = append(out.Blockers, stageagent.Blocker{
			Code: f.Code, Severity: stageagent.SeverityBlocker, Category: cat,
			ResourceKey: f.ResourceKey, Message: f.Message, ResolvableBy: by,
		})
	}
	if len(attempts) > 0 {
		for _, a := range attempts {
			out.Attempts = append(out.Attempts, stageagent.AttemptDTO{Number: a.Number, Outcome: a.Outcome, Category: a.Category})
		}
	}
	return out, nil
}

func toFindingDTOs(findings []Finding) []stageagent.FindingDTO {
	out := make([]stageagent.FindingDTO, 0, len(findings))
	for _, f := range findings {
		out = append(out, stageagent.FindingDTO{
			Code: f.Code, ResourceKey: f.ResourceKey, ResourceKind: f.ResourceKind,
			ResourceID: f.ResourceID, Message: f.Message, Severity: f.Severity,
		})
	}
	return out
}
