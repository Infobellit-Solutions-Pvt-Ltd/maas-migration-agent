package toolgateway

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// SourceDesignDeps wires topology builder and diagram renderer.
type SourceDesignDeps struct {
	Builder  sourcedesign.Builder
	Renderer sourcedesign.Renderer
}

// RegisterSourceDesignTools registers Source Design profile tools.
func RegisterSourceDesignTools(g *Gateway, deps SourceDesignDeps) {
	agents := []string{stageagent.AgentSourceDesign}
	ro := []string{stageagent.ProfileDesignReadonly}
	if deps.Builder == nil {
		deps.Builder = sourcedesign.NewBuilder()
	}
	if deps.Renderer == nil {
		deps.Renderer = drawio.NewRenderer()
	}

	g.Register(ToolSpec{
		Name: "sourcedesign.apply_overlay", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 30 * time.Second, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Inventory     classic.Inventory   `json:"inventory"`
				Overlay       stageagent.Overlay  `json:"overlay"`
				SelectedVMIDs []string            `json:"selected_vm_ids"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			res, err := sourcedesign.ApplyOverlay(ctx, args.Inventory, args.Overlay, args.SelectedVMIDs)
			if err != nil {
				return nil, err
			}
			return map[string]any{
				"inventory":       res.Inventory,
				"overlay_applied": res.OverlayApplied,
				"overlay_hash":    res.OverlayHash,
				"blockers":        res.Blockers,
				"findings":        res.Findings,
			}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "sourcedesign.build_topology", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 30 * time.Second, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Inventory     classic.Inventory `json:"inventory"`
				SelectedVMIDs []string          `json:"selected_vm_ids"`
				ExtraFindings []sourcedesign.Finding `json:"extra_findings"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			topology, err := deps.Builder.Build(ctx, args.Inventory)
			if err != nil {
				return nil, err
			}
			topology.SelectedVMIDs = append([]string(nil), args.SelectedVMIDs...)
			topology.Highlighted = sourcedesign.HighlightKeys(args.Inventory, args.SelectedVMIDs)
			if len(args.ExtraFindings) > 0 {
				topology.Findings = append(topology.Findings, args.ExtraFindings...)
			}
			return topology, nil
		},
	})

	g.Register(ToolSpec{
		Name: "sourcedesign.render_diagram", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 30 * time.Second, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Topology     sourcedesign.Topology `json:"topology"`
				MaxXMLBytes  int                   `json:"max_xml_bytes"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			diagramTopo, err := sourcedesign.TopologyForDiagram(ctx, args.Topology)
			if err != nil {
				return nil, err
			}
			art, err := deps.Renderer.Render(ctx, diagramTopo)
			if err != nil {
				return nil, err
			}
			if args.MaxXMLBytes > 0 && len(art.XML) > args.MaxXMLBytes {
				return nil, sourcedesign.ErrLimit
			}
			return art, nil
		},
	})
}
