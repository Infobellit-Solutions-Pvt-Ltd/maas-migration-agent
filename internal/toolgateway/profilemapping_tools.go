package toolgateway

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping/hyperv"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	sdvmware "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/vmware"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// ProfileMappingDeps wires the offline profile-mapping agent.
type ProfileMappingDeps struct {
	NewAgent func(ctx context.Context, cfg profilemapping.AgentConfig) (*profilemapping.Agent, error)
}

// RegisterProfileMappingTools registers Profile Mapping profile tools.
func RegisterProfileMappingTools(g *Gateway, deps ProfileMappingDeps) {
	agents := []string{stageagent.AgentProfileMapping}
	ro := []string{stageagent.ProfileDesignReadonly}
	newAgent := deps.NewAgent
	if newAgent == nil {
		newAgent = profilemapping.NewAgent
	}

	g.Register(ToolSpec{
		Name: "profilemapping.load_catalog", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 15 * time.Second, MaxOutputBytes: 8 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Platform string `json:"platform"`
			}
			if len(req.Arguments) > 0 && json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			if args.Platform != stageagent.PlatformVMware {
				return nil, ErrInvalidArgs
			}
			return hyperv.Load()
		},
	})

	g.Register(ToolSpec{
		Name: "profilemapping.map_profiles", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 60 * time.Second, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			if platform := profileMappingPlatform(req.Arguments); platform == stageagent.PlatformVMware {
				return assessHyperV(req.Arguments)
			} else if platform != "" && platform != stageagent.PlatformClassic {
				return nil, ErrInvalidArgs
			}
			var args struct {
				AccountID     int64                          `json:"account_id"`
				SourceDesign  sourcedesign.Result            `json:"source_design"`
				Facts         []profilemapping.WorkloadFacts `json:"facts"`
				SelectedVMIDs []string                       `json:"selected_vm_ids"`
				Entities      json.RawMessage                `json:"entities"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			if len(args.Entities) > 0 && string(args.Entities) != "null" {
				return nil, ErrInvalidArgs
			}
			agent, err := newAgent(ctx, profilemapping.AgentConfig{
				Timeout: 45 * time.Second, MaxResources: 5000, MaxInputBytes: 64 << 20, MaxOutputBytes: 10 << 20,
			})
			if err != nil {
				return nil, err
			}
			result, err := agent.Generate(ctx, profilemapping.Input{
				AccountID: args.AccountID, SourceDesign: args.SourceDesign,
				Facts: args.Facts, SelectedVMIDs: args.SelectedVMIDs,
			})
			if err != nil {
				return nil, err
			}
			return result, nil
		},
	})

	g.Register(ToolSpec{
		Name: "profilemapping.score_readiness", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 30 * time.Second, MaxOutputBytes: 16 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			if platform := profileMappingPlatform(req.Arguments); platform == stageagent.PlatformVMware {
				return assessHyperV(req.Arguments)
			} else if platform != "" && platform != stageagent.PlatformClassic {
				return nil, ErrInvalidArgs
			}
			var args struct {
				Resources     []classic.Resource             `json:"resources"`
				Facts         []profilemapping.WorkloadFacts `json:"facts"`
				SelectedVMIDs []string                       `json:"selected_vm_ids"`
				Entities      json.RawMessage                `json:"entities"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			if len(args.Entities) > 0 && string(args.Entities) != "null" {
				return nil, ErrInvalidArgs
			}
			assessments, hash, err := profilemapping.ScoreReadiness(args.Resources, args.Facts, args.SelectedVMIDs)
			if err != nil {
				return nil, err
			}
			return map[string]any{"readiness": assessments, "readiness_rules_hash": hash}, nil
		},
	})
}

func profileMappingPlatform(raw json.RawMessage) string {
	var args struct {
		Platform string `json:"platform"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return ""
	}
	return args.Platform
}

func assessHyperV(raw json.RawMessage) (any, error) {
	var args struct {
		Platform      string            `json:"platform"`
		Entities      []sdvmware.Entity `json:"entities"`
		Facts         []hyperv.Fact     `json:"facts"`
		Choices       []hyperv.Choice   `json:"choices"`
		SelectedVMIDs []string          `json:"selected_vm_ids"`
		SourceDesign  json.RawMessage   `json:"source_design"`
		Resources     json.RawMessage   `json:"resources"`
	}
	if json.Unmarshal(raw, &args) != nil {
		return nil, ErrInvalidArgs
	}
	if (len(args.SourceDesign) > 0 && string(args.SourceDesign) != "null") || (len(args.Resources) > 0 && string(args.Resources) != "null") {
		return nil, ErrInvalidArgs
	}
	if args.Entities == nil {
		return nil, ErrInvalidArgs
	}
	return hyperv.Assess(hyperv.Input{
		Entities: args.Entities, Facts: args.Facts, Choices: args.Choices, SelectedVMIDs: args.SelectedVMIDs,
	})
}
