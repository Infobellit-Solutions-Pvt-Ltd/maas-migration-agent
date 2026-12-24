package toolgateway

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventory"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
	sdvmware "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/vmware"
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
				Inventory     classic.Inventory             `json:"inventory"`
				Overlay       stageagent.Overlay            `json:"overlay"`
				SelectedVMIDs []string                      `json:"selected_vm_ids"`
				Platform      string                        `json:"platform"`
				Canonical     *inventory.CanonicalInventory `json:"canonical_inventory"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			if args.Platform == sdvmware.Platform || args.Canonical != nil {
				if args.Canonical == nil {
					return nil, ErrInvalidArgs
				}
				res := sdvmware.ApplyOverlay(*args.Canonical, args.Overlay)
				return map[string]any{
					"inventory":       res.Inventory,
					"overlay_applied": res.OverlayApplied,
					"overlay_hash":    res.OverlayHash,
					"blockers":        res.Blockers,
					"findings":        res.Findings,
					"dependency_keys": res.DependencyKeys,
					"platform":        sdvmware.Platform,
				}, nil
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
				Inventory      classic.Inventory             `json:"inventory"`
				SelectedVMIDs  []string                      `json:"selected_vm_ids"`
				ExtraFindings  []sourcedesign.Finding        `json:"extra_findings"`
				Platform       string                        `json:"platform"`
				Canonical      *inventory.CanonicalInventory `json:"canonical_inventory"`
				VMwareFindings []sdvmware.Finding            `json:"vmware_findings"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			if args.Platform == sdvmware.Platform || args.Canonical != nil {
				if args.Canonical == nil {
					return nil, ErrInvalidArgs
				}
				return sdvmware.BuildTopology(*args.Canonical, args.SelectedVMIDs, args.VMwareFindings), nil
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
			var probe struct {
				Platform string `json:"platform"`
				Profile  string `json:"profile"`
				Topology struct {
					Platform string `json:"platform"`
				} `json:"topology"`
			}
			_ = json.Unmarshal(req.Arguments, &probe)
			if probe.Platform == sdvmware.Platform || probe.Profile == sdvmware.Platform || probe.Topology.Platform == sdvmware.Platform {
				var args struct {
					Topology    sdvmware.Topology `json:"topology"`
					MaxXMLBytes int               `json:"max_xml_bytes"`
				}
				if json.Unmarshal(req.Arguments, &args) != nil {
					return nil, ErrInvalidArgs
				}
				text, sha, rules, version, err := drawio.RenderVMware(ctx, args.Topology)
				if err != nil {
					return nil, err
				}
				if args.MaxXMLBytes > 0 && len(text) > args.MaxXMLBytes {
					return nil, sourcedesign.ErrLimit
				}
				return sourcedesign.Artifact{XML: text, SHA256: sha, RulesSHA256: rules, RendererVersion: version}, nil
			}
			var args struct {
				Topology    sourcedesign.Topology `json:"topology"`
				MaxXMLBytes int                   `json:"max_xml_bytes"`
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

	g.Register(ToolSpec{
		Name: "sourcedesign.validate_relationships", SideEffect: SideEffectReadOnly,
		Profiles: ro, Agents: agents, MaxRuntime: 30 * time.Second, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Platform string            `json:"platform"`
				Topology sdvmware.Topology `json:"topology"`
			}
			if json.Unmarshal(req.Arguments, &args) != nil {
				return nil, ErrInvalidArgs
			}
			if args.Platform != "" && args.Platform != sdvmware.Platform {
				return nil, ErrInvalidArgs
			}
			return sdvmware.ValidateRelationships(args.Topology), nil
		},
	})
}
