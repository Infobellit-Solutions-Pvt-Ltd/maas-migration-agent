package orchestrator

import (
	"context"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
)

// WireDiscovery builds Gateway + Discovery StageAgent + Orchestrator for a store.
func WireDiscovery(s store.Store, deps toolgateway.DiscoveryDeps) (*Orchestrator, *toolgateway.Gateway, discovery.StageAgent) {
	gw := toolgateway.New(s)
	toolgateway.RegisterPlatformTools(gw, s)
	toolgateway.RegisterDiscoveryTools(gw, deps)
	agent := discovery.StageAgent{Gateway: discovery.GatewayInvoker{
		Invoke: func(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error) {
			resp, err := gw.InvokeFromEnvelope(ctx, env, profile, name, args)
			if err != nil {
				return nil, err
			}
			return resp.Result, nil
		},
		Clear: gw.ClearScratch,
	}}
	orch := &Orchestrator{Store: s, Agent: agent}
	return orch, gw, agent
}
