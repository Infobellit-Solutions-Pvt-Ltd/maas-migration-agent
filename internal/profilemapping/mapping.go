package profilemapping

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	catalog "migration-tool/profile-mapping"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
)

type mappingWork struct {
	inventory classic.Inventory
	facts     map[string]WorkloadFacts
	result    Result
}

func prepareInput(ctx context.Context, input Input, cfg AgentConfig) (*mappingWork, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if input.AccountID <= 0 {
		return nil, ErrInvalidInput
	}
	topology := input.SourceDesign.Topology
	if len(topology.Resources) > cfg.MaxResources || len(input.Facts) > cfg.MaxResources || len(input.SourceDesign.Artifact.XML) > cfg.MaxInputBytes {
		return nil, ErrLimit
	}
	data, err := json.Marshal(input)
	if err != nil {
		return nil, ErrInvalidInput
	}
	if len(data) > cfg.MaxInputBytes {
		return nil, ErrLimit
	}
	// Saved findings/review are narrative, never approval authority or mapping facts.
	topology.Findings = nil
	if sourcedesign.ValidateTopology(ctx, topology) != nil {
		return nil, ErrInvalidInput
	}
	inventory, err := evidence.Normalize(ctx, classic.Inventory{Resources: topology.Resources, Categories: topology.Categories}, input.AccountID)
	if err != nil {
		return nil, ErrInvalidInput
	}
	sourceHash, err := evidence.Hash(input.AccountID, inventory)
	if err != nil || sourceHash != input.SourceDesign.InputHash {
		return nil, ErrInvalidInput
	}
	artifact := input.SourceDesign.Artifact
	if artifact.XML == "" || hashBytes([]byte(artifact.XML)) != artifact.SHA256 || !validHash(artifact.RulesSHA256) || artifact.RendererVersion == "" {
		return nil, ErrInvalidInput
	}
	// XML is opaque provenance here; Source Design owns full diagram validation.
	facts, err := validateFacts(input.Facts, inventory.Resources)
	if err != nil {
		return nil, err
	}
	catalogHash, err := catalog.CatalogFingerprint()
	if err != nil {
		return nil, ErrCatalog
	}
	result := Result{
		PolicyVersion:     PolicyVersion,
		AccountID:         input.AccountID,
		SourceDesignHash:  artifact.SHA256,
		CatalogHash:       catalogHash,
		RequiresReview:    true,
		Mappings:          []Mapping{},
		ExcludedResources: []string{},
		Findings:          []Finding{},
		Facts:             facts,
	}
	provenance := struct {
		AccountID       int64
		InventoryHash   string
		ArtifactHash    string
		RulesHash       string
		RendererVersion string
		CatalogHash     string
		PolicyVersion   string
		Facts           []WorkloadFacts
	}{
		AccountID:       input.AccountID,
		InventoryHash:   sourceHash,
		ArtifactHash:    artifact.SHA256,
		RulesHash:       artifact.RulesSHA256,
		RendererVersion: artifact.RendererVersion,
		CatalogHash:     catalogHash,
		PolicyVersion:   PolicyVersion,
		Facts:           facts,
	}
	encoded, err := json.Marshal(provenance)
	if err != nil {
		return nil, ErrInvalidInput
	}
	result.InputHash = hashBytes(encoded)
	work := &mappingWork{inventory: inventory, facts: map[string]WorkloadFacts{}, result: result}
	for _, fact := range facts {
		work.facts[fact.ResourceKind+":"+fact.ResourceID] = fact
	}
	findings, _, err := evidence.Evaluate(ctx, input.AccountID, inventory, evidence.Assisted)
	if err != nil {
		return nil, ErrInvalidInput
	}
	for _, finding := range findings {
		if finding.Severity == evidence.Blocker {
			work.result.Findings = append(work.result.Findings, Finding{Code: "source_evidence_incomplete", ResourceKey: finding.ResourceKey, Message: "Source evidence is incomplete; inspect the source inventory before approving a mapping."})
		}
	}
	return work, nil
}

func validateFacts(input []WorkloadFacts, resources []classic.Resource) ([]WorkloadFacts, error) {
	known := map[string]bool{}
	for _, r := range resources {
		if r.Kind == "vm" || r.Kind == "hardware" {
			known[sourcedesign.ResourceKey(r)] = true
		}
	}
	seen := map[string]bool{}
	facts := append([]WorkloadFacts{}, input...)
	for i := range facts {
		f := &facts[i]
		key := f.ResourceKind + ":" + f.ResourceID
		if !known[key] || seen[key] || !validText(f.ClassicProfile) || !validText(f.Processor) || f.ProcessorCount < 0 {
			return nil, ErrInvalidInput
		}
		seen[key] = true
		f.ClassicProfile = strings.TrimSpace(f.ClassicProfile)
		f.Processor = strings.TrimSpace(f.Processor)
		if f.ResourceKind == "vm" {
			if f.Processor != "" || f.ProcessorCount != 0 || f.Category != "" {
				return nil, ErrInvalidInput
			}
		} else {
			if f.ClassicProfile != "" {
				return nil, ErrInvalidInput
			}
			switch f.Category {
			case "":
				f.Category = "equivalent"
			case "equivalent", "significant_downsize", "downsize", "upgrade", "significant_upgrade", "bare_metal":
			default:
				return nil, ErrInvalidInput
			}
		}
	}
	sort.Slice(facts, func(i, j int) bool {
		return facts[i].ResourceKind+":"+facts[i].ResourceID < facts[j].ResourceKind+":"+facts[j].ResourceID
	})
	return facts, nil
}

func mapProfiles(ctx context.Context, work *mappingWork) (*mappingWork, error) {
	for _, resource := range work.inventory.Resources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		key := sourcedesign.ResourceKey(resource)
		if resource.Kind != "vm" && resource.Kind != "hardware" {
			work.result.ExcludedResources = append(work.result.ExcludedResources, key)
			continue
		}
		row, finding, err := mapWorkload(resource, work.facts[key])
		if err != nil {
			return nil, err
		}
		work.result.Mappings = append(work.result.Mappings, row)
		if finding != "" {
			work.result.Findings = append(work.result.Findings, Finding{Code: finding, ResourceKey: key, Message: findingMessage(finding)})
		}
	}
	if len(work.result.Mappings) == 0 {
		work.result.Findings = append(work.result.Findings, Finding{Code: "no_compute", Message: "No compute resources were available for profile mapping."})
	}
	sort.Slice(work.result.Findings, func(i, j int) bool {
		a, b := work.result.Findings[i], work.result.Findings[j]
		if a.ResourceKey != b.ResourceKey {
			return a.ResourceKey < b.ResourceKey
		}
		return a.Code < b.Code
	})
	// Multiple missing source facts on one resource share one actionable finding.
	unique := work.result.Findings[:0]
	for _, f := range work.result.Findings {
		if len(unique) == 0 || unique[len(unique)-1] != f {
			unique = append(unique, f)
		}
	}
	work.result.Findings = unique
	return work, nil
}

func mapWorkload(r classic.Resource, f WorkloadFacts) (Mapping, string, error) {
	row := Mapping{ResourceKind: r.Kind, ResourceID: r.ID, SourceCPU: r.CPU, SourceMemoryMB: r.MemoryMB, ObservedDisks: append([]classic.Disk{}, r.Disks...), Status: "unresolved"}
	var processorFinding string
	if r.Kind == "hardware" {
		f, processorFinding = resolveProcessorFacts(r, f)
		row.SourceProcessor = f.Processor
		row.SourceProcessorCount = copyInt(r.ProcessorCount)
		if f.ProcessorCount > 0 {
			row.SourceProcessorCount = copyInt(&f.ProcessorCount)
		}
	}
	if r.CPU == nil || *r.CPU <= 0 || r.MemoryMB == nil || *r.MemoryMB <= 0 {
		return row, "missing_sizing", nil
	}
	ramGB := *r.MemoryMB / 1024
	if *r.MemoryMB%1024 != 0 {
		ramGB++
	} // Round up; never truncate observed memory.
	var mapped catalog.ProfileMapping
	var err error
	if r.Kind == "vm" {
		mapped, err = catalog.RecommendVSI(f.ClassicProfile, *r.CPU, ramGB)
		// Exact presets take precedence in the reference: don't hide contradictory facts.
		if err == nil && mapped.MappingStatus == "mapped" {
			source := mapped.VSIOptions[0].Source
			if source.VCPUs != *r.CPU || source.RAMGB != *r.MemoryMB/1024 || *r.MemoryMB%1024 != 0 {
				return row, "preset_conflict", nil
			}
		}
	} else {
		if processorFinding != "" {
			return row, processorFinding, nil
		}
		// The reference compares physical cores × 2; prevent integer overflow.
		if *r.CPU > int(^uint(0)>>1)/2 {
			return row, "unsupported_mapping", nil
		}
		mapped, err = catalog.RecommendBareMetal(f.Processor, f.ProcessorCount, *r.CPU, ramGB, f.Category)
		if err == nil && mapped.BareMetalMapping != nil {
			source := mapped.BareMetalMapping.Source
			if source.TotalCores != *r.CPU || source.ProcessorCount != f.ProcessorCount || source.RAMGB != *r.MemoryMB/1024 || *r.MemoryMB%1024 != 0 {
				return row, "processor_conflict", nil
			}
		}
	}
	if err != nil {
		return Mapping{}, "", ErrCatalog
	}
	if mapped.TargetProfile == "" {
		return row, "unsupported_mapping", nil
	}
	row.Status = mapped.MappingStatus
	// Copy scalar pointer values, never expose mutable pointers owned by the catalog.
	row.Recommendation = &Recommendation{
		Profile:                    mapped.TargetProfile,
		VCPUs:                      mapped.TargetVCPUs,
		RAMGB:                      mapped.TargetRAMGB,
		MappingVersion:             mapped.MappingVersion,
		RequestedCategory:          mapped.RequestedCategory,
		ResolvedCategory:           mapped.ResolvedCategory,
		EstimatedCPUMark:           copyInt(mapped.EstimatedCPUMark),
		RelativePerformancePercent: copyInt(mapped.RelativePerfPct),
		CustomerNote:               mapped.CustomerNote,
	}
	if mapped.ResolvedCategory == "downsize" || mapped.ResolvedCategory == "significant_downsize" {
		return row, "downsizing_review", nil
	}
	if row.Status == "fallback" {
		return row, "fallback_review", nil
	}
	return row, "", nil
}

func findingMessage(code string) string {
	switch code {
	case "missing_sizing":
		return "Observed CPU and memory are required for mapping."
	case "missing_processor":
		return "Bare-metal mapping requires explicit processor identity and physical socket count."
	case "processor_sku_missing":
		return "Only a processor family was observed; collect an explicit SKU/version or supply verified source facts."
	case "processor_identity_conflict":
		return "Processor name and version identify different CPUs; recollect and review source facts."
	case "unsupported_processor_identity":
		return "The reported processor version has no supported explicit SKU format; review the source identity."
	case "missing_processor_model":
		return "Processor model observations are missing; supply verified source facts or rerun Discovery."
	case "missing_processor_count":
		return "Physical socket count is missing; supply a verified count or rerun Discovery."
	case "mixed_processors":
		return "Observed processor models differ; a single-model catalog mapping cannot be selected."
	case "processor_count_mismatch":
		return "The processor component list does not match the physical socket count; recollect source facts."
	case "supplemental_processor_conflict":
		return "Supplied processor facts conflict with observations; review the source facts before mapping."
	case "preset_conflict":
		return "The supplied Classic preset conflicts with observed CPU or memory."
	case "processor_conflict":
		return "The processor catalog row conflicts with observed physical cores, sockets or memory."
	case "downsizing_review":
		return "The catalog proposes downsizing; explicit architect review is required."
	case "fallback_review":
		return "A catalog fallback was used; confirm sizing, performance and storage independently."
	default:
		return "No supported catalog mapping matches the supplied source facts."
	}
}
func validText(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func validHash(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && value == strings.ToLower(value)
}
func hashBytes(data []byte) string { hash := sha256.Sum256(data); return hex.EncodeToString(hash[:]) }
func copyInt(value *int) *int {
	if value == nil {
		return nil
	}
	result := *value
	return &result
}
