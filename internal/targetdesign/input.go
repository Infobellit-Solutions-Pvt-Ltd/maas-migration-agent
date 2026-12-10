package targetdesign

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

type designWork struct {
	result                    Result
	selected                  []classic.Resource
	mappings                  map[string]profilemapping.Mapping
	intents                   map[string]string
	sgPolicy                  *SecurityGroupPolicy
	discoveryInventory        *classic.Inventory
	communicationRequirements []stageagent.CommunicationRequirement
	sourceResources           []classic.Resource
}

func prepareInput(ctx context.Context, input Input, cfg AgentConfig, refs references) (*designWork, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(input.SourceDesign.Topology.Resources) > cfg.MaxResources || len(input.Requirements.Selected) > cfg.MaxResources {
		return nil, ErrLimit
	}
	data, err := json.Marshal(input)
	if err != nil {
		return nil, ErrInvalidInput
	}
	if len(data) > cfg.MaxInputBytes {
		return nil, ErrLimit
	}
	// Own every slice, map and pointer before canonicalizing a concurrent caller's snapshot.
	var owned Input
	if json.Unmarshal(data, &owned) != nil {
		return nil, ErrInvalidInput
	}
	input = owned
	if input.ProfileMapping.AccountID <= 0 {
		return nil, ErrInvalidInput
	}
	saved := input.ProfileMapping
	computed := saved
	if !input.TrustProfileMapping {
		mapper, err := profilemapping.NewAgent(ctx, profilemapping.AgentConfig{Timeout: cfg.Timeout, MaxResources: cfg.MaxResources, MaxInputBytes: cfg.MaxInputBytes, MaxOutputBytes: cfg.MaxInputBytes})
		if err != nil {
			return nil, ErrGeneration
		}
		computed, err = mapper.Generate(ctx, profilemapping.Input{AccountID: input.ProfileMapping.AccountID, SourceDesign: input.SourceDesign, Facts: input.ProfileMapping.Facts})
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, ErrInvalidInput
		}
		if saved.PolicyVersion != computed.PolicyVersion || saved.InputHash != computed.InputHash || saved.SourceDesignHash != computed.SourceDesignHash || saved.CatalogHash != computed.CatalogHash {
			return nil, ErrInvalidInput
		}
	}
	req := input.Requirements
	if err := resolvePublicWorkloads(ctx, &req, cfg.MaxResources); err != nil {
		return nil, err
	}
	canonicalRequirements(&req)
	work := &designWork{
		result: Result{
			Status: "PASS", PolicyVersion: policyVersion, RulesHash: refs.rulesHash, SkillHash: refs.skillHash,
			IconsHash: refs.iconsHash, SourceDesignHash: computed.SourceDesignHash, ProfileMappingHash: jsonHash(computed),
			Requirements: req, RequiresReview: true, Warnings: slices.Clone(refs.warnings),
		},
		mappings:                  map[string]profilemapping.Mapping{},
		intents:                   map[string]string{},
		discoveryInventory:        input.DiscoveryInventory,
		communicationRequirements: append([]stageagent.CommunicationRequirement(nil), input.CommunicationRequirements...),
		sourceResources:           append([]classic.Resource(nil), input.SourceDesign.Topology.Resources...),
	}
	for _, c := range input.ProfileIntents {
		work.intents[c.ResourceID] = c.Intent
		if !strings.Contains(c.ResourceID, ":") {
			work.intents["vm:"+c.ResourceID] = c.Intent
		}
	}
	for _, finding := range computed.Findings {
		if finding.Code == "source_evidence_incomplete" {
			work.result.Warnings = append(work.result.Warnings, "Source inventory has unresolved evidence; inspect Source Design before deployment.")
			break
		}
	}
	if len(req.Ingress) > 0 || len(req.Egress) > 0 || len(req.InternalFlows) > 0 {
		work.result.Warnings = append(work.result.Warnings, "Legacy transport settings are not applied as SG rules; use discovery communication requirements and firewall conversion.")
	}
	for _, r := range refs.rules.Rules {
		work.result.Rules = append(work.result.Rules, RuleResult{ID: r.ID, Status: "PASS", Message: r.Description})
	}
	work.result.InputHash = jsonHash(struct {
		Source, Mapping, Rules, Skill, Icons string
		Request                              Requirements
	}{computed.SourceDesignHash, jsonHash(computed), refs.rulesHash, refs.skillHash, refs.iconsHash, req})
	savedRows := map[string]profilemapping.Mapping{}
	for _, row := range saved.Mappings {
		key := row.Resource.Kind + ":" + row.Resource.ID
		if _, exists := savedRows[key]; exists {
			return nil, ErrInvalidInput
		}
		savedRows[key] = row
	}
	resources := map[string]classic.Resource{}
	for _, resource := range input.SourceDesign.Topology.Resources {
		resources[sourcedesign.ResourceKey(resource)] = resource
	}
	for _, row := range computed.Mappings {
		work.mappings[row.Resource.Kind+":"+row.Resource.ID] = row
	}
	for i, key := range req.Selected {
		if i > 0 && key == req.Selected[i-1] {
			work.issue("D8", "BLOCK", "Selection contains duplicate resources.")
			continue
		}
		r, exists := resources[key]
		if !exists || (r.Kind != "vm" && r.Kind != "hardware") {
			work.issue("D8", "BLOCK", "Selection must reference known compute resources.")
			continue
		}
		row := work.mappings[key]
		if row.Status() == "fallback" && !slices.Contains(work.result.Warnings, "Selected profile proposals include catalog fallbacks; review Profile Mapping before deployment.") {
			work.result.Warnings = append(work.result.Warnings, "Selected profile proposals include catalog fallbacks; review Profile Mapping before deployment.")
		}
		if !reflect.DeepEqual(savedRows[key], row) {
			return nil, ErrInvalidInput
		}
		if row.Status() == "unresolved" || row.Recommendation == nil {
			work.issue("D8", "NEEDS_INPUT", "Selected workloads need resolved profile mappings.")
		} else if row.Recommendation.ResolvedCategory == "bare_metal" || strings.Contains(row.Recommendation.Profile, "metal") {
			work.issue("D8", "BLOCK", "Physical target profiles are unsupported by this VSI design.")
		}
		work.selected = append(work.selected, r)
	}
	return work, nil
}

// resolvePublicWorkloads preserves explicit selections and bounds legacy ID extraction.
func resolvePublicWorkloads(ctx context.Context, req *Requirements, limit int) error {
	if len(req.PublicWorkloads) > limit {
		return ErrLimit
	}
	if req.PublicWorkloads != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, flow := range req.Ingress {
		for _, key := range flow.Workloads {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !seen[key] {
				if len(req.PublicWorkloads) >= limit {
					return ErrLimit
				}
				req.PublicWorkloads = append(req.PublicWorkloads, key)
				seen[key] = true
			}
		}
	}
	return nil
}

func canonicalRequirements(req *Requirements) {
	slices.Sort(req.PublicWorkloads)
	slices.Sort(req.Selected)
	slices.Sort(req.ClassicCIDRs)
	slices.Sort(req.OnPremCIDRs)
	for _, flows := range [][]Flow{req.Ingress, req.Egress} {
		for i := range flows {
			slices.Sort(flows[i].Workloads)
			slices.Sort(flows[i].CIDRs)
		}
		slices.SortFunc(flows, func(a, b Flow) int { return strings.Compare(jsonKey(a), jsonKey(b)) })
	}
	slices.SortFunc(req.InternalFlows, func(a, b InternalFlow) int { return strings.Compare(jsonKey(a), jsonKey(b)) })
}
func jsonKey(value any) string { data, _ := json.Marshal(value); return string(data) }
func severity(status string) int {
	switch status {
	case "BLOCK":
		return 3
	case "NEEDS_INPUT":
		return 2
	case "WARN":
		return 1
	}
	return 0
}
func (work *designWork) issue(id, status, message string) {
	for i := range work.result.Rules {
		rule := &work.result.Rules[i]
		if rule.ID == id && severity(status) > severity(rule.Status) {
			rule.Status, rule.Message = status, message
		}
	}
	if status != "WARN" && severity(status) > severity(work.result.Status) {
		work.result.Status = status
	}
}
