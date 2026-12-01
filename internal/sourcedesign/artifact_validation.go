package sourcedesign

import (
	"context"
	"encoding/hex"
	"encoding/xml"
	"io"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio/icons"
)

type artifactCell struct {
	parent, source, target, resource, view, vlan, relationship string
	vertex, edge                                               bool
}

type artifactPage struct {
	id, name      string
	cells         map[string]artifactCell
	models, roots int
}

type artifactCoverage struct {
	resources  map[string]classic.Resource
	views      map[string]bool
	firstViews map[string]string
	edges      map[string]bool
}

func validateArtifact(ctx context.Context, artifact Artifact, topology Topology) error {
	if artifact.XML == "" || artifact.SHA256 != hashBytes([]byte(artifact.XML)) || !validDigest(artifact.RulesSHA256) || artifact.RendererVersion == "" {
		return ErrInvalidArtifact
	}
	decoder := xml.NewDecoder(strings.NewReader(artifact.XML))
	parents := map[string]string{"mxfile": "", "diagram": "mxfile", "mxGraphModel": "diagram", "root": "mxGraphModel", "mxCell": "root", "mxGeometry": "mxCell"}
	stack := []string{}
	pages := []artifactPage{}
	var current *artifactPage
	files := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ErrInvalidArtifact
		}
		switch token := token.(type) {
		case xml.StartElement:
			name := token.Name.Local
			parent, exists := parents[name]
			if !exists || token.Name.Space != "" || (len(stack) == 0 && parent != "") || (len(stack) > 0 && stack[len(stack)-1] != parent) {
				return ErrInvalidArtifact
			}
			attrs := map[string]string{}
			for _, attr := range token.Attr {
				if _, duplicate := attrs[attr.Name.Local]; duplicate || attr.Name.Space != "" || attr.Name.Local == "link" || attr.Name.Local == "href" {
					return ErrInvalidArtifact
				}
				attrs[attr.Name.Local] = attr.Value
			}
			switch name {
			case "mxfile":
				files++
				if files != 1 || attrs["data-source-rules-sha256"] != artifact.RulesSHA256 || attrs["data-renderer-version"] != artifact.RendererVersion {
					return ErrInvalidArtifact
				}
			case "diagram":
				if len(pages) >= 2 {
					return ErrInvalidArtifact
				}
				pages = append(pages, artifactPage{id: attrs["id"], name: attrs["name"], cells: map[string]artifactCell{}})
				current = &pages[len(pages)-1]
			case "mxGraphModel":
				if current == nil {
					return ErrInvalidArtifact
				}
				current.models++
				if current.models != 1 {
					return ErrInvalidArtifact
				}
			case "root":
				if current == nil {
					return ErrInvalidArtifact
				}
				current.roots++
				if current.roots != 1 {
					return ErrInvalidArtifact
				}
			case "mxCell":
				if current == nil {
					return ErrInvalidArtifact
				}
				id := attrs["id"]
				if _, duplicate := current.cells[id]; id == "" || duplicate || !validCellStyle(attrs["style"]) {
					return ErrInvalidArtifact
				}
				current.cells[id] = artifactCell{parent: attrs["parent"], source: attrs["source"], target: attrs["target"], resource: attrs["data-resource-key"], view: attrs["data-view-key"], vlan: attrs["data-vlan-id"], relationship: attrs["data-relationship-kind"], vertex: attrs["vertex"] == "1", edge: attrs["edge"] == "1"}
			}
			stack = append(stack, name)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1] != token.Name.Local {
				return ErrInvalidArtifact
			}
			if token.Name.Local == "diagram" {
				current = nil
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if strings.TrimSpace(string(token)) != "" {
				return ErrInvalidArtifact
			}
		case xml.Directive:
			return ErrInvalidArtifact
		case xml.ProcInst:
			if token.Target != "xml" || files != 0 {
				return ErrInvalidArtifact
			}
		}
	}
	if len(stack) != 0 || files != 1 || len(pages) != 2 {
		return ErrInvalidArtifact
	}
	return validateArtifactPages(ctx, pages, topology)
}

func validateArtifactPages(ctx context.Context, pages []artifactPage, topology Topology) error {
	views, err := ResourceViews(ctx, topology)
	if err != nil {
		return err
	}
	coverage := artifactCoverage{resources: map[string]classic.Resource{}, views: map[string]bool{}, firstViews: map[string]string{}, edges: map[string]bool{}}
	for _, r := range topology.Resources {
		coverage.resources[ResourceKey(r)] = r
	}
	for _, view := range views {
		coverage.views[view.ResourceKey+"\x00"+view.Key] = false
		if _, exists := coverage.firstViews[view.ResourceKey]; !exists {
			coverage.firstViews[view.ResourceKey] = view.Key
		}
	}
	for _, edge := range topology.Relationships {
		coverage.edges[relationshipKey(edge)] = false
	}
	for i, p := range pages {
		id, name := "classic-source", "Classic Architecture"
		if i == 1 {
			id, name = "managed-services", "Managed Services"
		}
		if p.id != id || p.name != name || p.models != 1 || p.roots != 1 {
			return ErrInvalidArtifact
		}
		if err := validateArtifactCells(ctx, p, &coverage); err != nil {
			return err
		}
	}
	for _, seen := range coverage.views {
		if !seen {
			return ErrInvalidArtifact
		}
	}
	for _, seen := range coverage.edges {
		if !seen {
			return ErrInvalidArtifact
		}
	}
	return nil
}

func validateArtifactCells(ctx context.Context, p artifactPage, coverage *artifactCoverage) error {
	cells := p.cells
	root, rootExists := cells["0"]
	layer, layerExists := cells["1"]
	if !rootExists || !layerExists || root.parent != "" || layer.parent != "0" {
		return ErrInvalidArtifact
	}
	for id, c := range cells {
		if err := ctx.Err(); err != nil {
			return err
		}
		if id == "0" || id == "1" {
			if c.edge || c.vertex || c.resource != "" || c.view != "" || c.vlan != "" {
				return ErrInvalidArtifact
			}
			continue
		}
		if c.parent == "" || c.vertex == c.edge {
			return ErrInvalidArtifact
		}
		parent := c.parent
		for steps := 0; parent != ""; steps++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			node, exists := cells[parent]
			if !exists || steps >= len(cells) {
				return ErrInvalidArtifact
			}
			parent = node.parent
		}
		if c.resource != "" {
			r, exists := coverage.resources[c.resource]
			if !exists || !c.vertex {
				return ErrInvalidArtifact
			}
			managed := r.Kind == "managed_service"
			if managed != (p.id == "managed-services") {
				return ErrInvalidArtifact
			}
			key := c.resource + "\x00" + c.view
			seen, exists := coverage.views[key]
			if !exists || seen {
				return ErrInvalidArtifact
			}
			if strings.HasPrefix(c.view, "vlan:") && cells[c.parent].vlan != strings.TrimPrefix(c.view, "vlan:") {
				return ErrInvalidArtifact
			}
			coverage.views[key] = true
		} else if c.view != "" {
			return ErrInvalidArtifact
		}
		if c.vlan != "" {
			if _, exists := coverage.resources["vlan:"+c.vlan]; !exists || p.id != "classic-source" {
				return ErrInvalidArtifact
			}
			if c.resource != "" && c.resource != "vlan:"+c.vlan {
				return ErrInvalidArtifact
			}
		}
		if c.edge {
			source, sourceExists := cells[c.source]
			target, targetExists := cells[c.target]
			if !sourceExists || !targetExists || !source.vertex || !target.vertex || source.resource == "" || target.resource == "" {
				return ErrInvalidArtifact
			}
			if source.view != coverage.endpointView(source.resource, target.resource) || target.view != coverage.endpointView(target.resource, source.resource) {
				return ErrInvalidArtifact
			}
			key := relationshipKey(Relationship{From: source.resource, To: target.resource, Kind: c.relationship})
			seen, exists := coverage.edges[key]
			if !exists || seen {
				return ErrInvalidArtifact
			}
			coverage.edges[key] = true
		}
	}
	return nil
}

func (c *artifactCoverage) endpointView(resource, other string) string {
	if _, exists := c.views[resource+"\x00"+other]; exists {
		return other
	}
	return c.firstViews[resource]
}
func relationshipKey(edge Relationship) string {
	return edge.From + "\x00" + edge.To + "\x00" + edge.Kind
}

func validDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && strings.ToLower(value) == value
}

// Images must match reviewed local assets byte for byte. Other SVGs and remote
// URLs remain forbidden, including images supplied by an injected renderer.
func validCellStyle(style string) bool {
	lower := strings.ToLower(style)
	if strings.Contains(lower, "html=1") || strings.Contains(lower, "javascript:") {
		return false
	}
	for _, part := range strings.Split(style, ";") {
		if !strings.Contains(strings.ToLower(part), "image=") {
			continue
		}
		image, ok := strings.CutPrefix(part, "image=")
		if !ok || !icons.IsReviewed(image) {
			return false
		}
	}
	return true
}
