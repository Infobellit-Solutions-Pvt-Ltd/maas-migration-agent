package toolgateway

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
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
		Name: "profilemapping.map_profiles", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 60 * time.Second, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				AccountID     int64                 `json:"account_id"`
				SourceDesign  sourcedesign.Result   `json:"source_design"`
				Facts         []profilemapping.WorkloadFacts `json:"facts"`
				SelectedVMIDs []string              `json:"selected_vm_ids"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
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
			var args struct {
				Resources     []classic.Resource            `json:"resources"`
				Facts         []profilemapping.WorkloadFacts `json:"facts"`
				SelectedVMIDs []string                      `json:"selected_vm_ids"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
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
