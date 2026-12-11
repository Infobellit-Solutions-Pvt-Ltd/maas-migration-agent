package orchestrator

import (
	"context"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/toolgateway"
)

// WireDiscovery builds Gateway + Discovery StageAgent + Orchestrator for a store.
func WireDiscovery(s store.Store, deps toolgateway.DiscoveryDeps) (*Orchestrator, *toolgateway.Gateway, discovery.StageAgent) {
	orch, gw, disc, _, _, _ := WireOrchestration(s, deps, toolgateway.SourceDesignDeps{}, toolgateway.ProfileMappingDeps{}, toolgateway.TargetDesignDeps{})
	return orch, gw, disc
}

// WireOrchestration builds Gateway + Discovery + Source Design + Profile Mapping + Target Design agents + Orchestrator.
func WireOrchestration(s store.Store, discDeps toolgateway.DiscoveryDeps, sdDeps toolgateway.SourceDesignDeps, pmDeps toolgateway.ProfileMappingDeps, tdDeps toolgateway.TargetDesignDeps) (*Orchestrator, *toolgateway.Gateway, discovery.StageAgent, sourcedesign.StageAgent, profilemapping.StageAgent, targetdesign.StageAgent) {
	gw := toolgateway.New(s)
	toolgateway.RegisterPlatformTools(gw, s)
	toolgateway.RegisterDiscoveryTools(gw, discDeps)
	toolgateway.RegisterSourceDesignTools(gw, sdDeps)
	toolgateway.RegisterProfileMappingTools(gw, pmDeps)
	toolgateway.RegisterTargetDesignTools(gw, tdDeps)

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
	pmAgent := profilemapping.StageAgent{Gateway: profilemapping.GatewayInvoker{
		Invoke: invoke,
		Clear:  gw.ClearScratch,
	}}
	tdAgent := targetdesign.StageAgent{Gateway: targetdesign.GatewayInvoker{
		Invoke: invoke,
		Clear:  gw.ClearScratch,
	}}
	orch := &Orchestrator{Store: s, Agent: discAgent, SourceDesign: sdAgent, ProfileMapping: pmAgent, TargetDesign: tdAgent}
	return orch, gw, discAgent, sdAgent, pmAgent, tdAgent
}
