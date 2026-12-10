package profilemapping

import (
	"embed"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"sigs.k8s.io/yaml"
)

//go:embed testdata/*.yml
var mappingFiles embed.FS

// Catalogs may be injected by the agent (LoadCatalogYAML) or fall back to
// testdata snapshots for standalone library tests.

var (
	catalogMu       sync.RWMutex
	injectedBM      []byte
	injectedVSI     []byte
	useInjected     bool
	loadedCatalog   *mappingCatalog
	loadCatalogErr  error
	catalogLoaded   bool
)

// LoadCatalogYAML installs agent-owned BM/VSI YAML as the active catalog.
func LoadCatalogYAML(bmYAML, vsiYAML []byte) error {
	c, err := parseCatalogYAML(bmYAML, vsiYAML)
	if err != nil {
		return err
	}
	catalogMu.Lock()
	defer catalogMu.Unlock()
	injectedBM = append([]byte(nil), bmYAML...)
	injectedVSI = append([]byte(nil), vsiYAML...)
	useInjected = true
	loadedCatalog = c
	loadCatalogErr = nil
	catalogLoaded = true
	return nil
}

// CatalogEntry is one YAML workbook provenance row.
type CatalogEntry struct {
	MappingVersion string `json:"mapping_version"`
	SourceSHA256   string `json:"source_sha256"`
}

// CatalogEntries returns BM then VSI provenance from the active catalog.
func CatalogEntries() ([]CatalogEntry, error) {
	c, err := catalog()
	if err != nil {
		return nil, err
	}
	return []CatalogEntry{
		{MappingVersion: c.BareMetal.Metadata.MappingVersion, SourceSHA256: c.BareMetal.Metadata.SourceSHA256},
		{MappingVersion: c.VSI.Metadata.MappingVersion, SourceSHA256: c.VSI.Metadata.SourceSHA256},
	}, nil
}

type catalogMetadata struct {
	SchemaVersion  int    `json:"schema_version"`
	MappingVersion string `json:"mapping_version"`
	SourceFile     string `json:"source_file"`
	SourceSHA256   string `json:"source_sha256"`
	Worksheet      string `json:"worksheet"`
	SourceRowCount int    `json:"source_row_count"`
	Importer       string `json:"importer_version"`
}

type profileRecommendation struct {
	Profile                    string `json:"profile"`
	DeltaVCPU                  *int   `json:"delta_vcpu"`
	DeltaRAMGB                 *int   `json:"delta_ram_gb"`
	EstimatedCPUMark           *int   `json:"estimated_cpu_mark"`
	RelativePerformancePercent *int   `json:"relative_performance_percent"`
}

type bareMetalSource struct {
	Processor         string  `json:"processor"`
	CoresPerProcessor int     `json:"cores_per_processor"`
	ProcessorCount    int     `json:"processor_count"`
	TotalCores        int     `json:"total_cores"`
	AllCoreTurboGHz   *string `json:"all_core_turbo_ghz"`
	CPUMark           *int    `json:"cpu_mark"`
	RAMGB             int     `json:"ram_gb"`
	ServerCount       int     `json:"server_count"`
	ExternalCount     int     `json:"external_count"`
	InternalCount     int     `json:"internal_count"`
}

type bareMetalRecommendations struct {
	Equivalent          *profileRecommendation `json:"equivalent"`
	SignificantDownsize *profileRecommendation `json:"significant_downsize"`
	Downsize            *profileRecommendation `json:"downsize"`
	Upgrade             *profileRecommendation `json:"upgrade"`
	SignificantUpgrade  *profileRecommendation `json:"significant_upgrade"`
	BareMetal           *profileRecommendation `json:"bare_metal"`
}

func (r bareMetalRecommendations) get(category string) *profileRecommendation {
	switch category {
	case "significant_downsize":
		return r.SignificantDownsize
	case "downsize":
		return r.Downsize
	case "equivalent":
		return r.Equivalent
	case "upgrade":
		return r.Upgrade
	case "significant_upgrade":
		return r.SignificantUpgrade
	case "bare_metal":
		return r.BareMetal
	default:
		return nil
	}
}

type bareMetalMapping struct {
	WorksheetRow    int                      `json:"worksheet_row"`
	Source          bareMetalSource          `json:"source"`
	Recommendations bareMetalRecommendations `json:"recommendations"`
	CustomerNote    *string                  `json:"customer_note"`
	InternalNote    *string                  `json:"internal_note"`
}

type bareMetalCatalog struct {
	Metadata   catalogMetadata    `json:"metadata"`
	Categories []string           `json:"categories"`
	Mappings   []bareMetalMapping `json:"mappings"`
}

type vsiSource struct {
	Family           string  `json:"family"`
	ClassicProfile   string  `json:"classic_profile"`
	VCPUs            int     `json:"vcpus"`
	RAMGB            int     `json:"ram_gb"`
	BootDiskGB       int     `json:"boot_disk_gb"`
	BootStorageType  string  `json:"boot_storage_type"`
	LocalDiskGB      *int    `json:"local_disk_gb"`
	LocalStorageType *string `json:"local_storage_type"`
	NetworkMbps      int     `json:"network_mbps"`
}

type vsiTarget struct {
	Family          string  `json:"family"`
	FlexProfile     string  `json:"flex_profile"`
	VCPUs           int     `json:"vcpus"`
	RAMGB           int     `json:"ram_gb"`
	BootVolumeGB    int     `json:"boot_volume_gb"`
	BootStorageType string  `json:"boot_storage_type"`
	DataVolumeGB    *int    `json:"data_volume_gb"`
	DataStorageType *string `json:"data_storage_type"`
	NetworkGbps     int     `json:"network_gbps"`
}

type vsiMapping struct {
	WorksheetRow int       `json:"worksheet_row"`
	Source       vsiSource `json:"source"`
	Target       vsiTarget `json:"target"`
}

// VSIProfileMappingOption preserves one complete source-to-target entry from
// the YAML catalog. A spec-consensus result can contain multiple options when
// discovery did not capture the original Classic preset.
type VSIProfileMappingOption struct {
	Source vsiSource `json:"source"`
	Target vsiTarget `json:"target"`
}

// BareMetalProfileMapping preserves the complete matched YAML entry so the
// readiness UI can show the source facts and every available sizing option.
type BareMetalProfileMapping struct {
	Source          bareMetalSource          `json:"source"`
	Recommendations bareMetalRecommendations `json:"recommendations"`
}

// ExportedTier is a public BM sizing tier with profile capacity filled in.
type ExportedTier struct {
	Profile                    string `json:"profile"`
	VCPUs                      int    `json:"vcpus"`
	RAMGB                      int    `json:"ram_gb"`
	DeltaVCPU                  *int   `json:"delta_vcpu,omitempty"`
	DeltaRAMGB                 *int   `json:"delta_ram_gb,omitempty"`
	EstimatedCPUMark           *int   `json:"estimated_cpu_mark,omitempty"`
	RelativePerformancePercent *int   `json:"relative_performance_percent,omitempty"`
}

// ExportedBMRecommendations is the full six-tier workbook block (nil = JSON null).
type ExportedBMRecommendations struct {
	SignificantDownsize *ExportedTier `json:"significant_downsize"`
	Downsize            *ExportedTier `json:"downsize"`
	Equivalent          *ExportedTier `json:"equivalent"`
	Upgrade             *ExportedTier `json:"upgrade"`
	SignificantUpgrade  *ExportedTier `json:"significant_upgrade"`
	BareMetal           *ExportedTier `json:"bare_metal"`
}

// ExportRecommendations returns all BM tiers with vCPU/RAM parsed from profiles.
func (m *BareMetalProfileMapping) ExportRecommendations() ExportedBMRecommendations {
	if m == nil {
		return ExportedBMRecommendations{}
	}
	r := m.Recommendations
	return ExportedBMRecommendations{
		SignificantDownsize: exportTier(r.SignificantDownsize),
		Downsize:            exportTier(r.Downsize),
		Equivalent:          exportTier(r.Equivalent),
		Upgrade:             exportTier(r.Upgrade),
		SignificantUpgrade:  exportTier(r.SignificantUpgrade),
		BareMetal:           exportTier(r.BareMetal),
	}
}

func exportTier(src *profileRecommendation) *ExportedTier {
	if src == nil {
		return nil
	}
	out := &ExportedTier{
		Profile:                    src.Profile,
		DeltaVCPU:                  src.DeltaVCPU,
		DeltaRAMGB:                 src.DeltaRAMGB,
		EstimatedCPUMark:           src.EstimatedCPUMark,
		RelativePerformancePercent: src.RelativePerformancePercent,
	}
	if v, ram, ok := profileDimensions(src.Profile); ok {
		out.VCPUs, out.RAMGB = v, ram
	}
	return out
}

// DiscoveredSourceFacts contains customer inventory values. These remain
// separate from VSIOptions, whose source fields describe YAML catalog rows.
type DiscoveredSourceFacts struct {
	VCPUs           int                     `json:"vcpus,omitempty"`
	RAMGB           int                     `json:"ram_gb,omitempty"`
	NetworkMbps     int                     `json:"network_mbps,omitempty"`
	BootDiskGB      *int                    `json:"boot_disk_gb,omitempty"`
	SecondaryDiskGB *int                    `json:"secondary_disk_gb,omitempty"`
	SecondaryDisks  []DiscoveredStorageFact `json:"secondary_disks,omitempty"`
}

// DiscoveredStorageFact keeps source inventory evidence separate from the
// YAML profile baseline so totals do not hide per-server disk differences.
type DiscoveredStorageFact struct {
	Device      string `json:"device,omitempty"`
	CapacityGB  int    `json:"capacity_gb"`
	Description string `json:"description,omitempty"`
	StorageType string `json:"storage_type"`
}

type vsiCatalog struct {
	Metadata catalogMetadata `json:"metadata"`
	Mappings []vsiMapping    `json:"mappings"`
}

type mappingCatalog struct {
	BareMetal    bareMetalCatalog
	VSI          vsiCatalog
	bmByKey      map[string]*bareMetalMapping
	bmByIdentity map[string][]*bareMetalMapping
	vsiByKey     map[string]*vsiMapping
	vsiBySpecs   map[string][]*vsiMapping
	// vsiTargets are the distinct general-purpose target profiles of the VSI
	// baseline, smallest first; accelerator (GPU) profiles are excluded.
	vsiTargets []vsiTarget
}

// ProfileMapping is the stable, public view of a Classic-to-VPC compute
// recommendation. Readiness uses this API so it evaluates compute fit against
// the exact same embedded YAML baselines as the design agent.
type ProfileMapping struct {
	WorkloadType      string                    `json:"workload_type"`
	MappingVersion    string                    `json:"mapping_version"`
	MappingStatus     string                    `json:"mapping_status"`
	SourceProfile     string                    `json:"source_profile,omitempty"`
	TargetProfile     string                    `json:"target_profile,omitempty"`
	TargetVCPUs       int                       `json:"target_vcpus,omitempty"`
	TargetRAMGB       int                       `json:"target_ram_gb,omitempty"`
	EstimatedCPUMark  *int                      `json:"estimated_cpu_mark,omitempty"`
	RelativePerfPct   *int                      `json:"relative_performance_percent,omitempty"`
	RequestedCategory string                    `json:"requested_category"`
	ResolvedCategory  string                    `json:"resolved_category,omitempty"`
	VSIOptions        []VSIProfileMappingOption `json:"vsi_mapping_options,omitempty"`
	BareMetalMapping  *BareMetalProfileMapping  `json:"bare_metal_mapping,omitempty"`
	DiscoveredSource  *DiscoveredSourceFacts    `json:"discovered_source,omitempty"`
	Resolution        string                    `json:"resolution"`
	CustomerNote      string                    `json:"customer_note,omitempty"`
	InternalNote      string                    `json:"internal_note,omitempty"`
}

var (
	profilePattern  = regexp.MustCompile(`^[a-z0-9]+(?:-metal)?-\d+x\d+(?:x[a-z0-9]+)?$`)
	generalProfile  = regexp.MustCompile(`^[a-z0-9]+-\d+x\d+$`)
	profileCapacity = regexp.MustCompile(`-(?:metal-)?(\d+)x(\d+)`)
	processorCode   = regexp.MustCompile(`(?i)(EPYC)[^A-Z0-9]*([0-9A-Z]+)|(XEON)[^A-Z0-9]*(E[357][^A-Z0-9]*[0-9]+(?:[^A-Z0-9]*V[1-9])?|E[^A-Z0-9]*[0-9]{4,5}[A-Z]?|[0-9]{4,5}[A-Z]?)`)
)

func catalog() (*mappingCatalog, error) {
	catalogMu.RLock()
	if catalogLoaded {
		c, err := loadedCatalog, loadCatalogErr
		catalogMu.RUnlock()
		return c, err
	}
	catalogMu.RUnlock()

	catalogMu.Lock()
	defer catalogMu.Unlock()
	if catalogLoaded {
		return loadedCatalog, loadCatalogErr
	}
	if useInjected {
		loadedCatalog, loadCatalogErr = parseCatalogYAML(injectedBM, injectedVSI)
	} else {
		loadedCatalog, loadCatalogErr = readCatalog()
	}
	catalogLoaded = true
	return loadedCatalog, loadCatalogErr
}

func readCatalog() (*mappingCatalog, error) {
	bmBytes, err := mappingFiles.ReadFile("testdata/classic-bm-to-vpc-v1.yml")
	if err != nil {
		return nil, fmt.Errorf("read bare-metal mapping YAML: %w", err)
	}
	vsiBytes, err := mappingFiles.ReadFile("testdata/classic-vsi-to-vpc-v1.yml")
	if err != nil {
		return nil, fmt.Errorf("read VSI mapping YAML: %w", err)
	}
	return parseCatalogYAML(bmBytes, vsiBytes)
}

func parseCatalogYAML(bmBytes, vsiBytes []byte) (*mappingCatalog, error) {
	result := &mappingCatalog{}
	if err := yaml.UnmarshalStrict(bmBytes, &result.BareMetal); err != nil {
		return nil, fmt.Errorf("decode bare-metal mapping YAML: %w", err)
	}
	if err := yaml.UnmarshalStrict(vsiBytes, &result.VSI); err != nil {
		return nil, fmt.Errorf("decode VSI mapping YAML: %w", err)
	}
	if err := result.validate(); err != nil {
		return nil, err
	}
	return result, nil
}

func (c *mappingCatalog) validate() error {
	if c.BareMetal.Metadata.SchemaVersion != 1 || c.VSI.Metadata.SchemaVersion != 1 {
		return fmt.Errorf("mapping YAML schema_version must be 1")
	}
	if len(c.BareMetal.Mappings) != 214 || c.BareMetal.Metadata.SourceRowCount != 214 {
		return fmt.Errorf("bare-metal mapping YAML must contain 214 rows, got %d", len(c.BareMetal.Mappings))
	}
	if len(c.VSI.Mappings) != 94 || c.VSI.Metadata.SourceRowCount != 94 {
		return fmt.Errorf("VSI mapping YAML must contain 94 rows, got %d", len(c.VSI.Mappings))
	}
	c.bmByKey = make(map[string]*bareMetalMapping, len(c.BareMetal.Mappings))
	c.bmByIdentity = make(map[string][]*bareMetalMapping, len(c.BareMetal.Mappings))
	for index := range c.BareMetal.Mappings {
		entry := &c.BareMetal.Mappings[index]
		mappingNumber := index + 1
		exactKey := bmKey(canonicalProfile(entry.Source.Processor), entry.Source.ProcessorCount, entry.Source.TotalCores, entry.Source.RAMGB)
		if _, exists := c.bmByKey[exactKey]; exists {
			return fmt.Errorf("duplicate bare-metal mapping key at mapping %d", mappingNumber)
		}
		c.bmByKey[exactKey] = entry
		identityKey := bmKey(processorIdentity(entry.Source.Processor), entry.Source.ProcessorCount, entry.Source.TotalCores, entry.Source.RAMGB)
		c.bmByIdentity[identityKey] = append(c.bmByIdentity[identityKey], entry)
		for _, category := range c.BareMetal.Categories {
			target := entry.Recommendations.get(category)
			if target != nil && !profilePattern.MatchString(strings.ToLower(target.Profile)) {
				return fmt.Errorf("invalid profile %q at bare-metal mapping %d", target.Profile, mappingNumber)
			}
			if target != nil {
				vcpu, ram, ok := profileDimensions(target.Profile)
				if !ok {
					return fmt.Errorf("malformed profile capacity %q at bare-metal mapping %d", target.Profile, mappingNumber)
				}
				if target.DeltaVCPU != nil && *target.DeltaVCPU != vcpu-entry.Source.TotalCores*2 {
					return fmt.Errorf("invalid vCPU delta for %q at bare-metal mapping %d", target.Profile, mappingNumber)
				}
				if target.DeltaRAMGB != nil && *target.DeltaRAMGB != ram-entry.Source.RAMGB {
					return fmt.Errorf("invalid RAM delta for %q at bare-metal mapping %d", target.Profile, mappingNumber)
				}
			}
		}
	}
	c.vsiByKey = make(map[string]*vsiMapping, len(c.VSI.Mappings))
	c.vsiBySpecs = make(map[string][]*vsiMapping, len(c.VSI.Mappings))
	for index := range c.VSI.Mappings {
		entry := &c.VSI.Mappings[index]
		mappingNumber := index + 1
		key := canonicalProfile(entry.Source.ClassicProfile)
		if _, exists := c.vsiByKey[key]; exists {
			return fmt.Errorf("duplicate VSI mapping %q at mapping %d", entry.Source.ClassicProfile, mappingNumber)
		}
		if !profilePattern.MatchString(strings.ToLower(entry.Target.FlexProfile)) {
			return fmt.Errorf("invalid VSI profile %q at mapping %d", entry.Target.FlexProfile, mappingNumber)
		}
		vcpu, ram, ok := profileDimensions(entry.Target.FlexProfile)
		if !ok || vcpu != entry.Target.VCPUs || ram != entry.Target.RAMGB {
			return fmt.Errorf("VSI target fields do not match profile %q at mapping %d", entry.Target.FlexProfile, mappingNumber)
		}
		c.vsiByKey[key] = entry
		specKey := fmt.Sprintf("%d|%d", entry.Source.VCPUs, entry.Source.RAMGB)
		c.vsiBySpecs[specKey] = append(c.vsiBySpecs[specKey], entry)
	}
	seenTargets := map[string]bool{}
	for _, entry := range c.VSI.Mappings {
		profile := strings.ToLower(entry.Target.FlexProfile)
		if seenTargets[profile] || !generalProfile.MatchString(profile) {
			continue
		}
		seenTargets[profile] = true
		c.vsiTargets = append(c.vsiTargets, entry.Target)
	}
	sort.Slice(c.vsiTargets, func(i, j int) bool {
		a, b := c.vsiTargets[i], c.vsiTargets[j]
		if a.VCPUs != b.VCPUs {
			return a.VCPUs < b.VCPUs
		}
		if a.RAMGB != b.RAMGB {
			return a.RAMGB < b.RAMGB
		}
		return a.FlexProfile < b.FlexProfile
	})
	return nil
}

// FindComputeAlternative returns the smallest Compute-family general profile
// with at least vcpus/ramGB that differs from excludeProfile.
func FindComputeAlternative(vcpus, ramGB int, excludeProfile string) (flexProfile, family string, outVCPUs, outRAM int, ok bool) {
	c, err := catalog()
	if err != nil {
		return "", "", 0, 0, false
	}
	exclude := strings.TrimSpace(excludeProfile)
	for _, target := range c.vsiTargets {
		if !strings.EqualFold(target.Family, "Compute") {
			continue
		}
		if target.FlexProfile == exclude {
			continue
		}
		if target.VCPUs >= vcpus && target.RAMGB >= ramGB {
			return target.FlexProfile, target.Family, target.VCPUs, target.RAMGB, true
		}
	}
	return "", "", 0, 0, false
}

// RecommendVSIForSize sizes a server that has no Classic preset (an on-prem
// VM or physical server) to the smallest general-purpose VPC profile in the
// VSI baseline with at least its vCPU and RAM. Classic preset matching does
// not apply: on-prem sizes are arbitrary, so an exact-preset lookup would
// leave most of them unresolved.
func RecommendVSIForSize(vcpus, ramGB int) (ProfileMapping, error) {
	c, err := catalog()
	if err != nil {
		return ProfileMapping{}, err
	}
	result := ProfileMapping{
		WorkloadType: "vsi", MappingVersion: c.VSI.Metadata.MappingVersion,
		MappingStatus: "unresolved", RequestedCategory: "size_fit",
	}
	if vcpus <= 0 || ramGB <= 0 {
		result.Resolution = "Discovery did not report the server's vCPU and memory; size the VPC profile manually."
		return result, nil
	}
	for _, target := range c.vsiTargets {
		if target.VCPUs >= vcpus && target.RAMGB >= ramGB {
			result.MappingStatus = "mapped"
			result.ResolvedCategory = "size_fit"
			result.TargetProfile = target.FlexProfile
			result.TargetVCPUs = target.VCPUs
			result.TargetRAMGB = target.RAMGB
			result.Resolution = fmt.Sprintf("Smallest VPC profile in the %s baseline with at least the discovered %d vCPU and %d GB RAM.", result.MappingVersion, vcpus, ramGB)
			return result, nil
		}
	}
	result.Resolution = fmt.Sprintf("No general-purpose VPC profile in the %s baseline has at least %d vCPU and %d GB RAM; architect review is required (a larger profile family or VPC bare metal).", result.MappingVersion, vcpus, ramGB)
	return result, nil
}

func (c *mappingCatalog) matchBareMetal(processor string, processors, cores, memory int) *bareMetalMapping {
	exactKey := bmKey(canonicalProfile(processor), processors, cores, memory)
	if entry := c.bmByKey[exactKey]; entry != nil {
		return entry
	}
	identityKey := bmKey(processorIdentity(processor), processors, cores, memory)
	candidates := c.bmByIdentity[identityKey]
	if len(candidates) == 1 {
		return candidates[0]
	}
	if len(candidates) > 1 {
		baseline := string(canonical(candidates[0].Recommendations))
		for _, candidate := range candidates[1:] {
			if string(canonical(candidate.Recommendations)) != baseline {
				return nil
			}
		}
		return candidates[0]
	}
	return nil
}

// RecommendVSI resolves a Classic VSI against classic-vsi-to-vpc-v1.yml. An
// exact billing preset is preferred; CPU/RAM is used only when every matching
// YAML row agrees on the same target profile.
func RecommendVSI(classicProfile string, vcpus, ramGB int) (ProfileMapping, error) {
	c, err := catalog()
	if err != nil {
		return ProfileMapping{}, err
	}
	result := ProfileMapping{
		WorkloadType: "vsi", MappingVersion: c.VSI.Metadata.MappingVersion,
		MappingStatus: "unresolved", SourceProfile: strings.TrimSpace(classicProfile),
		RequestedCategory: "direct",
		Resolution:        "No Classic preset or CPU/RAM consensus exists in the VSI YAML baseline; architect review is required.",
	}
	if entry := c.vsiByKey[canonicalProfile(classicProfile)]; entry != nil {
		result.MappingStatus = "mapped"
		result.ResolvedCategory = "direct"
		result.TargetProfile = entry.Target.FlexProfile
		result.TargetVCPUs = entry.Target.VCPUs
		result.TargetRAMGB = entry.Target.RAMGB
		result.VSIOptions = []VSIProfileMappingOption{{Source: entry.Source, Target: entry.Target}}
		result.Resolution = "Matched the exact Classic VSI billing preset in the VSI YAML baseline."
		return result, nil
	}
	candidates := c.vsiBySpecs[fmt.Sprintf("%d|%d", vcpus, ramGB)]
	if len(candidates) == 0 {
		return result, nil
	}
	targetProfile := candidates[0].Target.FlexProfile
	for _, candidate := range candidates[1:] {
		if candidate.Target.FlexProfile != targetProfile {
			return result, nil
		}
	}
	result.MappingStatus = "fallback"
	result.ResolvedCategory = "spec_consensus"
	result.TargetProfile = targetProfile
	result.TargetVCPUs = candidates[0].Target.VCPUs
	result.TargetRAMGB = candidates[0].Target.RAMGB
	result.Resolution = fmt.Sprintf("The Classic preset was not captured; all %d VSI YAML mappings with the discovered vCPU/RAM pair agree on this target profile. Preset-dependent source and storage details are listed below.", len(candidates))
	result.VSIOptions = make([]VSIProfileMappingOption, 0, len(candidates))
	for _, candidate := range candidates {
		result.VSIOptions = append(result.VSIOptions, VSIProfileMappingOption{Source: candidate.Source, Target: candidate.Target})
	}
	return result, nil
}

// RecommendBareMetal resolves Classic bare metal against
// classic-bm-to-vpc-v1.yml. Readiness normally requests the equivalent sizing
// category and uses an upgrade recommendation as its non-downsizing fallback
// when that exact mapping has no equivalent recommendation.
func RecommendBareMetal(processor string, processorCount, totalCores, ramGB int, category string) (ProfileMapping, error) {
	c, err := catalog()
	if err != nil {
		return ProfileMapping{}, err
	}
	if category == "" {
		category = "equivalent"
	}
	result := ProfileMapping{
		WorkloadType: "bare_metal", MappingVersion: c.BareMetal.Metadata.MappingVersion,
		MappingStatus: "unresolved", SourceProfile: strings.TrimSpace(processor),
		RequestedCategory: category,
		Resolution:        "No exact processor, processor-count, core-count, and RAM row exists in the bare-metal YAML baseline; architect review is required.",
	}
	entry := c.matchBareMetal(processor, processorCount, totalCores, ramGB)
	if entry == nil {
		return result, nil
	}
	if entry.CustomerNote != nil {
		result.CustomerNote = *entry.CustomerNote
	}
	if entry.InternalNote != nil {
		result.InternalNote = *entry.InternalNote
	}
	result.BareMetalMapping = &BareMetalProfileMapping{
		Source: entry.Source, Recommendations: entry.Recommendations,
	}
	resolved, target, usedFallback := fallbackRecommendation(entry, category)
	if target == nil {
		result.Resolution = "The exact bare-metal source mapping has no usable target recommendation; architect review is required."
		return result, nil
	}
	result.MappingStatus = "mapped"
	if usedFallback {
		result.MappingStatus = "fallback"
	}
	result.ResolvedCategory = resolved
	result.TargetProfile = target.Profile
	result.TargetVCPUs, result.TargetRAMGB, _ = profileDimensions(target.Profile)
	result.EstimatedCPUMark = target.EstimatedCPUMark
	result.RelativePerfPct = target.RelativePerformancePercent
	result.Resolution = "Matched processor topology and RAM in the bare-metal YAML baseline."
	if usedFallback {
		if category == "equivalent" && (resolved == "upgrade" || resolved == "significant_upgrade") {
			result.Resolution = fmt.Sprintf("Equivalent sizing was requested. This source has no exact equivalent target, so the YAML baseline's %s option is used as the non-downsizing equivalent recommendation.", strings.ReplaceAll(resolved, "_", " "))
		} else {
			result.Resolution = fmt.Sprintf("The exact bare-metal mapping has no %s target; the YAML baseline's nearest %s recommendation is used.", category, resolved)
		}
	}
	return result, nil
}

func profileDimensions(profile string) (int, int, bool) {
	match := profileCapacity.FindStringSubmatch(strings.ToLower(profile))
	if len(match) != 3 {
		return 0, 0, false
	}
	vcpu, vcpuErr := strconv.Atoi(match[1])
	ram, ramErr := strconv.Atoi(match[2])
	return vcpu, ram, vcpuErr == nil && ramErr == nil
}

func canonicalProfile(value string) string {
	return strings.ToUpper(nonSlug.ReplaceAllString(strings.ToLower(value), ""))
}

// ProcessorIdentity extracts an explicit Xeon/EPYC SKU using the catalog parser.
// Empty means no supported SKU was found; a processor family is not an identity.
func ProcessorIdentity(value string) string {
	match := processorCode.FindStringSubmatch(strings.ToUpper(value))
	if len(match) == 0 || (match[1] != "" && !strings.ContainsAny(match[2], "0123456789")) {
		return ""
	}
	return processorIdentity(value)
}

func processorIdentity(value string) string {
	value = strings.ToUpper(value)
	match := processorCode.FindStringSubmatch(value)
	if len(match) == 0 {
		return canonicalProfile(value)
	}
	if match[1] != "" {
		return "EPYC" + canonicalProfile(match[2])
	}
	return "XEON" + canonicalProfile(match[4])
}

func bmKey(processor string, processors, cores, memory int) string {
	return strings.Join([]string{processor, strconv.Itoa(processors), strconv.Itoa(cores), strconv.Itoa(memory)}, "|")
}

// ProfileDimensions parses vCPU and RAM GB from a Flex profile name.
func ProfileDimensions(profile string) (vcpus, ramGB int, ok bool) {
	return profileDimensions(profile)
}

func mappingBaseline(c *mappingCatalog) map[string]any {
	return map[string]any{
		"schema_version": 1,
		"catalog_policy": "uploaded-workbook-baseline-only",
		"bare_metal": map[string]any{
			"mapping_version": c.BareMetal.Metadata.MappingVersion,
			"source_file":     c.BareMetal.Metadata.SourceFile,
			"source_sha256":   c.BareMetal.Metadata.SourceSHA256,
			"worksheet":       c.BareMetal.Metadata.Worksheet,
			"row_count":       len(c.BareMetal.Mappings),
		},
		"vsi": map[string]any{
			"mapping_version": c.VSI.Metadata.MappingVersion,
			"source_file":     c.VSI.Metadata.SourceFile,
			"source_sha256":   c.VSI.Metadata.SourceSHA256,
			"worksheet":       c.VSI.Metadata.Worksheet,
			"row_count":       len(c.VSI.Mappings),
		},
		"regional_availability_validated": false,
	}
}

func fallbackRecommendation(entry *bareMetalMapping, requested string) (string, *profileRecommendation, bool) {
	if direct := entry.Recommendations.get(requested); direct != nil {
		return requested, direct, false
	}
	// Readiness asks for an equivalent profile. When the workbook does not
	// provide one, keep the recommendation non-downsizing by preferring its
	// upgrade choices before considering a downsize.
	if requested == "equivalent" {
		for _, category := range []string{"upgrade", "significant_upgrade", "downsize", "significant_downsize"} {
			if candidate := entry.Recommendations.get(category); candidate != nil {
				return category, candidate, true
			}
		}
		if entry.Recommendations.BareMetal != nil {
			return "bare_metal", entry.Recommendations.BareMetal, true
		}
		return "", nil, false
	}
	ordered := []string{"significant_downsize", "downsize", "equivalent", "upgrade", "significant_upgrade"}
	if requested == "bare_metal" {
		for _, category := range []string{"significant_upgrade", "upgrade", "equivalent", "downsize", "significant_downsize"} {
			if candidate := entry.Recommendations.get(category); candidate != nil {
				return category, candidate, true
			}
		}
		return "", nil, false
	}
	requestedIndex := 0
	for index, category := range ordered {
		if category == requested {
			requestedIndex = index
		}
	}
	type candidate struct {
		category string
		distance int
		index    int
		target   *profileRecommendation
	}
	candidates := []candidate{}
	for index, category := range ordered {
		if target := entry.Recommendations.get(category); target != nil {
			distance := index - requestedIndex
			if distance < 0 {
				distance = -distance
			}
			candidates = append(candidates, candidate{category, distance, index, target})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].distance != candidates[j].distance {
			return candidates[i].distance < candidates[j].distance
		}
		return candidates[i].index > candidates[j].index
	})
	if len(candidates) > 0 {
		return candidates[0].category, candidates[0].target, true
	}
	if entry.Recommendations.BareMetal != nil {
		return "bare_metal", entry.Recommendations.BareMetal, true
	}
	return "", nil, false
}
