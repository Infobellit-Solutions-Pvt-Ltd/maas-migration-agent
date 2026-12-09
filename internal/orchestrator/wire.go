package orchestrator

import (
	"context"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
)

// WireDiscovery builds Gateway + Discovery StageAgent + Orchestrator for a store.
// Prefer WireOrchestration when Source Design is also required.
func WireDiscovery(s store.Store, deps toolgateway.DiscoveryDeps) (*Orchestrator, *toolgateway.Gateway, discovery.StageAgent) {
	orch, gw, disc, _ := WireOrchestration(s, deps, toolgateway.SourceDesignDeps{})
	return orch, gw, disc
}

// WireOrchestration builds Gateway + Discovery + Source Design agents + Orchestrator.
func WireOrchestration(s store.Store, discDeps toolgateway.DiscoveryDeps, sdDeps toolgateway.SourceDesignDeps) (*Orchestrator, *toolgateway.Gateway, discovery.StageAgent, sourcedesign.StageAgent) {
	gw := toolgateway.New(s)
	toolgateway.RegisterPlatformTools(gw, s)
	toolgateway.RegisterDiscoveryTools(gw, discDeps)
	toolgateway.RegisterSourceDesignTools(gw, sdDeps)

	invoke := func(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (any, error) {
		resp, err := gw.InvokeFromEnvelope(ctx, env, profile, name, args)
		if err != nil {
			return nil, err
		}
		return resp.Result, nil
	}

	discAgent := discovery.StageAgent{Gateway: discovery.GatewayInvoker{
		Invoke: invoke,
		Clear:  gw.ClearScratch,
	}}
	sdAgent := sourcedesign.StageAgent{Gateway: sourcedesign.GatewayInvoker{
		Invoke: invoke,
		Clear:  gw.ClearScratch,
	}}
	orch := &Orchestrator{Store: s, Agent: discAgent, SourceDesign: sdAgent}
	return orch, gw, discAgent, sdAgent
}
