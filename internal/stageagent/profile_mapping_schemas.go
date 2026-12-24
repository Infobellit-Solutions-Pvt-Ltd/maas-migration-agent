package stageagent

// Profile Mapping schema / artifact kind constants.
const (
	SchemaProfileMappingInput  = "profile-mapping-input.v1"
	SchemaProfileMappingOutput = "profile-mapping-output.v1"

	KindProfileMappingInput  = "profile-mapping-input"
	KindProfileMappingOutput = "profile-mapping-output"

	TargetEnvironmentHyperV = "hyperv"
	TargetEnvironmentVPC    = "vpc"

	MigrationPathClassicToVPC   = "CLASSIC_TO_VPC"
	MigrationPathVMwareToHyperV = "VMWARE_TO_HYPERV"

	IntentPreserveFirmware = "preserve_firmware"
	IntentConvertToGen2    = "convert_to_gen2"
)

// ProfileMappingFact is an operator-supplied source fact (never a target override).
type ProfileMappingFact struct {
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

// ProfileIntentChoice records a preferred mapping intent for a VM.
type ProfileIntentChoice struct {
	ResourceID string `json:"resource_id"`
	Intent     string `json:"intent"` // balanced | compute
}

// ProfileMappingInput is profile-mapping-input.v1.
type ProfileMappingInput struct {
	SchemaVersion   string                `json:"schema_version"`
	SourceDesignRef ArtifactRef           `json:"source_design_ref"`
	AccountID       int64                 `json:"account_id"`
	SelectedVMIDs   []string              `json:"selected_vm_ids"`
	Facts           []ProfileMappingFact  `json:"facts,omitempty"`
	Choices         []ProfileIntentChoice `json:"choices,omitempty"`

	Platform          string       `json:"platform,omitempty"`
	TargetEnvironment string       `json:"target_environment,omitempty"`
	DiscoveryRef      *ArtifactRef `json:"discovery_ref,omitempty"`
}

// ProfileOptionDTO is one intent option on a mapping.
type ProfileOptionDTO struct {
	Intent  string `json:"intent"`
	Profile string `json:"profile"`
	VCPUs   int    `json:"vcpus"`
	RAMGB   int    `json:"ram_gb"`
	Family  string `json:"family,omitempty"`
}

// MappingViewDTO is UI card data for compute/network/storage tabs.
type MappingViewDTO struct {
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

// ProfileRecommendationDTO is the selected catalog recommendation.
type ProfileRecommendationDTO struct {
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

// DiskFactDTO is a compact observed disk.
type DiskFactDTO struct {
	ID         string   `json:"id,omitempty"`
	CapacityGB *float64 `json:"capacity_gb,omitempty"`
	Type       string   `json:"type,omitempty"`
	Model      string   `json:"model,omitempty"`
}

// ResourceSourceDTO holds discovered sizing attributes.
type ResourceSourceDTO struct {
	Processor      string        `json:"processor,omitempty"`
	ProcessorCount *int          `json:"processor_count,omitempty"`
	Cores          *int          `json:"cores,omitempty"`
	MemoryGB       *int          `json:"memory_gb,omitempty"`
	VCPUs          *int          `json:"vcpus,omitempty"`
	RAMGB          *int          `json:"ram_gb,omitempty"`
	BootDiskGB     *int          `json:"boot_disk_gb,omitempty"`
	Disks          []DiskFactDTO `json:"disks,omitempty"`
}

// ResourceInfoDTO is compute/skipped resource identity.
type ResourceInfoDTO struct {
	ID     string             `json:"id"`
	Kind   string             `json:"kind"`
	Name   string             `json:"name,omitempty"`
	Status string             `json:"status,omitempty"`
	Reason string             `json:"reason,omitempty"`
	Source *ResourceSourceDTO `json:"source,omitempty"`
}

// MappingMetaDTO describes catalog match vs proposal status.
type MappingMetaDTO struct {
	SourceMatchStatus string `json:"source_match_status,omitempty"`
	MappingStatus     string `json:"mapping_status"`
	MappingVersion    string `json:"mapping_version,omitempty"`
	RequestedCategory string `json:"requested_category,omitempty"`
	ResolvedCategory  string `json:"resolved_category,omitempty"`
}

// TierRecommendationDTO is one BM sizing tier.
type TierRecommendationDTO struct {
	Profile                    string `json:"profile"`
	VCPUs                      int    `json:"vcpus"`
	RAMGB                      int    `json:"ram_gb"`
	DeltaVCPU                  *int   `json:"delta_vcpu,omitempty"`
	DeltaRAMGB                 *int   `json:"delta_ram_gb,omitempty"`
	EstimatedCPUMark           *int   `json:"estimated_cpu_mark,omitempty"`
	RelativePerformancePercent *int   `json:"relative_performance_percent,omitempty"`
}

// BMRecommendationsDTO preserves all workbook tiers including JSON nulls.
type BMRecommendationsDTO struct {
	SignificantDownsize *TierRecommendationDTO `json:"significant_downsize"`
	Downsize            *TierRecommendationDTO `json:"downsize"`
	Equivalent          *TierRecommendationDTO `json:"equivalent"`
	Upgrade             *TierRecommendationDTO `json:"upgrade"`
	SignificantUpgrade  *TierRecommendationDTO `json:"significant_upgrade"`
	BareMetal           *TierRecommendationDTO `json:"bare_metal"`
}

// VSITargetDTO is lite-style VSI target + classic presets.
type VSITargetDTO struct {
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

// SelectionDTO records intent and chosen profile.
type SelectionDTO struct {
	DefaultIntent   string `json:"default_intent,omitempty"`
	SelectedIntent  string `json:"selected_intent,omitempty"`
	SelectedProfile string `json:"selected_profile,omitempty"`
}

// GuidanceDTO carries notes.
type GuidanceDTO struct {
	CustomerNote string `json:"customer_note,omitempty"`
	InternalNote string `json:"internal_note,omitempty"`
}

// ProfileMappingRow is one VM mapping in the stage output (nested enriched shape).
type ProfileMappingRow struct {
	Resource        ResourceInfoDTO           `json:"resource"`
	Mapping         MappingMetaDTO            `json:"mapping"`
	Recommendations *BMRecommendationsDTO     `json:"recommendations,omitempty"`
	VSITarget       *VSITargetDTO             `json:"vsi_target,omitempty"`
	Selection       SelectionDTO              `json:"selection"`
	Options         []ProfileOptionDTO        `json:"options,omitempty"`
	Guidance        GuidanceDTO               `json:"guidance"`
	View            *MappingViewDTO           `json:"view,omitempty"`
	Recommendation  *ProfileRecommendationDTO `json:"recommendation,omitempty"`
	HyperVTarget    *HyperVTargetDTO          `json:"hyperv_target,omitempty"`
	HyperVOptions   []HyperVOptionDTO         `json:"hyperv_options,omitempty"`
	Gaps            []HyperVGapDTO            `json:"gaps,omitempty"`
}

// HyperVDiskDTO is one source disk mapped onto a Hyper-V disk.
type HyperVDiskDTO struct {
	SourceDiskID     string   `json:"source_disk_id"`
	Label            string   `json:"label,omitempty"`
	Boot             bool     `json:"boot"`
	BootSource       string   `json:"boot_source,omitempty"` // evidence | operator
	CapacityGB       *float64 `json:"capacity_gb,omitempty"`
	SourceController string   `json:"source_controller,omitempty"`
	Controller       string   `json:"controller"`
	Format           string   `json:"format"`
	Provisioning     string   `json:"provisioning,omitempty"`
	Conversion       string   `json:"conversion,omitempty"`
	SourceDatastore  string   `json:"source_datastore,omitempty"`
}

// HyperVNICDTO is one source NIC mapped onto a Hyper-V adapter requirement.
type HyperVNICDTO struct {
	SourceNICID       string   `json:"source_nic_id"`
	Label             string   `json:"label,omitempty"`
	SourceAdapter     string   `json:"source_adapter,omitempty"`
	Adapter           string   `json:"adapter"`
	SourcePortGroup   string   `json:"source_port_group,omitempty"`
	VLANID            *int     `json:"vlan_id,omitempty"`
	Addresses         []string `json:"addresses,omitempty"`
	SwitchRequirement string   `json:"switch_requirement,omitempty"`
	Connected         bool     `json:"connected"`
}

// HyperVTargetDTO is the per-VM Hyper-V configuration profile.
type HyperVTargetDTO struct {
	ProfileID          string          `json:"profile_id"`
	Generation         int             `json:"generation"`
	Firmware           string          `json:"firmware,omitempty"`
	SecureBoot         bool            `json:"secure_boot"`
	SecureBootTemplate string          `json:"secure_boot_template,omitempty"`
	GuestFamily        string          `json:"guest_family,omitempty"`
	GuestOS            string          `json:"guest_os,omitempty"`
	VCPUs              int             `json:"vcpus,omitempty"`
	MemoryMiB          int             `json:"memory_mib,omitempty"`
	BootDiskID         string          `json:"boot_disk_id,omitempty"`
	BootDiskSource     string          `json:"boot_disk_source,omitempty"`
	Disks              []HyperVDiskDTO `json:"disks"`
	NICs               []HyperVNICDTO  `json:"nics"`
	Integration        string          `json:"integration_services,omitempty"`
	MigrationMethod    string          `json:"migration_method,omitempty"`
}

// HyperVOptionDTO is one Hyper-V configuration alternative.
type HyperVOptionDTO struct {
	Intent           string `json:"intent"`
	ProfileID        string `json:"profile_id"`
	Generation       int    `json:"generation"`
	Firmware         string `json:"firmware,omitempty"`
	RequiresDecision bool   `json:"requires_decision,omitempty"`
	Rationale        string `json:"rationale,omitempty"`
}

// HyperVGapDTO is a flagged compatibility gap for one VM.
type HyperVGapDTO struct {
	GapID        string `json:"gap_id"`
	ResourceID   string `json:"resource_id"`
	Category     string `json:"category"`
	Severity     string `json:"severity"` // blocker | warning
	Code         string `json:"code"`
	Message      string `json:"message"`
	Evidence     string `json:"evidence,omitempty"`
	Remediation  string `json:"remediation,omitempty"`
	ResolvableBy string `json:"resolvable_by,omitempty"`
	MissingInfo  bool   `json:"missing_info,omitempty"`
}

// HyperVGapSummary counts flagged gaps across the mapping.
type HyperVGapSummary struct {
	Blockers    int `json:"blockers"`
	Warnings    int `json:"warnings"`
	MissingInfo int `json:"missing_info"`
	NotReadyVMs int `json:"not_ready_vms"`
}

// ResourceID helper for consumers.
func (r ProfileMappingRow) ResourceID() string { return r.Resource.ID }

// ResourceKind helper for consumers.
func (r ProfileMappingRow) ResourceKind() string { return r.Resource.Kind }

// Status helper for consumers.
func (r ProfileMappingRow) Status() string {
	if r.Mapping.MappingStatus != "" {
		return r.Mapping.MappingStatus
	}
	return r.Resource.Status
}

// DefaultIntent helper for consumers.
func (r ProfileMappingRow) DefaultIntent() string { return r.Selection.DefaultIntent }

// SkippedResourceDTO is a non-compute inventory row.
type SkippedResourceDTO struct {
	Resource ResourceInfoDTO `json:"resource"`
}

// CatalogRefDTO is workbook provenance.
type CatalogRefDTO struct {
	MappingVersion string `json:"mapping_version"`
	SourceSHA256   string `json:"source_sha256"`
}

// ReadinessCheckDTO is one readiness category cell.
type ReadinessCheckDTO struct {
	Category string `json:"category"`
	Status   string `json:"status"`
	Code     string `json:"code"`
}

// ReadinessRowDTO is pre-migration readiness for one VM.
type ReadinessRowDTO struct {
	ResourceID   string              `json:"resource_id"`
	ResourceKind string              `json:"resource_kind,omitempty"`
	Score        int                 `json:"score"`
	Status       string              `json:"status"`
	Checks       []ReadinessCheckDTO `json:"checks"`
}

// ProfileMappingFinding is an allowlisted finding.
type ProfileMappingFinding struct {
	Code        string `json:"code"`
	ResourceKey string `json:"resource_key,omitempty"`
	Message     string `json:"message"`
}

// ProfileMappingOutput is profile-mapping-output.v1.
type ProfileMappingOutput struct {
	SchemaVersion      string                  `json:"schema_version"`
	PolicyVersion      string                  `json:"policy_version"`
	AccountID          int64                   `json:"account_id"`
	InputHash          string                  `json:"input_hash"`
	SourceDesignHash   string                  `json:"source_design_hash"`
	CatalogHash        string                  `json:"catalog_hash"`
	Catalogs           []CatalogRefDTO         `json:"catalogs,omitempty"`
	ReadinessRulesHash string                  `json:"readiness_rules_hash"`
	SelectedVMIDs      []string                `json:"selected_vm_ids"`
	Mappings           []ProfileMappingRow     `json:"mappings"`
	Readiness          []ReadinessRowDTO       `json:"readiness"`
	SkippedResources   []SkippedResourceDTO    `json:"skipped_resources"`
	ExcludedResources  []string                `json:"excluded_resources,omitempty"`
	Findings           []ProfileMappingFinding `json:"findings"`
	SupplementalFacts  []ProfileMappingFact    `json:"supplemental_facts"`
	RequiresReview     bool                    `json:"requires_review"`

	Platform          string            `json:"platform,omitempty"`
	TargetEnvironment string            `json:"target_environment,omitempty"`
	MigrationPath     string            `json:"migration_path,omitempty"`
	Gaps              []HyperVGapDTO    `json:"gaps,omitempty"`
	GapSummary        *HyperVGapSummary `json:"gap_summary,omitempty"`
	DependencyKeys    []string          `json:"dependency_keys,omitempty"`
}

// NewProfileMappingInput builds a system-owned input pinned to Source Design.
func NewProfileMappingInput(sourceRef ArtifactRef, accountID int64, selectedVMIDs []string) ProfileMappingInput {
	return ProfileMappingInput{
		SchemaVersion:   SchemaProfileMappingInput,
		SourceDesignRef: sourceRef,
		AccountID:       accountID,
		SelectedVMIDs:   append([]string(nil), selectedVMIDs...),
		Facts:           []ProfileMappingFact{},
		Choices:         []ProfileIntentChoice{},
	}
}
