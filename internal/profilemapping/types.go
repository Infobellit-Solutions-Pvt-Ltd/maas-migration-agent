// Package profilemapping proposes compute profiles using local, versioned catalogs.
package profilemapping

import (
	"errors"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
)

// Safe error categories never include supplied data or dependency diagnostics.
var (
	ErrInvalidInput = errors.New("invalid profile mapping input")
	ErrLimit        = errors.New("profile mapping limit exceeded")
	ErrCatalog      = errors.New("profile mapping catalog unavailable")
	ErrGeneration   = errors.New("profile mapping generation failed")
)

// PolicyVersion identifies the adapter's interpretation of the catalog rules.
const PolicyVersion = "classic-profile-mapping-v4"

// AgentConfig requires positive bounds; construction performs no provider calls.
type AgentConfig struct {
	Timeout        time.Duration
	MaxResources   int
	MaxInputBytes  int
	MaxOutputBytes int
}

// WorkloadFacts supplies missing source attributes, never target overrides.
// ProcessorCount is physical sockets; discovered hardware CPU is physical cores.
// These operator-supplied facts require review and are included in InputHash.
type WorkloadFacts struct {
	ResourceKind   string `json:"resource_kind"`
	ResourceID     string `json:"resource_id"`
	ClassicProfile string `json:"classic_profile,omitempty"`
	Processor      string `json:"processor,omitempty"`
	ProcessorCount int    `json:"processor_count,omitempty"`
	Category       string `json:"category,omitempty"`
}

// Input binds a source snapshot to the caller's expected Classic account.
// AccountID is a scope assertion, not authentication or customer authorization.
type Input struct {
	AccountID    int64               `json:"account_id"`
	SourceDesign sourcedesign.Result `json:"source_design"`
	Facts        []WorkloadFacts     `json:"facts,omitempty"`
}

// Recommendation contains selected catalog fields, not live target availability.
// Catalog disk defaults are deliberately excluded: observed disks aren't boot IDs.
type Recommendation struct {
	CustomerNote               string `json:"customer_note,omitempty"`
	Profile                    string `json:"profile"`
	VCPUs                      int    `json:"vcpus"`
	RAMGB                      int    `json:"ram_gb"`
	MappingVersion             string `json:"mapping_version"`
	RequestedCategory          string `json:"requested_category"`
	ResolvedCategory           string `json:"resolved_category"`
	EstimatedCPUMark           *int   `json:"estimated_cpu_mark,omitempty"`
	RelativePerformancePercent *int   `json:"relative_performance_percent,omitempty"`
}

// Mapping keeps source observations separate from a proposed target profile.
type Mapping struct {
	ResourceKind         string          `json:"resource_kind"`
	ResourceID           string          `json:"resource_id"`
	SourceProcessor      string          `json:"source_processor,omitempty"`
	SourceProcessorCount *int            `json:"source_processor_count,omitempty"`
	SourceCPU            *int            `json:"source_cpu,omitempty"`
	SourceMemoryMB       *int            `json:"source_memory_mb,omitempty"`
	ObservedDisks        []classic.Disk  `json:"observed_disks"`
	Status               string          `json:"status"` // mapped, fallback, unresolved
	Recommendation       *Recommendation `json:"recommendation,omitempty"`
}

// Finding uses stable codes and allowlisted descriptions, without raw errors.
type Finding struct {
	Code        string `json:"code"`
	ResourceKey string `json:"resource_key,omitempty"`
	Message     string `json:"message"`
}

// Result is a proposal requiring review; it grants no infrastructure authorization.
// No timestamps or saved approval flags participate in its deterministic hashes.
type Result struct {
	PolicyVersion     string          `json:"policy_version"`
	AccountID         int64           `json:"account_id"`
	InputHash         string          `json:"input_hash"`
	SourceDesignHash  string          `json:"source_design_hash"`
	CatalogHash       string          `json:"catalog_hash"`
	Mappings          []Mapping       `json:"mappings"`
	ExcludedResources []string        `json:"excluded_resources"`
	Findings          []Finding       `json:"findings"`
	Facts             []WorkloadFacts `json:"supplemental_facts"`
	RequiresReview    bool            `json:"requires_review"`
}
