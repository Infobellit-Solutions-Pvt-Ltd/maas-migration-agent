package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

type normalizedResult struct {
	Canonical inventory.CanonicalInventory `json:"canonical_inventory"`
	Hash      string                       `json:"canonical_inventory_hash"`
	ReportRef *stageagent.ArtifactRef      `json:"report_ref"`
}

func decodeInto(raw any, dst any) error {
	b, err := json.Marshal(raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func vmwareFailure(err error) string {
	if err == nil {
		return "collection_failed"
	}
	text := err.Error()
	for _, c := range []string{"credentials_rejected", "provider_unavailable", "provider_timeout"} {
		if strings.HasPrefix(text, c) || strings.Contains(text, c+":") {
			return c
		}
	}
	return "collection_failed"
}

// runVMware executes VMware Discovery from vCenter (LIVE) or an RVTools workbook (IMPORT).
func (a StageAgent) runVMware(ctx context.Context, env stageagent.ExecutionEnvelope, base stageagent.ResultEnvelope, input stageagent.DiscoveryInput) (stageagent.ResultEnvelope, error) {
	var (
		canon      inventory.CanonicalInventory
		source     = stageagent.CollectionLIVE
		sourceKind = inventory.SourceVCenter
		rawRef     *stageagent.ArtifactRef
		reportRef  *stageagent.ArtifactRef
		workbook   = input.RVToolsWorkbookRef
	)

	importRVTools := func() (normalizedResult, error) {
		var out normalizedResult
		det, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "rvtools.detect_workbook", map[string]any{
			"artifact_id": workbook.ArtifactID,
		})
		if err != nil {
			return out, err
		}
		var detection struct {
			Valid  bool   `json:"valid"`
			Reason string `json:"reason"`
		}
		if err := decodeInto(det, &detection); err != nil || !detection.Valid {
			return out, fmt.Errorf("invalid_workbook: %s", detection.Reason)
		}
		parsed, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "rvtools.parse_workbook", map[string]any{
			"artifact_id": workbook.ArtifactID,
		})
		if err != nil {
			return out, err
		}
		var p struct {
			ParseRef string `json:"parse_ref"`
		}
		if err := decodeInto(parsed, &p); err != nil || p.ParseRef == "" {
			return out, fmt.Errorf("rvtools parse result missing")
		}
		norm, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "rvtools.normalize_inventory", map[string]any{
			"parse_ref": p.ParseRef, "artifact_id": workbook.ArtifactID,
		})
		if err != nil {
			return out, err
		}
		return out, decodeInto(norm, &out)
	}

	if input.CollectionMode == stageagent.CollectionIMPORT {
		source = stageagent.CollectionIMPORT
		sourceKind = inventory.SourceRVTools
		if workbook == nil || workbook.ArtifactID == "" {
			return needsInputEnv(base, stageagent.Blocker{
				Code: "rvtools_workbook_missing", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				Message: "VMware import requires an uploaded RVTools workbook", ResolvableBy: stageagent.ResolvableOperator,
			}), nil
		}
		res, err := importRVTools()
		if err != nil {
			return needsInputEnv(base, stageagent.Blocker{
				Code: "rvtools_import_invalid", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				Message: "RVTools workbook could not be imported: " + err.Error(), ResolvableBy: stageagent.ResolvableOperator,
			}), nil
		}
		canon, reportRef = res.Canonical, res.ReportRef
	} else {
		accountRef := input.AccountRef
		if accountRef == "" {
			accountRef = env.AccountRef
		}
		if _, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "vmware.validate_account", map[string]any{
			"account_ref": accountRef,
		}); err != nil {
			return failEnv(base, vmwareFailure(err)), nil
		}
		coll, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "vmware.collect_inventory", map[string]any{
			"account_ref": accountRef,
		})
		if err != nil {
			return failEnv(base, vmwareFailure(err)), nil
		}
		var collected struct {
			Inventory   json.RawMessage        `json:"inventory"`
			RawRef      stageagent.ArtifactRef `json:"raw_evidence_ref"`
			CollectedAt time.Time              `json:"collected_at"`
		}
		if err := decodeInto(coll, &collected); err != nil {
			return failEnv(base, "collection_failed"), nil
		}
		rawRef = &collected.RawRef
		norm, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "vmware.normalize_inventory", map[string]any{
			"inventory": collected.Inventory, "raw_evidence_ref": collected.RawRef, "collected_at": collected.CollectedAt,
		})
		if err != nil {
			return failEnv(base, "normalization_failed"), nil
		}
		var res normalizedResult
		if err := decodeInto(norm, &res); err != nil {
			return failEnv(base, "normalization_failed"), nil
		}
		canon = res.Canonical
		if workbook != nil && workbook.ArtifactID != "" {
			if rv, err := importRVTools(); err == nil {
				canon = inventory.Merge(canon, rv.Canonical)
				reportRef = rv.ReportRef
				sourceKind = inventory.SourceMixed
			} else {
				canon.Findings = append(canon.Findings, inventory.Finding{
					Code: "rvtools_merge_skipped", Severity: inventory.SeverityWarning,
					Message: "attached RVTools workbook could not be merged: " + err.Error(),
				})
			}
		}
	}

	hash, err := inventory.Hash(canon)
	if err != nil {
		return failEnv(base, "output_build_failed"), nil
	}
	canonPayload, err := json.Marshal(canon)
	if err != nil {
		return failEnv(base, "output_build_failed"), nil
	}
	canonWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "artifact.write", map[string]any{
		"kind": stageagent.KindCanonicalInventory, "schema_name": stageagent.SchemaCanonicalInventory,
		"sensitivity": "restricted", "origin": "AGENT", "payload": json.RawMessage(canonPayload),
	})
	if err != nil {
		return failEnv(base, "artifact_write_failed"), err
	}
	canonRef := artifactRefFromAny(canonWrite)

	selected := append([]string(nil), input.SourceVMIDs...)
	if len(selected) == 0 {
		for _, vm := range canon.VMs() {
			if !vm.Template {
				selected = append(selected, vm.ID)
			}
		}
	}
	out := stageagent.DiscoveryOutput{
		SchemaVersion:             stageagent.SchemaDiscoveryOutput,
		SelectedVMs:               selected,
		InventoryHash:             hash,
		CanonicalInventoryHash:    hash,
		CommunicationRequirements: []stageagent.CommunicationRequirement{},
		Warnings:                  []stageagent.Blocker{},
		Blockers:                  []stageagent.Blocker{},
		Inventory:                 classic.Inventory{Resources: []classic.Resource{}, Categories: []classic.Category{}},
		Findings:                  []stageagent.FindingDTO{},
		AnalysisStatus:            string(AnalysisCompleted),
		CollectionSource:          source,
		Platform:                  stageagent.PlatformVMware,
		SourceKind:                sourceKind,
		Completeness:              canon.Completeness,
		CanonicalInventory:        &canon,
		CanonicalInventoryRef:     &canonRef,
		RawEvidenceRef:            rawRef,
		RVToolsWorkbookRef:        workbook,
		RVToolsReportRef:          reportRef,
		Review: stageagent.ReviewDTO{
			Mode: input.ReviewMode, Status: "completed", PolicyVersion: "vmware-discovery.v1", InputHash: hash,
		},
	}
	if source == stageagent.CollectionIMPORT {
		out.Warnings = append(out.Warnings, stageagent.Blocker{
			Code: "inventory_imported", Severity: stageagent.SeverityWarning,
			Category: stageagent.CategoryMissingInfo, Message: "VMware inventory loaded from an RVTools workbook",
			ResolvableBy: stageagent.ResolvableOperator,
		})
	}
	if canon.Completeness == inventory.Partial {
		out.Warnings = append(out.Warnings, stageagent.Blocker{
			Code: "inventory_partial", Severity: stageagent.SeverityWarning,
			Category: stageagent.CategoryEvidenceGap, Message: "VMware inventory is partial; review the findings",
			ResolvableBy: stageagent.ResolvableOperator,
		})
	}
	for _, f := range canon.Findings {
		out.Findings = append(out.Findings, stageagent.FindingDTO{
			Code: f.Code, ResourceID: f.EntityID, Message: f.Message, Severity: f.Severity,
		})
		if f.Severity == inventory.SeverityBlocker {
			out.Blockers = append(out.Blockers, stageagent.Blocker{
				Code: f.Code, Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				Message: f.Message, ResolvableBy: stageagent.ResolvableOperator,
			})
		}
	}

	writeRes, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "artifact.write", map[string]any{
		"kind": stageagent.KindDiscoveryOutput, "schema_name": stageagent.SchemaDiscoveryOutput,
		"sensitivity": "restricted", "origin": "AGENT", "payload": out,
	})
	if err != nil {
		return failEnv(base, "artifact_write_failed"), err
	}
	ref := artifactRefFromAny(writeRes)
	base.Outcome = stageagent.OutcomeSucceeded
	if len(out.Blockers) > 0 {
		base.Outcome = stageagent.OutcomeNeedsInput
	}
	base.Summary = fmt.Sprintf("VMware inventory from %s: %d VM(s), completeness %s", sourceKind, len(canon.VMs()), canon.Completeness)
	base.Blockers = out.Blockers
	base.Warnings = out.Warnings
	base.OutputSchema = stageagent.SchemaDiscoveryOutput
	base.OutputArtifactRef = ref.ArtifactID
	base.OutputSHA256 = ref.SHA256
	base.CompletedAt = time.Now().UTC()
	return base, nil
}
