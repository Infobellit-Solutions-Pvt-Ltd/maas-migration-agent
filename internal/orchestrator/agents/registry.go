package agents

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/contract"
)

type agent struct {
	id, stage, profile string
	run                func(ctx context.Context, env contract.ExecutionEnvelope, access Access, planner TerraformPlanner) (contract.ResultEnvelope, error)
	access             Access
	planner            TerraformPlanner
}

func (a agent) AgentID() string     { return a.id }
func (a agent) Stage() string       { return a.stage }
func (a agent) ToolProfile() string { return a.profile }
func (a agent) Run(ctx context.Context, env contract.ExecutionEnvelope) (contract.ResultEnvelope, error) {
	if env.AllowedToolProfile != a.profile {
		return contract.ResultEnvelope{}, errors.New("execution envelope tool profile is not authorized")
	}
	if env.Stage != a.stage || env.AgentID != a.id {
		return contract.ResultEnvelope{}, errors.New("execution envelope agent does not match the stage")
	}
	if env.TenantID == "" || env.ProjectID == "" {
		return contract.ResultEnvelope{}, errors.New("execution envelope tenant or project is out of scope")
	}
	raw, err := json.Marshal(env)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	if containsSecret(raw) {
		return contract.ResultEnvelope{}, errors.New("execution envelope contains secret material")
	}
	return a.run(ctx, env, a.access, a.planner)
}

// Registry returns the five contract agents. Stages 1–4 remain fixtures until teammate merge.
// planner may be nil; Migration Execution then fails closed on Terraform plan.
func Registry(access Access, planner TerraformPlanner) map[string]contract.StageAgent {
	return map[string]contract.StageAgent{
		"DISCOVERY":           agent{id: "discovery-agent", stage: "DISCOVERY", profile: "discovery-readonly.v1", access: access, run: wrapNoPlanner(runDiscovery)},
		"SOURCE_DESIGN":       agent{id: "source-design-agent", stage: "SOURCE_DESIGN", profile: "design-readonly.v1", access: access, run: wrapNoPlanner(runSourceDesign)},
		"PROFILE_MAPPING":     agent{id: "profile-mapping-agent", stage: "PROFILE_MAPPING", profile: "design-readonly.v1", access: access, run: wrapNoPlanner(runProfileMapping)},
		"TARGET_DESIGN":       agent{id: "target-design-agent", stage: "TARGET_DESIGN", profile: "design-readonly.v1", access: access, run: wrapNoPlanner(runTargetDesign)},
		"MIGRATION_EXECUTION": agent{id: "migration-execution-agent", stage: "MIGRATION_EXECUTION", profile: "migration-prepare.v1", access: access, planner: planner, run: runMigrationExecution},
	}
}

func wrapNoPlanner(fn func(context.Context, contract.ExecutionEnvelope, Access) (contract.ResultEnvelope, error)) func(context.Context, contract.ExecutionEnvelope, Access, TerraformPlanner) (contract.ResultEnvelope, error) {
	return func(ctx context.Context, env contract.ExecutionEnvelope, access Access, _ TerraformPlanner) (contract.ResultEnvelope, error) {
		return fn(ctx, env, access)
	}
}

type artifact struct {
	ID      string
	Schema  string
	SHA256  string
	Payload map[string]any
	Raw     []byte
}

func loadInputs(ctx context.Context, env contract.ExecutionEnvelope, access Access) ([]artifact, map[string]any, error) {
	if access == nil {
		return nil, nil, errors.New("artifact access is required")
	}
	allowed := map[string]struct{}{}
	for _, id := range env.InputArtifactRefs {
		allowed[id] = struct{}{}
	}
	if env.ContextRef != "" {
		allowed[env.ContextRef] = struct{}{}
	}
	var arts []artifact
	for _, id := range env.InputArtifactRefs {
		if _, ok := allowed[id]; !ok {
			return nil, nil, errors.New("artifact is outside the execution envelope")
		}
		raw, schema, digest, err := access.ReadArtifact(ctx, env.TenantID, env.ProjectID, id)
		if err != nil {
			return nil, nil, err
		}
		if containsSecret(raw) {
			return nil, nil, errors.New("artifact contains secret material")
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, nil, err
		}
		arts = append(arts, artifact{ID: id, Schema: schema, SHA256: digest, Payload: payload, Raw: raw})
	}
	ctxPayload := map[string]any{}
	if env.ContextRef != "" {
		raw, _, _, err := access.ReadArtifact(ctx, env.TenantID, env.ProjectID, env.ContextRef)
		if err != nil {
			return nil, nil, err
		}
		if containsSecret(raw) {
			return nil, nil, errors.New("artifact contains secret material")
		}
		if err := json.Unmarshal(raw, &ctxPayload); err != nil {
			return nil, nil, err
		}
	}
	return arts, ctxPayload, nil
}

func findSchema(arts []artifact, schema string) (artifact, bool) {
	for _, a := range arts {
		if a.Schema == schema {
			return a, true
		}
	}
	return artifact{}, false
}

func selectedVMs(ctxPayload map[string]any, fallback map[string]any) []string {
	if ids := stringList(ctxPayload["source_vm_ids"]); len(ids) == 2 {
		return ids
	}
	if ids := stringList(fallback["source_vm_ids"]); len(ids) > 0 {
		return ids
	}
	return stringList(fallback["selected_vm_ids"])
}

func stringList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		if typed, ok := v.([]string); ok {
			return typed
		}
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func writeResult(ctx context.Context, env contract.ExecutionEnvelope, access Access, kind, schema string, payload map[string]any, summary string, started time.Time) (contract.ResultEnvelope, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	if containsSecret(raw) {
		return contract.ResultEnvelope{}, errors.New("secret material is not allowed in artifacts")
	}
	id, _, digest, err := access.WriteJSONArtifact(ctx, env.TenantID, env.ProjectID, env.ExecutionID, kind, schema, raw)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	return contract.ResultEnvelope{
		SchemaVersion: "agent-result.v1", ExecutionID: env.ExecutionID, AgentID: env.AgentID,
		Status: "COMPLETED", OutputSchema: schema, OutputArtifactRef: id, OutputSHA256: digest,
		Summary: summary, Warnings: json.RawMessage("[]"), Blockers: json.RawMessage("[]"),
		EscalationRefs: []string{}, EvidenceRefs: []string{}, StartedAt: started, CompletedAt: time.Now().UTC(),
	}, nil
}
