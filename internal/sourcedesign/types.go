// Package sourcedesign builds review-required source topology drafts from discovery facts.
package sourcedesign

import (
	"errors"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// Safe stage errors exclude input labels, framework errors and infrastructure details.
var (
	ErrInvalidInput    = errors.New("invalid source design input")
	ErrInvalidTopology = errors.New("invalid source topology")
	ErrInvalidArtifact = errors.New("invalid source design artifact")
	ErrLimit           = errors.New("source design limit exceeded")
	ErrGeneration      = errors.New("source design generation failed")
)

// Finding identifies an observed gap without claiming readiness or approval.
type Finding = evidence.Finding

// Relationship records membership, not a network route or traffic direction.
type Relationship struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Kind   string `json:"kind"`
	Origin string `json:"origin,omitempty"`
}

// OriginUSER marks overlay-supplied facts.
const OriginUSER = "USER"

// OverlayApplied records one applied overlay change.
type OverlayApplied struct {
	ResourceKey string `json:"resource_key"`
	Field       string `json:"field,omitempty"`
	BeforeHash  string `json:"before_hash,omitempty"`
	AfterHash   string `json:"after_hash,omitempty"`
	Reason      string `json:"reason"`
	Origin      string `json:"origin"`
	Action      string `json:"action"`
	Kind        string `json:"kind,omitempty"`
}

// Topology contains canonical observed resources and explicitly supported relationships.
type Topology struct {
	Review        evidence.Review    `json:"review"`
	Resources     []classic.Resource `json:"resources"`
	Categories    []classic.Category `json:"categories"`
	Relationships []Relationship     `json:"relationships"`
	Findings      []Finding          `json:"findings"`
	SelectedVMIDs []string           `json:"selected_vm_ids,omitempty"`
	Highlighted   []string           `json:"highlighted,omitempty"`
}

// Artifact identifies the exact generated XML, reviewed rules and renderer implementation.
type Artifact struct {
	XML             string `json:"xml"`
	SHA256          string `json:"sha256"`
	RulesSHA256     string `json:"rules_sha256"`
	RendererVersion string `json:"renderer_version"`
}

// Result is always a draft. It does not record or substitute for an approval.
type Result struct {
	Review         evidence.Review  `json:"review"`
	InputHash      string           `json:"input_hash"`
	OverlayHash    string           `json:"overlay_hash,omitempty"`
	SelectedVMIDs  []string         `json:"selected_vm_ids,omitempty"`
	Topology       Topology         `json:"topology"`
	OverlayApplied []OverlayApplied `json:"overlay_applied,omitempty"`
	Findings       []Finding        `json:"findings"`
	Artifact       Artifact         `json:"artifact"`
	RequiresReview bool             `json:"requires_review"`
}

// ResourceKey identifies a resource within its category without coercing its ID.
func ResourceKey(resource classic.Resource) string { return resource.Kind + ":" + resource.ID }
