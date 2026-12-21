package real

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/contract"
	orchstore "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
)

// Deps bundles the toolgateway dependencies for Stages 1-4.
type Deps struct {
	Discovery      toolgateway.DiscoveryDeps
	SourceDesign   toolgateway.SourceDesignDeps
	ProfileMapping toolgateway.ProfileMappingDeps
	TargetDesign   toolgateway.TargetDesignDeps
}

// Registry constructs contract.StageAgent adapters for Stages 1-4 backed by
// the real agents and internal/toolgateway against the orchestrator store.
// Stage 5 (MIGRATION_EXECUTION) is owned by orchestrator.New and not included here.
func Registry(st *orchstore.Store, deps Deps) map[string]contract.StageAgent {
	return registryWithStore(newStoreBridge(st), deps)
}

func registryWithStore(s store.Store, deps Deps) map[string]contract.StageAgent {
	gw := toolgateway.New(s)
	toolgateway.RegisterPlatformTools(gw, s)
	toolgateway.RegisterDiscoveryTools(gw, deps.Discovery)
	toolgateway.RegisterSourceDesignTools(gw, deps.SourceDesign)
	toolgateway.RegisterProfileMappingTools(gw, deps.ProfileMapping)
	toolgateway.RegisterTargetDesignTools(gw, deps.TargetDesign)

	invoke := func(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error) {
		resp, err := gw.InvokeFromEnvelope(ctx, env, profile, name, args)
		if err != nil {
			return nil, err
		}
		return resp.Result, nil
	}

	disc := discovery.StageAgent{Gateway: discovery.GatewayInvoker{Invoke: invoke, Clear: gw.ClearScratch}}
	sd := sourcedesign.StageAgent{Gateway: sourcedesign.GatewayInvoker{Invoke: invoke, Clear: gw.ClearScratch}}
	pm := profilemapping.StageAgent{Gateway: profilemapping.GatewayInvoker{Invoke: invoke, Clear: gw.ClearScratch}}
	td := targetdesign.StageAgent{Gateway: targetdesign.GatewayInvoker{Invoke: invoke, Clear: gw.ClearScratch}}

	return map[string]contract.StageAgent{
		stageagent.StageDiscovery:      &stageAdapter{inner: disc, store: s},
		stageagent.StageSourceDesign:   &stageAdapter{inner: sd, store: s},
		stageagent.StageProfileMapping: &stageAdapter{inner: pm, store: s},
		stageagent.StageTargetDesign:   &stageAdapter{inner: td, store: s},
	}
}

type stageAdapter struct {
	inner stageagent.StageAgent
	store store.Store
}

func (a *stageAdapter) AgentID() string     { return a.inner.AgentID() }
func (a *stageAdapter) Stage() string       { return a.inner.Stage() }
func (a *stageAdapter) ToolProfile() string { return a.inner.ToolProfile() }

func (a *stageAdapter) Run(ctx context.Context, env contract.ExecutionEnvelope) (contract.ResultEnvelope, error) {
	if env.AllowedToolProfile != a.inner.ToolProfile() {
		return contract.ResultEnvelope{}, errors.New("execution envelope tool profile is not authorized")
	}
	if env.Stage != a.inner.Stage() || env.AgentID != a.inner.AgentID() {
		return contract.ResultEnvelope{}, errors.New("execution envelope agent does not match the stage")
	}
	if env.TenantID == "" || env.ProjectID == "" {
		return contract.ResultEnvelope{}, errors.New("execution envelope tenant or project is out of scope")
	}
	rawEnv, err := json.Marshal(env)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	if containsSecret(rawEnv) {
		return contract.ResultEnvelope{}, errors.New("execution envelope contains secret material")
	}

	sEnv, err := toStageEnvelope(ctx, a.store, env)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	res, err := a.inner.Run(ctx, sEnv)
	if err != nil {
		return contract.ResultEnvelope{}, err
	}
	return fromStageResult(res), nil
}

func toStageEnvelope(ctx context.Context, s store.Store, env contract.ExecutionEnvelope) (stageagent.ExecutionEnvelope, error) {
	var inputRef stageagent.ArtifactRef
	if len(env.InputArtifactRefs) > 0 && env.InputArtifactRefs[0] != "" {
		inputRef.ArtifactID = env.InputArtifactRefs[0]
		if s != nil {
			if art, err := s.GetArtifact(ctx, env.TenantID, inputRef.ArtifactID); err == nil {
				inputRef.Version = art.Version
				inputRef.SHA256 = art.SHA256
			}
		}
	}
	accountRef := ""
	if s != nil {
		if p, err := s.GetProject(ctx, env.TenantID, env.ProjectID); err == nil {
			accountRef = p.AccountRef
		}
	}
	trigger := env.Trigger
	if trigger == "" {
		trigger = stageagent.TriggerInitial
	}
	return stageagent.ExecutionEnvelope{
		ExecutionID:   env.ExecutionID,
		TenantID:      env.TenantID,
		ProjectID:     env.ProjectID,
		Stage:         env.Stage,
		AgentID:       env.AgentID,
		AttemptNo:     env.Attempt,
		Trigger:       trigger,
		ExecutionMode: env.ExecutionMode,
		FencingToken:  env.FencingToken,
		InputRef:      inputRef,
		Deadline:      env.Deadline,
		AccountRef:    accountRef,
	}, nil
}

func fromStageResult(res stageagent.ResultEnvelope) contract.ResultEnvelope {
	status := "COMPLETED"
	switch res.Outcome {
	case stageagent.OutcomeSucceeded:
		status = "COMPLETED"
	case stageagent.OutcomeBlocked:
		// When a real agent writes an output artifact with UNSUPPORTED blockers,
		// report COMPLETED so orchestrator validator routes it to BLOCKED_ESCALATION.
		if res.OutputArtifactRef != "" && hasUnsupportedBlocker(res.Blockers) {
			status = "COMPLETED"
		} else {
			status = "FAILED"
		}
	case stageagent.OutcomeNeedsInput, stageagent.OutcomeFailed:
		status = "FAILED"
	default:
		if res.Outcome != "" {
			status = "FAILED"
		}
	}
	warnings, _ := json.Marshal(res.Warnings)
	if len(res.Warnings) == 0 {
		warnings = json.RawMessage(`[]`)
	}
	blockers, _ := json.Marshal(res.Blockers)
	if len(res.Blockers) == 0 {
		blockers = json.RawMessage(`[]`)
	}
	return contract.ResultEnvelope{
		SchemaVersion:     "agent-result.v1",
		ExecutionID:       res.ExecutionID,
		AgentID:           res.AgentID,
		Status:            status,
		OutputSchema:      res.OutputSchema,
		OutputArtifactRef: res.OutputArtifactRef,
		OutputSHA256:      res.OutputSHA256,
		Summary:           res.Summary,
		Warnings:          warnings,
		Blockers:          blockers,
		EscalationRefs:    []string{},
		EvidenceRefs:      []string{},
		StartedAt:         res.StartedAt,
		CompletedAt:       res.CompletedAt,
	}
}

func hasUnsupportedBlocker(blockers []stageagent.Blocker) bool {
	for _, b := range blockers {
		if strings.EqualFold(b.Category, stageagent.CategoryUnsupported) {
			return true
		}
	}
	return false
}

func containsSecret(payload []byte) bool {
	lower := strings.ToLower(string(payload))
	for _, needle := range []string{
		"ibm_api_key", "ic_api_key", "softlayer_api_key", "bearer ",
		"authorization\":", "-----begin ", "password\":", "private_key",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}
