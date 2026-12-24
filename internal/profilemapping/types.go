// Package profilemapping proposes compute profiles using local, versioned catalogs.
package profilemapping

import (
	"errors"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
)

// Safe error categories never include supplied data or dependency diagnostics.
var (
	ErrInvalidInput = errors.New("invalid profile mapping input")
	ErrLimit        = errors.New("profile mapping limit exceeded")
	ErrCatalog      = errors.New("profile mapping catalog unavailable")
	ErrGeneration   = errors.New("profile mapping generation failed")
	ErrReadiness    = errors.New("readiness rules unavailable")
)

// PolicyVersion identifies the adapter's interpretation of the catalog rules.
const PolicyVersion = "classic-profile-mapping-v4"

const (
	IntentBalanced = "balanced"
	IntentCompute  = "compute"

	ReadinessReady         = "READY"
	ReadinessReadyWithWarn = "READY_WITH_WARNINGS"
	ReadinessNotReady      = "NOT_READY"
	CheckPASS              = "PASS"
	CheckWARN              = "WARN"
	CheckFAIL              = "FAIL"
)

// AgentConfig requires positive bounds; construction performs no provider calls.
type AgentConfig struct {
	Timeout        time.Duration
	MaxResources   int
	MaxInputBytes  int
	MaxOutputBytes int
}

// WorkloadFacts supplies missing source attributes, never target overrides.
type WorkloadFacts struct {
	ResourceKind   string `json:"resource_kind"`
	ResourceID     string `json:"resource_id"`
	ClassicProfile string `json:"classic_profile,omitempty"`
	Processor      string `json:"processor,omitempty"`
	ProcessorCount int    `json:"processor_count,omitempty"`
	Category       string `json:"category,omitempty"`
	BootDiskID     string `json:"boot_disk_id,omitempty"`
	BootMode       string `json:"boot_mode,omitempty"`
	GuestOS        string `json:"guest_os,omitempty"`
	Architecture   string `json:"architecture,omitempty"`
	SecureBoot     *bool  `json:"secure_boot,omitempty"`
}

// Input binds a source snapshot to the caller's expected Classic account.
type Input struct {
	AccountID     int64               `json:"account_id"`
	SourceDesign  sourcedesign.Result `json:"source_design"`
	Facts         []WorkloadFacts     `json:"facts,omitempty"`
	SelectedVMIDs []string            `json:"selected_vm_ids,omitempty"`
}

// ProfileOption is one intent-tagged VPC profile choice for a mapping.
type ProfileOption struct {
	Intent  string `json:"intent"`
	Profile string `json:"profile"`
	VCPUs   int    `json:"vcpus"`
	RAMGB   int    `json:"ram_gb"`
	Family  string `json:"family,omitempty"`
}

// MappingView carries source/target fields for Profile Mapping UI tabs.
type MappingView struct {
	SourceLabel       string `json:"source_label,omitempty"`
	SourceVCPUs       *int   `json:"source_vcpus,omitempty"`
	SourceRAMGB       *int   `json:"source_ram_gb,omitempty"`
	SourceNetworkMbps *int   `json:"source_network_mbps,omitempty"`
	SourceBootGB      *int   `json:"source_boot_gb,omitempty"`
	SourceSecondary   string `json:"source_secondary,omitempty"`
	TargetNetworkGbps *int   `json:"target_network_gbps,omitempty"`
	TargetBoot        string `json:"target_boot,omitempty"`
	TargetData        string `json:"target_data,omitempty"`
	PresetCaptured    bool   `json:"preset_captured"`
	MappingGuidance   string `json:"mapping_guidance,omitempty"`
}

// DiskFact is a compact observed disk for resource.source.
type DiskFact struct {
	ID         string   `json:"id,omitempty"`
	CapacityGB *float64 `json:"capacity_gb,omitempty"`
	Type       string   `json:"type,omitempty"`
	Model      string   `json:"model,omitempty"`
}

// ResourceSource holds discovered sizing attributes.
type ResourceSource struct {
	Processor      string     `json:"processor,omitempty"`
	ProcessorCount *int       `json:"processor_count,omitempty"`
	Cores          *int       `json:"cores,omitempty"`
	MemoryGB       *int       `json:"memory_gb,omitempty"`
	VCPUs          *int       `json:"vcpus,omitempty"`
	RAMGB          *int       `json:"ram_gb,omitempty"`
	BootDiskGB     *int       `json:"boot_disk_gb,omitempty"`
	Disks          []DiskFact `json:"disks,omitempty"`
}

// ResourceInfo is the compute (or skipped) resource identity.
type ResourceInfo struct {
	ID     string          `json:"id"`
	Kind   string          `json:"kind"`
	Name   string          `json:"name,omitempty"`
	Status string          `json:"status,omitempty"` // skipped rows only
	Reason string          `json:"reason,omitempty"`
	Source *ResourceSource `json:"source,omitempty"`
}

// MappingMeta describes catalog match vs proposal status.
type MappingMeta struct {
	SourceMatchStatus string `json:"source_match_status,omitempty"`
	MappingStatus     string `json:"mapping_status"`
	MappingVersion    string `json:"mapping_version,omitempty"`
	RequestedCategory string `json:"requested_category,omitempty"`
	ResolvedCategory  string `json:"resolved_category,omitempty"`
}

// TierRecommendation is one BM sizing tier (null when absent).
type TierRecommendation struct {
	Profile                    string `json:"profile"`
	VCPUs                      int    `json:"vcpus"`
	RAMGB                      int    `json:"ram_gb"`
	DeltaVCPU                  *int   `json:"delta_vcpu,omitempty"`
	DeltaRAMGB                 *int   `json:"delta_ram_gb,omitempty"`
	EstimatedCPUMark           *int   `json:"estimated_cpu_mark,omitempty"`
	RelativePerformancePercent *int   `json:"relative_performance_percent,omitempty"`
}

// BMRecommendations preserves all workbook tiers including JSON nulls.
type BMRecommendations struct {
	SignificantDownsize *TierRecommendation `json:"significant_downsize"`
	Downsize            *TierRecommendation `json:"downsize"`
	Equivalent          *TierRecommendation `json:"equivalent"`
	Upgrade             *TierRecommendation `json:"upgrade"`
	SignificantUpgrade  *TierRecommendation `json:"significant_upgrade"`
	BareMetal           *TierRecommendation `json:"bare_metal"`
}

// VSITargetBlock is the lite-style VSI target + classic presets.
type VSITargetBlock struct {
	Family          string   `json:"family,omitempty"`
	FlexProfile     string   `json:"flex_profile"`
	VCPUs           int      `json:"vcpus"`
	RAMGB           int      `json:"ram_gb"`
	BootVolumeGB    *int     `json:"boot_volume_gb,omitempty"`
	BootStorageType string   `json:"boot_storage_type,omitempty"`
	DataVolumeGB    *int     `json:"data_volume_gb,omitempty"`
	DataStorageType string   `json:"data_storage_type,omitempty"`
	NetworkGbps     *int     `json:"network_gbps,omitempty"`
	ClassicProfiles []string `json:"classic_profiles,omitempty"`
}

// Selection records intent and chosen profile for handoff/UI.
type Selection struct {
	DefaultIntent   string `json:"default_intent,omitempty"`
	SelectedIntent  string `json:"selected_intent,omitempty"`
	SelectedProfile string `json:"selected_profile,omitempty"`
}

// Guidance carries customer/internal notes.
type Guidance struct {
	CustomerNote string `json:"customer_note,omitempty"`
	InternalNote string `json:"internal_note,omitempty"`
}

// Recommendation is the selected tier/target (compat for Target Design).
type Recommendation struct {
	CustomerNote               string `json:"customer_note,omitempty"`
	Profile                    string `json:"profile"`
	VCPUs                      int    `json:"vcpus"`
	RAMGB                      int    `json:"ram_gb"`
	Family                     string `json:"family,omitempty"`
	MappingVersion             string `json:"mapping_version"`
	RequestedCategory          string `json:"requested_category"`
	ResolvedCategory           string `json:"resolved_category"`
	EstimatedCPUMark           *int   `json:"estimated_cpu_mark,omitempty"`
	RelativePerformancePercent *int   `json:"relative_performance_percent,omitempty"`
	NetworkGbps                *int   `json:"network_gbps,omitempty"`
	BootVolumeGB               *int   `json:"boot_volume_gb,omitempty"`
	BootStorageType            string `json:"boot_storage_type,omitempty"`
	DataVolumeGB               *int   `json:"data_volume_gb,omitempty"`
	DataStorageType            string `json:"data_storage_type,omitempty"`
}

// Mapping is one enriched compute proposal row.
type Mapping struct {
	Resource        ResourceInfo       `json:"resource"`
	Mapping         MappingMeta        `json:"mapping"`
	Recommendations *BMRecommendations `json:"recommendations,omitempty"`
	VSITarget       *VSITargetBlock    `json:"vsi_target,omitempty"`
	Selection       Selection          `json:"selection"`
	Options         []ProfileOption    `json:"options,omitempty"`
	Guidance        Guidance           `json:"guidance"`
	View            *MappingView       `json:"view,omitempty"`
	Recommendation  *Recommendation    `json:"recommendation,omitempty"` // selected profile (TD/compat)
}

// ResourceKind returns resource.kind.
func (m Mapping) ResourceKind() string { return m.Resource.Kind }

// ResourceID returns resource.id.
func (m Mapping) ResourceID() string { return m.Resource.ID }

// Status returns mapping.mapping_status (or resource.status for skipped-only rows).
func (m Mapping) Status() string {
	if m.Mapping.MappingStatus != "" {
		return m.Mapping.MappingStatus
	}
	return m.Resource.Status
}

// DefaultIntent returns selection.default_intent.
func (m Mapping) DefaultIntent() string { return m.Selection.DefaultIntent }

// SkippedResource is a non-compute or filtered inventory row.
type SkippedResource struct {
	Resource ResourceInfo `json:"resource"`
}

// CatalogRef is workbook provenance for one YAML catalog.
type CatalogRef struct {
	MappingVersion string `json:"mapping_version"`
	SourceSHA256   string `json:"source_sha256"`
}

// ReadinessCheck is one OS/DISK/BOOT/NETWORK assessment cell.
type ReadinessCheck struct {
	Category string `json:"category"`
	Status   string `json:"status"`
	Code     string `json:"code"`
}

// ReadinessAssessment is the pre-migration score for one VM.
type ReadinessAssessment struct {
	ResourceID   string           `json:"resource_id"`
	ResourceKind string           `json:"resource_kind,omitempty"`
	Score        int              `json:"score"`
	Status       string           `json:"status"`
	Checks       []ReadinessCheck `json:"checks"`
}

// Finding uses stable codes and allowlisted descriptions, without raw errors.
type Finding struct {
	Code        string `json:"code"`
	ResourceKey string `json:"resource_key,omitempty"`
	Message     string `json:"message"`
}

// Result is a proposal requiring review; it grants no infrastructure authorization.
type Result struct {
	PolicyVersion      string                `json:"policy_version"`
	AccountID          int64                 `json:"account_id"`
	InputHash          string                `json:"input_hash"`
	SourceDesignHash   string                `json:"source_design_hash"`
	CatalogHash        string                `json:"catalog_hash"`
	Catalogs           []CatalogRef          `json:"catalogs,omitempty"`
	ReadinessRulesHash string                `json:"readiness_rules_hash,omitempty"`
	Mappings           []Mapping             `json:"mappings"`
	Readiness          []ReadinessAssessment `json:"readiness,omitempty"`
	SkippedResources   []SkippedResource     `json:"skipped_resources"`
	ExcludedResources  []string              `json:"excluded_resources,omitempty"` // legacy keys; derived from skipped
	Findings           []Finding             `json:"findings"`
	Facts              []WorkloadFacts       `json:"supplemental_facts"`
	RequiresReview     bool                  `json:"requires_review"`
}
