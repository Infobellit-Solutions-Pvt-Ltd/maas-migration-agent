package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// ToolInvoker is the Gateway surface the Discovery StageAgent needs.
type ToolInvoker interface {
	InvokeFromEnvelope(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error)
	ClearScratch(executionID string)
}

// StageAgent is the DISCOVERY fixed-graph adapter (§16.6).
type StageAgent struct {
	Gateway ToolInvoker
}

// AgentID implements stageagent.StageAgent.
func (StageAgent) AgentID() string { return stageagent.AgentDiscovery }

// Stage implements stageagent.StageAgent.
func (StageAgent) Stage() string { return stageagent.StageDiscovery }

// ToolProfile implements stageagent.StageAgent.
func (StageAgent) ToolProfile() string { return stageagent.ProfileDiscoveryReadonly }

// Run executes LIVE or IMPORT discovery.
func (a StageAgent) Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
	started := time.Now().UTC()
	defer a.Gateway.ClearScratch(env.ExecutionID)

	base := stageagent.ResultEnvelope{
		SchemaVersion: stageagent.SchemaAgentResult,
		ExecutionID:   env.ExecutionID,
		Stage:         stageagent.StageDiscovery,
		AgentID:       stageagent.AgentDiscovery,
		AttemptNo:     env.AttemptNo,
		Trigger:       env.Trigger,
		StartedAt:     started,
		Blockers:      []stageagent.Blocker{},
		Warnings:      []stageagent.Blocker{},
	}

	inputArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "artifact.read", map[string]any{
		"artifact_id": env.InputRef.ArtifactID,
	})
	if err != nil {
		return failEnv(base, "artifact_read_failed"), err
	}
	input, err := decodeDiscoveryInput(inputArt)
	if err != nil {
		return failEnv(base, "invalid_input"), nil
	}

	if input.Platform == stageagent.PlatformVMware {
		return a.runVMware(ctx, env, base, input)
	}

	var (
		accountID        int64
		inventory        classic.Inventory
		collectionSource = stageagent.CollectionLIVE
		attempts         []Attempt
	)

	if input.CollectionMode == stageagent.CollectionIMPORT {
		collectionSource = stageagent.CollectionIMPORT
		if input.InventoryImportRef == nil {
			return needsInputEnv(base, stageagent.Blocker{
				Code: "inventory_import_invalid", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				Message: "import mode requires inventory_import_ref", ResolvableBy: stageagent.ResolvableOperator,
			}), nil
		}
		impArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "artifact.read", map[string]any{
			"artifact_id": input.InventoryImportRef.ArtifactID,
		})
		if err != nil {
			return failEnv(base, "import_read_failed"), err
		}
		imp, err := decodeInventoryImport(impArt)
		if err != nil {
			return needsInputEnv(base, stageagent.Blocker{
				Code: "inventory_import_invalid", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				Message: "import artifact invalid", ResolvableBy: stageagent.ResolvableOperator,
			}), nil
		}
		imported, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "discovery.import_inventory", map[string]any{
			"import": imp, "account_id": accountHint(env),
		})
		if err != nil {
			return needsInputEnv(base, stageagent.Blocker{
				Code: "inventory_import_invalid", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				Message: "import validation failed", ResolvableBy: stageagent.ResolvableOperator,
			}), nil
		}
		ir, err := decodeImportResult(imported)
		if err != nil {
			return failEnv(base, "import_decode_failed"), nil
		}
		accountID, inventory = ir.AccountID, ir.Inventory
	} else {
		accountRef := input.AccountRef
		if accountRef == "" {
			accountRef = env.AccountRef
		}
		acc, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "classic.validate_account", map[string]any{
			"account_ref": accountRef,
		})
		if err != nil {
			return failEnv(base, FailureCategory(err)), nil
		}
		accountID = intFromAny(acc, "account_id")
		includeSubnets := input.Collection.IncludeSubnets // NewDiscoveryInput defaults true
		coll, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "classic.collect_inventory", map[string]any{
			"account_ref": accountRef, "account_id": accountID, "include_subnets": includeSubnets,
		})
		if err != nil {
			return failEnv(base, FailureCategory(err)), nil
		}
		inventory = inventoryFromAny(coll)
		if managed, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "ibmcloud.collect_managed_services", map[string]any{
			"account_ref": accountRef,
		}); err == nil {
			inventory = mergeInv(inventory, inventoryFromAny(managed))
		}
		attempts = []Attempt{{Number: 1, Outcome: "completed"}}
	}

	analysisStatus := AnalysisCompleted
	var analysis Analysis
	analysisRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "discovery.analyze_evidence", map[string]any{
		"account_id": accountID, "inventory": inventory, "mode": input.ReviewMode,
	})
	if err != nil {
		analysisStatus = AnalysisFailed
		analysis = Analysis{Inventory: inventory, Findings: []Finding{}}
	} else {
		analysis, _ = decodeAnalysis(analysisRaw)
		inventory = analysis.Inventory
	}

	var comms CommunicationResult
	if commsRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "discovery.derive_communication", map[string]any{
		"communication_inputs": input.CommunicationInputs, "no_communication_confirmed": input.NoCommunicationConfirmed,
		"inventory": inventory, "selected_vms": input.SourceVMIDs,
	}); err == nil {
		comms, _ = decodeComms(commsRaw)
	}

	output, err := BuildOutput(accountID, input.SourceVMIDs, inventory, analysis.Findings, analysis.Review, analysisStatus, collectionSource, comms, attempts)
	if err != nil {
		return failEnv(base, "output_build_failed"), nil
	}

	writeRes, err := a.Gateway.InvokeFromEnvelope(ctx, env, stageagent.ProfileDiscoveryReadonly, "artifact.write", map[string]any{
		"kind": stageagent.KindDiscoveryOutput, "schema_name": stageagent.SchemaDiscoveryOutput,
		"sensitivity": "restricted", "origin": "AGENT", "payload": output,
	})
	if err != nil {
		return failEnv(base, "artifact_write_failed"), err
	}
	ref := artifactRefFromAny(writeRes)

	outcome := stageagent.OutcomeSucceeded
	blockers := append([]stageagent.Blocker(nil), output.Blockers...) // includes derive_communication blockers
	warnings := append([]stageagent.Blocker(nil), output.Warnings...)
	if len(comms.Blockers) > 0 {
		outcome = stageagent.OutcomeNeedsInput
	}
	for _, b := range blockers {
		if b.Category == stageagent.CategoryUnsupported {
			outcome = stageagent.OutcomeBlocked
		}
	}
	if analysisStatus == AnalysisFailed && outcome == stageagent.OutcomeSucceeded {
		outcome = stageagent.OutcomeBlocked
	}

	base.Outcome = outcome
	base.Summary = discoverySummary(outcome, len(blockers))
	base.Blockers = blockers
	base.Warnings = warnings
	base.OutputSchema = stageagent.SchemaDiscoveryOutput
	base.OutputArtifactRef = ref.ArtifactID
	base.OutputSHA256 = ref.SHA256
	base.CompletedAt = time.Now().UTC()
	return base, nil
}

func failEnv(base stageagent.ResultEnvelope, category string) stageagent.ResultEnvelope {
	base.Outcome = stageagent.OutcomeFailed
	base.FailureCategory = category
	base.Summary = "discovery failed"
	base.Blockers = []stageagent.Blocker{{
		Code: category, Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryException,
		Message: "discovery execution failed", ResolvableBy: stageagent.ResolvableEngineer,
	}}
	base.CompletedAt = time.Now().UTC()
	return base
}

func needsInputEnv(base stageagent.ResultEnvelope, b stageagent.Blocker) stageagent.ResultEnvelope {
	base.Outcome = stageagent.OutcomeNeedsInput
	base.Summary = "discovery needs input"
	base.Blockers = []stageagent.Blocker{b}
	base.CompletedAt = time.Now().UTC()
	return base
}

func discoverySummary(outcome string, blockers int) string {
	switch outcome {
	case stageagent.OutcomeNeedsInput:
		return fmt.Sprintf("Discovery needs input; %d blocker(s)", blockers)
	case stageagent.OutcomeBlocked:
		return fmt.Sprintf("Discovery blocked; %d blocker(s)", blockers)
	case stageagent.OutcomeFailed:
		return "Discovery failed"
	default:
		return "Inventory collected"
	}
}

func decodeDiscoveryInput(raw any) (stageagent.DiscoveryInput, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.DiscoveryInput{}, err
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.DiscoveryInput{}, err
	}
	var in stageagent.DiscoveryInput
	if len(wrap.Payload) > 0 {
		if err := json.Unmarshal(wrap.Payload, &in); err != nil {
			return stageagent.DiscoveryInput{}, err
		}
		return in, nil
	}
	return in, errors.New("missing payload")
}

func decodeInventoryImport(raw any) (stageagent.InventoryImport, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.InventoryImport{}, err
	}
	var wrap struct {
		Payload stageagent.InventoryImport `json:"payload"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.InventoryImport{}, err
	}
	return wrap.Payload, nil
}

func decodeImportResult(raw any) (ImportResult, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return ImportResult{}, err
	}
	var ir ImportResult
	return ir, json.Unmarshal(b, &ir)
}

func decodeAnalysis(raw any) (Analysis, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return Analysis{}, err
	}
	var a Analysis
	return a, json.Unmarshal(b, &a)
}

func decodeComms(raw any) (CommunicationResult, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return CommunicationResult{}, err
	}
	var c CommunicationResult
	return c, json.Unmarshal(b, &c)
}

func inventoryFromAny(raw any) classic.Inventory {
	b, _ := json.Marshal(raw)
	var wrap struct {
		Inventory classic.Inventory `json:"inventory"`
	}
	_ = json.Unmarshal(b, &wrap)
	return wrap.Inventory
}

func mergeInv(a, b classic.Inventory) classic.Inventory {
	a.Resources = append(a.Resources, b.Resources...)
	a.Categories = append(a.Categories, b.Categories...)
	return a
}

func intFromAny(raw any, key string) int64 {
	b, _ := json.Marshal(raw)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case json.Number:
		n, _ := v.Int64()
		return n
	}
	return 0
}

func artifactRefFromAny(raw any) stageagent.ArtifactRef {
	b, _ := json.Marshal(raw)
	var m struct {
		ArtifactID string `json:"artifact_id"`
		Version    int    `json:"version"`
		SHA256     string `json:"sha256"`
	}
	_ = json.Unmarshal(b, &m)
	return stageagent.ArtifactRef{ArtifactID: m.ArtifactID, Version: m.Version, SHA256: m.SHA256}
}

func accountHint(env stageagent.ExecutionEnvelope) int64 {
	if env.Extras == nil {
		return 0
	}
	var id int64
	fmt.Sscan(env.Extras["account_id"], &id)
	return id
}

// GatewayInvoker adapts toolgateway.Gateway InvokeFromEnvelope + ClearScratch.
type GatewayInvoker struct {
	Invoke func(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error)
	Clear  func(executionID string)
}

// InvokeFromEnvelope implements ToolInvoker.
func (g GatewayInvoker) InvokeFromEnvelope(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error) {
	return g.Invoke(ctx, env, profile, name, args)
}

// ClearScratch implements ToolInvoker.
func (g GatewayInvoker) ClearScratch(executionID string) {
	if g.Clear != nil {
		g.Clear(executionID)
	}
}
