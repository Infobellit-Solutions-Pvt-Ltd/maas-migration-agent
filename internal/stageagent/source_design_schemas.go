package stageagent

import (
	"encoding/json"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// Source Design schema / artifact kind constants (stage/agent/profile live in types.go).
const (
	SchemaSourceDesignInput   = "source-design-input.v1"
	SchemaSourceDesignOutput  = "source-design-output.v1"
	SchemaSourceDesignDiagram = "source-design-diagram"

	KindSourceDesignInput   = "source-design-input"
	KindSourceDesignOutput  = "source-design-output"
	KindSourceDesignDiagram = "source-design-diagram"

	OriginUSER = "USER"
)

// SourceDesignLimits are system-fixed generation limits.
type SourceDesignLimits struct {
	MaxResources   int `json:"max_resources"`
	MaxXMLBytes    int `json:"max_xml_bytes"`
	TimeoutSeconds int `json:"timeout_seconds"`
}

// OverlayRelation links an overlay component to an existing resource.
type OverlayRelation struct {
	Type   string `json:"type"`
	Target string `json:"target"`
}

// OverlayComponent is a user-added inventory component (copy only; never mutates Discovery).
type OverlayComponent struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Name       string            `json:"name"`
	Attributes map[string]any    `json:"attributes,omitempty"`
	Relations  []OverlayRelation `json:"relations,omitempty"`
	Reason     string            `json:"reason"`
}

// OverlayCorrection corrects an allowlisted field on a discovered resource.
type OverlayCorrection struct {
	ResourceKey    string   `json:"resource_key"`
	Field          string   `json:"field"`
	Value          any      `json:"value"`
	Reason         string   `json:"reason"`
	DependencyKeys []string `json:"dependency_keys,omitempty"`
}

// Overlay holds user additions and corrections for Source Design.
type Overlay struct {
	AddedComponents []OverlayComponent  `json:"added_components,omitempty"`
	Corrections     []OverlayCorrection `json:"corrections,omitempty"`
}

// SourceDesignInput is source-design-input.v1.
type SourceDesignInput struct {
	SchemaVersion string             `json:"schema_version"`
	DiscoveryRef  ArtifactRef        `json:"discovery_ref"`
	SelectedVMIDs []string           `json:"selected_vm_ids"`
	Limits        SourceDesignLimits `json:"limits"`
	AllowPartial  bool               `json:"allow_partial"`
	Overlay       Overlay            `json:"overlay"`
}

// OverlayApplied records one applied overlay mutation with before/after hashes.
type OverlayApplied struct {
	ResourceKey    string   `json:"resource_key"`
	Field          string   `json:"field,omitempty"`
	Kind           string   `json:"kind,omitempty"` // "component" or "correction"
	Origin         string   `json:"origin"`
	BeforeHash     string   `json:"before_hash,omitempty"`
	AfterHash      string   `json:"after_hash,omitempty"`
	Reason         string   `json:"reason"`
	DependencyKeys []string `json:"dependency_keys,omitempty"`
}

// SourceDesignTopology is the topology payload inside source-design-output.
type SourceDesignTopology struct {
	Review                 ReviewDTO          `json:"review"`
	Resources              []classic.Resource `json:"resources"`
	Categories             []classic.Category `json:"categories"`
	Relationships          []RelationshipDTO  `json:"relationships"`
	Findings               []FindingDTO       `json:"findings"`
	Highlighted            []string           `json:"highlighted,omitempty"`
	Platform               string             `json:"platform,omitempty"`
	VMwareEntities         json.RawMessage    `json:"vmware_entities,omitempty"`
	RelationshipValidation json.RawMessage    `json:"relationship_validation,omitempty"`
}

// RelationshipDTO is a topology membership edge.
type RelationshipDTO struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	Origin string `json:"origin,omitempty"`
}

// SourceDesignOutput is source-design-output.v1.
type SourceDesignOutput struct {
	SchemaVersion  string               `json:"schema_version"`
	Review         ReviewDTO            `json:"review"`
	InputHash      string               `json:"input_hash"`
	OverlayHash    string               `json:"overlay_hash,omitempty"`
	SelectedVMIDs  []string             `json:"selected_vm_ids"`
	Topology       SourceDesignTopology `json:"topology"`
	OverlayApplied []OverlayApplied     `json:"overlay_applied"`
	Findings       []FindingDTO         `json:"findings"`
	DiagramRef     *ArtifactRef         `json:"diagram_ref,omitempty"`
	DiagramSHA256  string               `json:"diagram_sha256,omitempty"`
	ArtifactHashes map[string]string    `json:"artifact_hashes,omitempty"`

	Platform        string   `json:"platform,omitempty"`
	SourceKind      string   `json:"source_kind,omitempty"`
	DependencyKeys  []string `json:"dependency_keys,omitempty"`
	DiagramCoverage []string `json:"diagram_coverage,omitempty"`
	DiagramXML      string   `json:"-"`
}

// DefaultSourceDesignLimits returns Phase-1 defaults.
func DefaultSourceDesignLimits() SourceDesignLimits {
	return SourceDesignLimits{MaxResources: 5000, MaxXMLBytes: 10 << 20, TimeoutSeconds: 30}
}

// NewSourceDesignInput builds a system-owned input pinned to a Discovery artifact.
func NewSourceDesignInput(discoveryRef ArtifactRef, selectedVMIDs []string) SourceDesignInput {
	return SourceDesignInput{
		SchemaVersion: SchemaSourceDesignInput,
		DiscoveryRef:  discoveryRef,
		SelectedVMIDs: append([]string(nil), selectedVMIDs...),
		Limits:        DefaultSourceDesignLimits(),
		AllowPartial:  false,
		Overlay:       Overlay{AddedComponents: []OverlayComponent{}, Corrections: []OverlayCorrection{}},
	}
}

// OverlayItemCount returns total overlay mutations.
func (o Overlay) OverlayItemCount() int {
	return len(o.AddedComponents) + len(o.Corrections)
}
