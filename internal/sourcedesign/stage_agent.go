package sourcedesign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// ToolInvoker is the Gateway surface the Source Design StageAgent needs.
type ToolInvoker interface {
	InvokeFromEnvelope(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error)
	ClearScratch(executionID string)
}

// StageAgent is the SOURCE_DESIGN fixed-graph adapter (§16.6).
type StageAgent struct {
	Gateway ToolInvoker
}

// AgentID implements stageagent.StageAgent.
func (StageAgent) AgentID() string { return stageagent.AgentSourceDesign }

// Stage implements stageagent.StageAgent.
func (StageAgent) Stage() string { return stageagent.StageSourceDesign }

// ToolProfile implements stageagent.StageAgent.
func (StageAgent) ToolProfile() string { return stageagent.ProfileDesignReadonly }

// Run executes Source Design: overlay → topology → diagram → dual artifact.write.
func (a StageAgent) Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
	started := time.Now().UTC()
	defer a.Gateway.ClearScratch(env.ExecutionID)

	base := stageagent.ResultEnvelope{
		SchemaVersion: stageagent.SchemaAgentResult,
		ExecutionID:   env.ExecutionID,
		Stage:         stageagent.StageSourceDesign,
		AgentID:       stageagent.AgentSourceDesign,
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
	input, err := decodeSourceDesignInput(inputArt)
	if err != nil {
		return failEnv(base, "invalid_input"), nil
	}

	discArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.read", map[string]any{
		"artifact_id": input.DiscoveryRef.ArtifactID,
	})
	if err != nil {
		return failEnv(base, "discovery_read_failed"), err
	}
	discovery, err := decodeDiscoveryOutput(discArt)
	if err != nil {
		return failEnv(base, "invalid_discovery"), nil
	}
	if input.DiscoveryRef.SHA256 != "" && discSHA(discArt) != "" && input.DiscoveryRef.SHA256 != discSHA(discArt) {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "overlay_conflict", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "discovery_ref sha256 mismatch", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}

	if discovery.Platform == stageagent.PlatformVMware || (discovery.CanonicalInventory != nil && discovery.CanonicalInventory.Platform == "vmware") {
		return a.runVMware(ctx, env, base, profile, input, discovery)
	}

	ovRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "sourcedesign.apply_overlay", map[string]any{
		"inventory": discovery.Inventory, "overlay": input.Overlay, "selected_vm_ids": input.SelectedVMIDs,
	})
	if err != nil {
		return failEnv(base, "overlay_failed"), err
	}
	ov, err := decodeOverlayResult(ovRaw)
	if err != nil {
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
		"inventory": ov.Inventory, "selected_vm_ids": input.SelectedVMIDs, "extra_findings": ov.Findings,
	})
	if err != nil {
		return failEnv(base, "topology_failed"), err
	}
	topology, err := decodeTopology(topoRaw)
	if err != nil {
		return failEnv(base, "topology_decode_failed"), nil
	}

	maxXML := input.Limits.MaxXMLBytes
	if maxXML < 1 {
		maxXML = stageagent.DefaultSourceDesignLimits().MaxXMLBytes
	}
	if input.Limits.MaxResources > 0 && len(topology.Resources) > input.Limits.MaxResources {
		return failEnv(base, "limit_exceeded"), nil
	}

	artRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "sourcedesign.render_diagram", map[string]any{
		"topology": topology, "max_xml_bytes": maxXML,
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

	inputHash := ComposeInputHash(discovery.InventoryHash, ov.OverlayHash)
	output := BuildStageOutput(input, discovery, topology, ov, artifact, diagRef, inputHash)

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
	base.Blockers = blockers
	base.Warnings = []stageagent.Blocker{}
	base.OutputSchema = stageagent.SchemaSourceDesignOutput
	base.OutputArtifactRef = outRef.ArtifactID
	base.OutputSHA256 = outRef.SHA256
	base.CompletedAt = time.Now().UTC()
	return base, nil
}

func sourceDesignSummary(outcome string, blockers int) string {
	switch outcome {
	case stageagent.OutcomeNeedsInput:
		return fmt.Sprintf("Source design needs input; %d blocker(s)", blockers)
	case stageagent.OutcomeBlocked:
		return fmt.Sprintf("Source design blocked; %d blocker(s)", blockers)
	case stageagent.OutcomeFailed:
		return "Source design failed"
	default:
		return "Source topology generated"
	}
}

func failEnv(base stageagent.ResultEnvelope, category string) stageagent.ResultEnvelope {
	base.Outcome = stageagent.OutcomeFailed
	base.FailureCategory = category
	base.Summary = "source design failed"
	base.Blockers = []stageagent.Blocker{{
		Code: category, Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryException,
		Message: "source design execution failed", ResolvableBy: stageagent.ResolvableEngineer,
	}}
	base.CompletedAt = time.Now().UTC()
	return base
}

func needsInputEnv(base stageagent.ResultEnvelope, b stageagent.Blocker) stageagent.ResultEnvelope {
	base.Outcome = stageagent.OutcomeNeedsInput
	base.Summary = "source design needs input"
	base.Blockers = []stageagent.Blocker{b}
	base.CompletedAt = time.Now().UTC()
	return base
}

type overlayToolResult struct {
	Inventory      classic.Inventory      `json:"inventory"`
	OverlayApplied []OverlayApplied       `json:"overlay_applied"`
	OverlayHash    string                 `json:"overlay_hash"`
	Blockers       []stageagent.Blocker   `json:"blockers"`
	Findings       []Finding              `json:"findings"`
}

func decodeSourceDesignInput(raw any) (stageagent.SourceDesignInput, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.SourceDesignInput{}, err
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.SourceDesignInput{}, err
	}
	var in stageagent.SourceDesignInput
	if len(wrap.Payload) == 0 {
		return in, errors.New("missing payload")
	}
	if err := json.Unmarshal(wrap.Payload, &in); err != nil {
		return stageagent.SourceDesignInput{}, err
	}
	return in, nil
}

func decodeDiscoveryOutput(raw any) (stageagent.DiscoveryOutput, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.DiscoveryOutput{}, err
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
		SHA256  string          `json:"sha256"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.DiscoveryOutput{}, err
	}
	var out stageagent.DiscoveryOutput
	if len(wrap.Payload) == 0 {
		return out, errors.New("missing payload")
	}
	return out, json.Unmarshal(wrap.Payload, &out)
}

func discSHA(raw any) string {
	b, _ := json.Marshal(raw)
	var wrap struct {
		SHA256 string `json:"sha256"`
	}
	_ = json.Unmarshal(b, &wrap)
	return wrap.SHA256
}

func decodeOverlayResult(raw any) (overlayToolResult, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return overlayToolResult{}, err
	}
	var out overlayToolResult
	return out, json.Unmarshal(b, &out)
}

func decodeTopology(raw any) (Topology, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return Topology{}, err
	}
	var t Topology
	return t, json.Unmarshal(b, &t)
}

func decodeArtifact(raw any) (Artifact, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return Artifact{}, err
	}
	var a Artifact
	return a, json.Unmarshal(b, &a)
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
