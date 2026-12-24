package targetdesign

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign/hyperv"
)

// ToolInvoker is the Gateway surface the Target Design StageAgent needs.
type ToolInvoker interface {
	InvokeFromEnvelope(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error)
	ClearScratch(executionID string)
}

// StageAgent is the TARGET_DESIGN fixed-graph adapter (§16.6).
type StageAgent struct {
	Gateway ToolInvoker
}

// AgentID implements stageagent.StageAgent.
func (StageAgent) AgentID() string { return stageagent.AgentTargetDesign }

// Stage implements stageagent.StageAgent.
func (StageAgent) Stage() string { return stageagent.StageTargetDesign }

// ToolProfile implements stageagent.StageAgent.
func (StageAgent) ToolProfile() string { return stageagent.ProfileDesignReadonly }

// Run executes Target Design tool sequence and writes companions + output.
func (a StageAgent) Run(ctx context.Context, env stageagent.ExecutionEnvelope) (stageagent.ResultEnvelope, error) {
	started := time.Now().UTC()
	defer a.Gateway.ClearScratch(env.ExecutionID)

	base := stageagent.ResultEnvelope{
		SchemaVersion: stageagent.SchemaAgentResult,
		ExecutionID:   env.ExecutionID,
		Stage:         stageagent.StageTargetDesign,
		AgentID:       stageagent.AgentTargetDesign,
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
	input, err := decodeTargetDesignInput(inputArt)
	if err != nil {
		return failEnv(base, "invalid_input"), nil
	}

	discArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.read", map[string]any{
		"artifact_id": input.DiscoveryRef.ArtifactID,
	})
	if err != nil {
		return failEnv(base, "discovery_read_failed"), err
	}
	disc, discSHA, err := decodeDiscoveryOutput(discArt)
	if err != nil {
		return failEnv(base, "invalid_discovery"), nil
	}
	if input.DiscoveryRef.SHA256 != "" && discSHA != "" && input.DiscoveryRef.SHA256 != discSHA {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "overlay_conflict", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "discovery_ref sha256 mismatch", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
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

	pmArt, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.read", map[string]any{
		"artifact_id": input.ProfileMappingRef.ArtifactID,
	})
	if err != nil {
		return failEnv(base, "profile_mapping_read_failed"), err
	}
	pmOut, pmSHA, err := decodeProfileMappingOutput(pmArt)
	if err != nil {
		return failEnv(base, "invalid_profile_mapping"), nil
	}
	if input.ProfileMappingRef.SHA256 != "" && pmSHA != "" && input.ProfileMappingRef.SHA256 != pmSHA {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "overlay_conflict", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "profile_mapping_ref sha256 mismatch", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}

	hypervMapping := isHyperVMapping(pmOut)
	if hypervMapping {
		if classicRequirementsPresent(input.Requirements) && input.Requirements.HyperV == nil {
			return failEnv(base, "platform_mismatch"), nil
		}
		return a.runHyperV(ctx, env, base, profile, input, disc, discSHA, sdOut, sdSHA, pmOut, pmSHA)
	}
	if input.Requirements.HyperV != nil {
		return failEnv(base, "platform_mismatch"), nil
	}
	if missingRequirements(input.Requirements) {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "missing_requirements", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "Target design requirements are incomplete", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}

	source := rebuildSourceDesign(sdOut, sdSHA)
	mapping := resultFromProfileMappingOutput(pmOut)
	selectedKeys := selectedKeysFrom(sdOut.SelectedVMIDs, pmOut.SelectedVMIDs, disc.SelectedVMs)
	selected := selectedResources(source.Topology.Resources, selectedKeys)
	req := RequirementsFromInput(input.AccountID, selectedKeys, input.Requirements)

	subnetCIDR := req.SubnetCIDR
	if subnetCIDR == "" && len(req.Subnets) > 0 {
		subnetCIDR = req.Subnets[0].CIDR
	}
	mapRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.map_ips", map[string]any{
		"subnet_cidr": subnetCIDR, "selected": selected, "selected_ids": selectedKeys, "overrides": req.IPOverrides,
		"requirements": req,
	})
	if err != nil {
		return failEnv(base, "map_ips_failed"), err
	}
	mapped, err := decodeMapIPs(mapRaw)
	if err != nil || len(mapped.Blockers) > 0 {
		return needsInputEnv(base, stageagent.Blocker{
			Code: "ip_unmappable", Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "Selected workloads could not be mapped to subnet IPs", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}

	fwRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.convert_firewall_rules", map[string]any{
		"resources": disc.Inventory.Resources, "selected": selected, "ip_mappings": mapped.Mappings,
	})
	if err != nil {
		return failEnv(base, "convert_firewall_failed"), err
	}
	converted, err := decodeConvertFirewall(fwRaw)
	if err != nil {
		return failEnv(base, "convert_firewall_decode_failed"), nil
	}

	sgRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.author_sg_policy", map[string]any{
		"converted_rules": converted.Rules, "untranslated": converted.Untranslated,
		"communication_requirements": disc.CommunicationRequirements,
		"public_workloads":           req.PublicWorkloads, "accepted_untranslated": req.AcceptedUntranslated,
	})
	if err != nil {
		return failEnv(base, "author_sg_failed"), err
	}
	sgRes, err := decodeAuthorSG(sgRaw)
	if err != nil {
		return failEnv(base, "author_sg_decode_failed"), nil
	}
	if len(sgRes.Blockers) > 0 || containsDecision(sgRes.Decisions, "firewall_rule_untranslatable") || containsDecision(sgRes.Decisions, "sg_broad_rule_not_public") {
		code := "missing_communication_evidence"
		if containsDecision(sgRes.Decisions, "firewall_rule_untranslatable") {
			code = "firewall_rule_untranslatable"
		} else if containsDecision(sgRes.Decisions, "sg_broad_rule_not_public") {
			code = "sg_broad_rule_not_public"
		}
		return needsInputEnv(base, stageagent.Blocker{
			Code: code, Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryDecision,
			Message: "Security group policy needs operator input", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}

	genRaw, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.generate_options", map[string]any{
		"source_design": source, "profile_mapping": mapping, "requirements": req,
		"discovery_inventory": &disc.Inventory, "communication_requirements": disc.CommunicationRequirements,
		"profile_intents": input.ProfileIntents, "trust_profile_mapping": true,
	})
	if err != nil {
		return failEnv(base, "generate_options_failed"), err
	}
	result, err := decodeGenerateResult(genRaw)
	if err != nil {
		return failEnv(base, "generate_decode_failed"), nil
	}
	if result.Status == "NEEDS_INPUT" || result.Status == "BLOCK" {
		code := "target_design_blocked"
		if result.Status == "NEEDS_INPUT" {
			code = "missing_requirements"
		}
		return needsInputEnv(base, stageagent.Blocker{
			Code: code, Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryMissingInfo,
			Message: "Target design needs input or is blocked", ResolvableBy: stageagent.ResolvableOperator,
		}), nil
	}

	_, err = a.Gateway.InvokeFromEnvelope(ctx, env, profile, "targetdesign.author_acl_policy", map[string]any{
		"policy": sgRes.Policy,
	})
	if err != nil {
		return failEnv(base, "author_acl_failed"), err
	}

	sgWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
		"kind": stageagent.KindSecurityGroupPolicy, "schema_name": stageagent.SchemaSecurityGroupPolicy,
		"sensitivity": "normal", "origin": "AGENT", "payload": sgRes.Policy,
	})
	if err != nil {
		return failEnv(base, "sg_policy_write_failed"), err
	}
	sgRef := artifactRefFromAny(sgWrite)

	diagramRefs := map[string]stageagent.ArtifactRef{}
	drawioRefs := map[string]stageagent.ArtifactRef{}
	for _, opt := range result.Options {
		if opt.Diagram == "" {
			continue
		}
		diagWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
			"kind": stageagent.KindTargetDesignDiagram, "schema_name": stageagent.SchemaTargetDesignDiagram,
			"sensitivity": "restricted", "origin": "AGENT", "content_type": "image/svg+xml",
			"payload_text": opt.Diagram,
		})
		if err != nil {
			return failEnv(base, "diagram_write_failed"), err
		}
		diagramRefs[opt.ID] = artifactRefFromAny(diagWrite)
		if opt.Drawio != "" {
			dioWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
				"kind": stageagent.KindTargetDesignDrawio, "schema_name": stageagent.SchemaTargetDesignDrawio,
				"sensitivity": "restricted", "origin": "AGENT", "content_type": "application/vnd.jgraph.mxfile",
				"payload_text": opt.Drawio,
			})
			if err != nil {
				return failEnv(base, "drawio_write_failed"), err
			}
			drawioRefs[opt.ID] = artifactRefFromAny(dioWrite)
		}
	}

	result.DiscoveryHash = discSHA
	if result.SecurityGroupPolicy == nil {
		p := sgRes.Policy
		result.SecurityGroupPolicy = &p
		result.SGPolicyHash = jsonHash(p)
	}
	output := BuildStageOutput(input, result, &sgRef, diagramRefs, drawioRefs)
	outWrite, err := a.Gateway.InvokeFromEnvelope(ctx, env, profile, "artifact.write", map[string]any{
		"kind": stageagent.KindTargetDesignOutput, "schema_name": stageagent.SchemaTargetDesignOutput,
		"sensitivity": "normal", "origin": "AGENT", "payload": output,
	})
	if err != nil {
		return failEnv(base, "artifact_write_failed"), err
	}
	outRef := artifactRefFromAny(outWrite)

	base.Outcome = stageagent.OutcomeSucceeded
	base.Summary = "Target design options generated"
	base.OutputSchema = stageagent.SchemaTargetDesignOutput
	base.OutputArtifactRef = outRef.ArtifactID
	base.OutputSHA256 = outRef.SHA256
	base.CompletedAt = time.Now().UTC()
	return base, nil
}

func isHyperVMapping(pm stageagent.ProfileMappingOutput) bool {
	if pm.Platform == stageagent.PlatformVMware || pm.TargetEnvironment == stageagent.TargetEnvironmentHyperV || pm.MigrationPath == stageagent.MigrationPathVMwareToHyperV {
		return true
	}
	for _, m := range pm.Mappings {
		if m.HyperVTarget != nil {
			return true
		}
	}
	return false
}

func classicRequirementsPresent(r stageagent.TargetDesignRequirements) bool {
	return r.SubnetCIDR != "" || r.AddressPrefix != "" || r.Access != "" || r.RangesReviewed
}

func missingHyperVRequirements(r stageagent.TargetDesignRequirements) bool {
	if r.HyperV == nil {
		return true
	}
	return len(hyperv.MissingRequirements(hyperv.RequirementsFromInput(r.HyperV))) > 0
}

func missingRequirements(r stageagent.TargetDesignRequirements) bool {
	return r.Name == "" || r.Access == "" || r.AddressPrefix == "" || (r.SubnetCIDR == "" && len(r.Subnets) == 0) ||
		r.Placement.ClassicDatacenter == "" || r.Placement.Region == "" || r.Placement.Zone == "" || !r.RangesReviewed
}

func selectedKeysFrom(lists ...[]string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, list := range lists {
		for _, id := range list {
			key := id
			if !containsColon(id) {
				key = "vm:" + id
			}
			key = normalizeSelectedKey(key)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, key)
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

func containsColon(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			return true
		}
	}
	return false
}

func normalizeSelectedKey(key string) string {
	if len(key) > 3 && key[:3] == "vm-" {
		return "vm:" + key[3:]
	}
	return key
}

func selectedResources(resources []classic.Resource, keys []string) []classic.Resource {
	want := map[string]bool{}
	for _, k := range keys {
		want[k] = true
	}
	out := []classic.Resource{}
	for _, r := range resources {
		if want[r.Kind+":"+r.ID] {
			out = append(out, r)
		}
	}
	return out
}

func rebuildSourceDesign(sdOut stageagent.SourceDesignOutput, sdSHA string) sourcedesign.Result {
	rels := make([]sourcedesign.Relationship, 0, len(sdOut.Topology.Relationships))
	for _, r := range sdOut.Topology.Relationships {
		rels = append(rels, sourcedesign.Relationship{From: r.From, To: r.To, Kind: r.Kind, Origin: r.Origin})
	}
	return sourcedesign.Result{
		InputHash: sdOut.InputHash, SelectedVMIDs: sdOut.SelectedVMIDs, RequiresReview: true,
		Topology: sourcedesign.Topology{
			Resources: sdOut.Topology.Resources, Categories: sdOut.Topology.Categories,
			Relationships: rels, SelectedVMIDs: sdOut.SelectedVMIDs, Highlighted: sdOut.Topology.Highlighted,
		},
		Artifact: sourcedesign.Artifact{SHA256: sdOut.DiagramSHA256, RulesSHA256: firstHash(sdOut.ArtifactHashes, "rules")},
	}
}

func firstHash(m map[string]string, key string) string {
	if m == nil {
		return ""
	}
	return m[key]
}

func resultFromProfileMappingOutput(out stageagent.ProfileMappingOutput) profilemapping.Result {
	mappings := make([]profilemapping.Mapping, 0, len(out.Mappings))
	for _, m := range out.Mappings {
		row := profilemapping.Mapping{
			Resource: profilemapping.ResourceInfo{ID: m.Resource.ID, Kind: m.Resource.Kind, Name: m.Resource.Name},
			Mapping: profilemapping.MappingMeta{
				SourceMatchStatus: m.Mapping.SourceMatchStatus, MappingStatus: m.Mapping.MappingStatus,
				MappingVersion: m.Mapping.MappingVersion, RequestedCategory: m.Mapping.RequestedCategory,
				ResolvedCategory: m.Mapping.ResolvedCategory,
			},
			Selection: profilemapping.Selection{
				DefaultIntent: m.Selection.DefaultIntent, SelectedIntent: m.Selection.SelectedIntent,
				SelectedProfile: m.Selection.SelectedProfile,
			},
		}
		if m.Recommendation != nil {
			row.Recommendation = &profilemapping.Recommendation{
				CustomerNote: m.Recommendation.CustomerNote, Profile: m.Recommendation.Profile,
				VCPUs: m.Recommendation.VCPUs, RAMGB: m.Recommendation.RAMGB, Family: m.Recommendation.Family,
				MappingVersion: m.Recommendation.MappingVersion, RequestedCategory: m.Recommendation.RequestedCategory,
				ResolvedCategory: m.Recommendation.ResolvedCategory,
			}
		}
		for _, o := range m.Options {
			row.Options = append(row.Options, profilemapping.ProfileOption{
				Intent: o.Intent, Profile: o.Profile, VCPUs: o.VCPUs, RAMGB: o.RAMGB, Family: o.Family,
			})
		}
		mappings = append(mappings, row)
	}
	facts := make([]profilemapping.WorkloadFacts, 0, len(out.SupplementalFacts))
	for _, f := range out.SupplementalFacts {
		facts = append(facts, profilemapping.WorkloadFacts{
			ResourceKind: f.ResourceKind, ResourceID: f.ResourceID, ClassicProfile: f.ClassicProfile,
			Processor: f.Processor, ProcessorCount: f.ProcessorCount, Category: f.Category,
			BootDiskID: f.BootDiskID, BootMode: f.BootMode,
		})
	}
	return profilemapping.Result{
		PolicyVersion: out.PolicyVersion, AccountID: out.AccountID, InputHash: out.InputHash,
		SourceDesignHash: out.SourceDesignHash, CatalogHash: out.CatalogHash,
		Mappings: mappings, Facts: facts, RequiresReview: true,
	}
}

func containsDecision(list []string, code string) bool {
	for _, s := range list {
		if s == code {
			return true
		}
	}
	return false
}

func failEnv(base stageagent.ResultEnvelope, category string) stageagent.ResultEnvelope {
	base.Outcome = stageagent.OutcomeFailed
	base.FailureCategory = category
	base.Summary = "target design failed"
	base.Blockers = []stageagent.Blocker{{
		Code: category, Severity: stageagent.SeverityBlocker, Category: stageagent.CategoryException,
		Message: "target design execution failed", ResolvableBy: stageagent.ResolvableEngineer,
	}}
	base.CompletedAt = time.Now().UTC()
	return base
}

func needsInputEnv(base stageagent.ResultEnvelope, b stageagent.Blocker) stageagent.ResultEnvelope {
	base.Outcome = stageagent.OutcomeNeedsInput
	base.Summary = "target design needs input"
	base.Blockers = []stageagent.Blocker{b}
	base.CompletedAt = time.Now().UTC()
	return base
}

func decodeTargetDesignInput(raw any) (stageagent.TargetDesignInput, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.TargetDesignInput{}, err
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.TargetDesignInput{}, err
	}
	var in stageagent.TargetDesignInput
	if len(wrap.Payload) == 0 {
		return in, errors.New("missing payload")
	}
	return in, json.Unmarshal(wrap.Payload, &in)
}

func decodeDiscoveryOutput(raw any) (stageagent.DiscoveryOutput, string, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.DiscoveryOutput{}, "", err
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
		SHA256  string          `json:"sha256"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.DiscoveryOutput{}, "", err
	}
	var out stageagent.DiscoveryOutput
	if len(wrap.Payload) == 0 {
		return out, "", errors.New("missing payload")
	}
	return out, wrap.SHA256, json.Unmarshal(wrap.Payload, &out)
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

func decodeProfileMappingOutput(raw any) (stageagent.ProfileMappingOutput, string, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return stageagent.ProfileMappingOutput{}, "", err
	}
	var wrap struct {
		Payload json.RawMessage `json:"payload"`
		SHA256  string          `json:"sha256"`
	}
	if err := json.Unmarshal(b, &wrap); err != nil {
		return stageagent.ProfileMappingOutput{}, "", err
	}
	var out stageagent.ProfileMappingOutput
	if len(wrap.Payload) == 0 {
		return out, "", errors.New("missing payload")
	}
	return out, wrap.SHA256, json.Unmarshal(wrap.Payload, &out)
}

func decodeMapIPs(raw any) (MapIPsResult, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return MapIPsResult{}, err
	}
	var out MapIPsResult
	return out, json.Unmarshal(b, &out)
}

func decodeConvertFirewall(raw any) (ConvertFirewallResult, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return ConvertFirewallResult{}, err
	}
	var out ConvertFirewallResult
	return out, json.Unmarshal(b, &out)
}

func decodeAuthorSG(raw any) (AuthorSGPolicyResult, error) {
	b, err := json.Marshal(raw)
	if err != nil {
		return AuthorSGPolicyResult{}, err
	}
	var out AuthorSGPolicyResult
	return out, json.Unmarshal(b, &out)
}

func decodeGenerateResult(raw any) (Result, error) {
	// Prefer in-process Result so Diagram/Drawio (json:"-") survive the tool return path.
	switch v := raw.(type) {
	case Result:
		return v, nil
	case *Result:
		if v == nil {
			return Result{}, errors.New("nil generate result")
		}
		return *v, nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return Result{}, err
	}
	var out Result
	return out, json.Unmarshal(b, &out)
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
