package toolgateway

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

// TargetDesignDeps wires the offline target-design agent.
type TargetDesignDeps struct {
	NewAgent func(ctx context.Context, cfg targetdesign.AgentConfig) (*targetdesign.Agent, error)
	AppDir   string
}

// RegisterTargetDesignTools registers Target Design profile tools.
func RegisterTargetDesignTools(g *Gateway, deps TargetDesignDeps) {
	agents := []string{stageagent.AgentTargetDesign}
	ro := []string{stageagent.ProfileDesignReadonly}
	newAgent := deps.NewAgent
	if newAgent == nil {
		newAgent = targetdesign.NewAgent
	}
	appDir := deps.AppDir
	if appDir == "" {
		appDir = "."
	}

	g.Register(ToolSpec{
		Name: "targetdesign.map_ips", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 15 * time.Second, MaxOutputBytes: 4 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				SubnetCIDR  string                  `json:"subnet_cidr"`
				Selected    []classic.Resource      `json:"selected"`
				SelectedIDs []string                `json:"selected_ids"`
				Overrides   []targetdesign.IPOverride `json:"overrides"`
				Requirements *targetdesign.Requirements `json:"requirements"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			if args.Requirements != nil && len(args.Requirements.Subnets) > 0 {
				reqs := *args.Requirements
				if len(reqs.Selected) == 0 {
					reqs.Selected = args.SelectedIDs
				}
				if len(reqs.IPOverrides) == 0 {
					reqs.IPOverrides = args.Overrides
				}
				return targetdesign.MapIPsMultiSubnet(reqs, args.Selected), nil
			}
			return targetdesign.MapIPs(targetdesign.MapIPsArgs{
				SubnetCIDR: args.SubnetCIDR, Selected: args.Selected,
				SelectedIDs: args.SelectedIDs, Overrides: args.Overrides,
			}), nil
		},
	})

	g.Register(ToolSpec{
		Name: "targetdesign.convert_firewall_rules", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 30 * time.Second, MaxOutputBytes: 8 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Resources  []classic.Resource        `json:"resources"`
				Selected   []classic.Resource        `json:"selected"`
				IPMappings []targetdesign.IPMapping  `json:"ip_mappings"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			return targetdesign.ConvertFirewallRules(targetdesign.ConvertFirewallArgs{
				Resources: args.Resources, Selected: args.Selected, IPMappings: args.IPMappings,
			}), nil
		},
	})

	g.Register(ToolSpec{
		Name: "targetdesign.author_sg_policy", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 15 * time.Second, MaxOutputBytes: 8 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args targetdesign.AuthorSGPolicyArgs
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			return targetdesign.AuthorSGPolicy(args), nil
		},
	})

	g.Register(ToolSpec{
		Name: "targetdesign.author_acl_policy", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 15 * time.Second, MaxOutputBytes: 8 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Policy targetdesign.SecurityGroupPolicy `json:"policy"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			return map[string]any{"acl_rules": targetdesign.AuthorACLPolicy(targetdesign.AuthorACLPolicyArgs{Policy: args.Policy})}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "targetdesign.generate_options", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 90 * time.Second, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				SourceDesign              sourcedesign.Result                   `json:"source_design"`
				ProfileMapping            profilemapping.Result                 `json:"profile_mapping"`
				Requirements              targetdesign.Requirements             `json:"requirements"`
				DiscoveryInventory        *classic.Inventory                    `json:"discovery_inventory"`
				CommunicationRequirements []stageagent.CommunicationRequirement `json:"communication_requirements"`
				ProfileIntents            []stageagent.ProfileIntentChoice      `json:"profile_intents"`
				TrustProfileMapping       bool                                  `json:"trust_profile_mapping"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			agent, err := newAgent(ctx, targetdesign.AgentConfig{
				Timeout: 60 * time.Second, MaxResources: 5000, MaxInputBytes: 64 << 20, MaxOutputBytes: 32 << 20, AppDir: appDir,
			})
			if err != nil {
				return nil, err
			}
			return agent.Generate(ctx, targetdesign.Input{
				SourceDesign: args.SourceDesign, ProfileMapping: args.ProfileMapping,
				Requirements: args.Requirements, DiscoveryInventory: args.DiscoveryInventory,
				CommunicationRequirements: args.CommunicationRequirements, ProfileIntents: args.ProfileIntents,
				TrustProfileMapping: args.TrustProfileMapping,
			})
		},
	})
}
