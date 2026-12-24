package profilemapping

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// ToolInvoker is the Gateway surface the Profile Mapping StageAgent needs.
type ToolInvoker interface {
	InvokeFromEnvelope(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error)
	ClearScratch(executionID string)
}

// StageAgent is the PROFILE_MAPPING fixed-graph adapter (§16.6).
type StageAgent struct {
	Gateway ToolInvoker
}

// AgentID implements stageagent.StageAgent.
func (StageAgent) AgentID() string { return stageagent.AgentProfileMapping }

// Stage implements stageagent.StageAgent.
func (StageAgent) Stage() string { return stageagent.StageProfileMapping }

// ToolProfile implements stageagent.StageAgent.
func (StageAgent) ToolProfile() string { return stageagent.ProfileDesignReadonly }

// Run executes Profile Mapping: map_profiles → score_readiness → artifact.write.
func (a StageAgent) Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
	started := time.Now().UTC()
	defer a.Gateway.ClearScratch(env.ExecutionID)

	base := stageagent.ResultEnvelope{
		SchemaVersion: stageagent.SchemaAgentResult,
		ExecutionID:   env.ExecutionID,
		Stage:         stageagent.StageProfileMapping,
		AgentID:       stageagent.AgentProfileMapping,
		AttemptNo:     env.AttemptNo,
		Trigger:       env.Trigger,
		StartedAt:     started,
		Blockers:      []stageagent.Blocker{},
		Warnings:      []stageagent.Blocker{},
	}
	profile := stageagent.ProfileDesignReadonly

	inputArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.read", map[string]any{
		"artifact_id": env.InputRef.ArtifactID,
	})
	if err != nil {
		return failEnv(base, "artifact_read_failed"), err
	}
	input, err := decodeProfileMappingInput(inputArt)
	if err != nil {
		return failEnv(base, "invalid_input"), nil
	}

	sdArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.read", map[string]any{
		"artifact_id": input.SourceDesignRef.ArtifactID,
	})
	if err != nil {
		return failEnv(base, "source_design_read_failed"), err
	}
	sdOut, sdSHA, err := decodeSourceDesignOutput(sdArt)
	if err != nil {
		return failEnv(base, "invalid_source_design"), nil
	}
	if input.SourceDesignRef.SHA256 != "" && sdSHA != "" && input.SourceDesignRef.SHA256 != sdSHA {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "overlay_conflict", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "source_design_ref sha256 mismatch", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}

	if isVMwareSource(sdOut) || input.Platform == stageagent.PlatformVMware {
		if !isVMwareSource(sdOut) || (input.Platform != "" && input.Platform != stageagent.PlatformVMware) {
			return failEnv(base, "platform_mismatch"), nil
		}
		return a.runHyperV(ctx, env, base, profile, input, sdOut, sdSHA)
	}
	if input.TargetEnvironment == stageagent.TargetEnvironmentHyperV {
		return failEnv(base, "platform_mismatch"), nil
	}

	source, err := a.rebuildSourceDesign(ctx, env, profile, sdOut, sdSHA)
	if err != nil {
		return failEnv(base, "source_design_rebuild_failed"), nil
	}

	facts := FactsFromInput(input.Facts)
	mapRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "profilemapping.map_profiles", map[string]any{
		"account_id": input.AccountID, "source_design": source, "facts": facts, "selected_vm_ids": input.SelectedVMIDs,
	})
	if err != nil {
		return failEnv(base, "map_profiles_failed"), err
	}
	mapped, err := decodeMappingResult(mapRaw)
	if err != nil {
		return failEnv(base, "map_decode_failed"), nil
	}

	scoreRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "profilemapping.score_readiness", map[string]any{
		"resources": source.Topology.Resources, "facts": facts, "selected_vm_ids": input.SelectedVMIDs,
	})
	if err != nil {
		return failEnv(base, "score_readiness_failed"), err
	}
	assessments, rulesHash, err := decodeReadinessResult(scoreRaw)
	if err != nil {
		return failEnv(base, "readiness_decode_failed"), nil
	}
	mapped.Readiness = assessments
	mapped.ReadinessRulesHash = rulesHash

	output := BuildStageOutput(input, mapped)
	// Validator pins source_design_hash to the SD *output* artifact, not the diagram companion.
	if input.SourceDesignRef.SHA256 != "" {
		output.SourceDesignHash = input.SourceDesignRef.SHA256
	}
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
	for _, m := range output.Mappings {
		if m.Mapping.MappingStatus == "unresolved" {
			blockers = append(blockers, stageagent.Blocker{
				Code: "unsupported_mapping", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
				ResourceKey: m.Resource.Kind + ":" + m.Resource.ID, Message: "No catalog mapping for this VM",
				ResolvableBy: stageagent.ResolvableOperator,
			})
			outcome = stageagent.OutcomeNeedsInput
		}
		if m.Mapping.MappingStatus == "fallback" {
			warnings = append(warnings, stageagent.Blocker{
				Code: "fallback_review", Severity: stageagent.SeverityWarning, Category: stageagent.CategoryDecision,
				ResourceKey: m.Resource.Kind + ":" + m.Resource.ID, Message: findingMessage("fallback_review"),
				ResolvableBy: stageagent.ResolvableOperator,
			})
		}
	}
	for _, r := range output.Readiness {
		for _, c := range r.Checks {
			if c.Status != CheckFAIL {
				continue
			}
			cat, by := stageagent.MapFindingCategory(c.Code)
			blockers = append(blockers, stageagent.Blocker{
				Code: c.Code, Severity: stageagent.SeverityBlocker, Category: cat,
				ResourceKey: r.ResourceKind + ":" + r.ResourceID, Message: c.Code, ResolvableBy: by,
			})
			if c.Code == "os_unsupported" {
				outcome = stageagent.OutcomeBlocked
			} else if outcome == stageagent.OutcomeSucceeded {
				outcome = stageagent.OutcomeNeedsInput
			}
		}
	}

	base.Outcome = outcome
	base.Summary = profileMappingSummary(outcome, len(blockers))
	base.Blockers = blockers
	base.Warnings = warnings
	base.OutputSchema = stageagent.SchemaProfileMappingOutput
	base.OutputArtifactRef = outRef.ArtifactID
	base.OutputSHA256 = outRef.SHA256
	base.CompletedAt = time.Now().UTC()
	return base, nil
}

func (a StageAgent) rebuildSourceDesign(ctx context.Context, env stageagent.ExecutionEnvelope, profile string, sdOut stageagent.SourceDesignOutput, sdSHA string) (sourcedesign.Result, error) {
	if sdOut.DiagramRef == nil || sdOut.DiagramRef.ArtifactID == "" {
		return sourcedesign.Result{}, errors.New("missing diagram")
	}
	diagArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.read", map[string]any{
		"artifact_id": sdOut.DiagramRef.ArtifactID,
	})
	if err != nil {
		return sourcedesign.Result{}, err
	}
	xml, diagSHA, rulesSHA, renderer := decodeDiagramArtifact(diagArt, sdOut)
	inv := classic.Inventory{Resources: sdOut.Topology.Resources, Categories: sdOut.Topology.Categories}
	normalized, err := evidence.Normalize(ctx, inv, 0)
	if err != nil {
		// Account may be on resources; try with first resource account.
		accountID := int64(0)
		for _, r := range sdOut.Topology.Resources {
			if r.AccountID > 0 {
				accountID = r.AccountID
				break
			}
		}
		normalized, err = evidence.Normalize(ctx, inv, accountID)
		if err != nil {
			return sourcedesign.Result{}, err
		}
	}
	accountID := int64(0)
	for _, r := range normalized.Resources {
		if r.AccountID > 0 {
			accountID = r.AccountID
			break
		}
	}
	invHash, err := evidence.Hash(accountID, normalized)
	if err != nil {
		return sourcedesign.Result{}, err
	}
	if renderer == "" {
		renderer = "source-design-drawio-v11"
	}
	if rulesSHA == "" && sdOut.ArtifactHashes != nil {
		rulesSHA = sdOut.ArtifactHashes["rules"]
	}
	if diagSHA == "" {
		diagSHA = sdOut.DiagramSHA256
	}
	if xml == "" {
		return sourcedesign.Result{}, errors.New("empty diagram")
	}
	present := map[string]bool{}
	for _, r := range normalized.Resources {
		present[r.Kind+":"+r.ID] = true
	}
	rels := make([]sourcedesign.Relationship, 0, len(sdOut.Topology.Relationships))
	for _, r := range sdOut.Topology.Relationships {
		if !present[r.From] || !present[r.To] {
			continue // Normalize drops subnets; drop dangling membership edges.
		}
		rels = append(rels, sourcedesign.Relationship{From: r.From, To: r.To, Kind: r.Kind, Origin: r.Origin})
	}
	return sourcedesign.Result{
		InputHash: invHash, SelectedVMIDs: sdOut.SelectedVMIDs, RequiresReview: true,
		Topology: sourcedesign.Topology{
			Resources: normalized.Resources, Categories: normalized.Categories,
			Relationships: rels, SelectedVMIDs: sdOut.SelectedVMIDs, Highlighted: sdOut.Topology.Highlighted,
		},
		Artifact: sourcedesign.Artifact{XML: xml, SHA256: diagSHA, RulesSHA256: rulesSHA, RendererVersion: renderer},
	}, nil
}

func profileMappingSummary(outcome string, blockers int) string {
	switch outcome {
	case stageagent.OutcomeNeedsInput:
		return fmt.Sprintf("Profile mapping needs input; %d blocker(s)", blockers)
	case stageagent.OutcomeBlocked:
		return fmt.Sprintf("Profile mapping blocked; %d blocker(s)", blockers)
	case stageagent.OutcomeFailed:
		return "Profile mapping failed"
	default:
		return "Profile mapping and readiness complete"
	}
}

func failEnv(base stageagent.ResultEnvelope, category string) stageagent.ResultEnvelope {
	base.Outcome = stageagent.OutcomeFailed
	base.FailureCategory = category
	base.Summary = "profile mapping failed"
	base.Blockers = []stageagent.Blocker{{
		Code: category, Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryException,
		Message: "profile mapping execution failed", ResolvableBy: stageagent.ResolvableEngineer,
	}}
	base.CompletedAt = time.Now().UTC()
	return base
}

func needsInputEnv(base stageagent.ResultEnvelope, b stageagent.Blocker) stageagent.ResultEnvelope {
	base.Outcome = stageagent.OutcomeNeedsInput
	base.Summary = "profile mapping needs input"
	base.Blockers = []stageagent.Blocker{b}
	base.CompletedAt = time.Now().UTC()
	return base
}

func decodeProfileMappingInput(raw any) (stageagent.ProfileMappingInput, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.ProfileMappingInput{}, err
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.ProfileMappingInput{}, err
	}
	var in stageagent.ProfileMappingInput
	if len(wrap.Payload) == 0 {
		return in, errors.New("missing payload")
	}
	return in, json.Unmarshal(wrap.Payload, &in)
}

func decodeSourceDesignOutput(raw any) (stageagent.SourceDesignOutput, string, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.SourceDesignOutput{}, "", err
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
		SHA256  string          `json:"sha256"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.SourceDesignOutput{}, "", err
	}
	var out stageagent.SourceDesignOutput
	if len(wrap.Payload) == 0 {
		return out, "", errors.New("missing payload")
	}
	return out, wrap.SHA256, json.Unmarshal(wrap.Payload, &out)
}

func decodeDiagramArtifact(raw any, sdOut stageagent.SourceDesignOutput) (xml, sha, rules, renderer string) {
	// Prefer map fields — remashaling fails if a non-JSON payload was attached.
	if m, ok := raw.(map[string]any); ok {
		if s, ok := m["payload_text"].(string); ok {
			xml = s
		}
		if s, ok := m["sha256"].(string); ok {
			sha = s
		}
	}
	if xml == "" {
		b, err := json.Marshal(raw)
		if err == nil {
			var wrap struct {
				Payload     json.RawMessage `json:"payload"`
				PayloadText string          `json:"payload_text"`
				SHA256      string          `json:"sha256"`
			}
			_ = json.Unmarshal(b, &wrap)
			if sha == "" {
				sha = wrap.SHA256
			}
			if wrap.PayloadText != "" {
				xml = wrap.PayloadText
			} else if len(wrap.Payload) > 0 {
				var s string
				if json.Unmarshal(wrap.Payload, &s) == nil {
					xml = s
				} else if json.Valid(wrap.Payload) {
					xml = string(wrap.Payload)
				}
			}
		}
	}
	if sdOut.ArtifactHashes != nil {
		rules = sdOut.ArtifactHashes["rules"]
		renderer = sdOut.ArtifactHashes["renderer"]
	}
	return xml, sha, rules, renderer
}

func decodeMappingResult(raw any) (Result, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return Result{}, err
	}
	var out Result
	return out, json.Unmarshal(b, &out)
}

func decodeReadinessResult(raw any) ([]ReadinessAssessment, string, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, "", err
	}
	var wrap struct {
		Readiness          []ReadinessAssessment `json:"readiness"`
		ReadinessRulesHash string                `json:"readiness_rules_hash"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return nil, "", err
	}
	return wrap.Readiness, wrap.ReadinessRulesHash, nil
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
