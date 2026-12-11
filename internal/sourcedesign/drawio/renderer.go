// Package drawio renders canonical observed topology as deterministic Draw.io XML.
package drawio

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/xml"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
)

//go:embed rules/renderer-policy.md
var rules string

const rendererVersion = "source-design-drawio-v11"

// Renderer has no mutable state or runtime configuration/file lookup.
type Renderer struct{}

// NewRenderer constructs the local renderer with its fixed embedded policy.
func NewRenderer() *Renderer { return &Renderer{} }

type document struct {
	XMLName xml.Name `xml:"mxfile"`
	Rules   string   `xml:"data-source-rules-sha256,attr"`
	Version string   `xml:"data-renderer-version,attr"`
	Pages   []page   `xml:"diagram"`
}

type page struct {
	ID    string `xml:"id,attr"`
	Name  string `xml:"name,attr"`
	Graph graph  `xml:"mxGraphModel"`
}

type graph struct {
	Width  int    `xml:"pageWidth,attr"`
	Height int    `xml:"pageHeight,attr"`
	Cells  []cell `xml:"root>mxCell"`
}

type cell struct {
	ID           string    `xml:"id,attr"`
	Parent       string    `xml:"parent,attr,omitempty"`
	Value        string    `xml:"value,attr,omitempty"`
	Style        string    `xml:"style,attr,omitempty"`
	Vertex       string    `xml:"vertex,attr,omitempty"`
	Edge         string    `xml:"edge,attr,omitempty"`
	Source       string    `xml:"source,attr,omitempty"`
	Target       string    `xml:"target,attr,omitempty"`
	ResourceKey  string    `xml:"data-resource-key,attr,omitempty"`
	ViewKey      string    `xml:"data-view-key,attr,omitempty"`
	VLANID       string    `xml:"data-vlan-id,attr,omitempty"`
	Relationship string    `xml:"data-relationship-kind,attr,omitempty"`
	Geometry     *geometry `xml:"mxGeometry,omitempty"`
}

type geometry struct {
	X        int    `xml:"x,attr,omitempty"`
	Y        int    `xml:"y,attr,omitempty"`
	Width    int    `xml:"width,attr,omitempty"`
	Height   int    `xml:"height,attr,omitempty"`
	Relative string `xml:"relative,attr,omitempty"`
	As       string `xml:"as,attr"`
}

// Render never mutates topology or makes a model/network request.
// The source-design agent validates the final artifact and enforces its size limit.
func (*Renderer) Render(ctx context.Context, topology sourcedesign.Topology) (sourcedesign.Artifact, error) {
	if err := sourcedesign.ValidateTopology(ctx, topology); err != nil {
		return sourcedesign.Artifact{}, err
	}
	pages, err := layout(ctx, topology)
	if err != nil {
		return sourcedesign.Artifact{}, err
	}
	rulesHash := digest(rules)
	doc := document{Rules: rulesHash, Version: rendererVersion, Pages: pages}
	var output strings.Builder
	output.WriteString(xml.Header)
	encoder := xml.NewEncoder(contextWriter{ctx: ctx, output: &output})
	if err := encoder.Encode(doc); err != nil {
		if ctx.Err() != nil {
			return sourcedesign.Artifact{}, ctx.Err()
		}
		return sourcedesign.Artifact{}, sourcedesign.ErrGeneration
	}
	if err := ctx.Err(); err != nil {
		return sourcedesign.Artifact{}, err
	}
	text := output.String()
	return sourcedesign.Artifact{XML: text, SHA256: digest(text), RulesSHA256: rulesHash, RendererVersion: rendererVersion}, nil
}

type contextWriter struct {
	ctx    context.Context
	output *strings.Builder
}

func (w contextWriter) Write(data []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.output.Write(data)
}

func digest(text string) string {
	hash := sha256.Sum256([]byte(text))
	return hex.EncodeToString(hash[:])
}

func cellID(kind, key string) string { return kind + "-" + digest(kind+"\x00"+key) }
