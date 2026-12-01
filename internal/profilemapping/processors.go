package profilemapping

import (
	"strings"

	catalog "migration-tool/profile-mapping"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// resolveProcessorFacts fills missing attributes without overriding observations.
// Socket count is never inferred from cores or a partial component list.
func resolveProcessorFacts(resource classic.Resource, supplied WorkloadFacts) (WorkloadFacts, string) {
	resolved := supplied
	if resource.ProcessorCount != nil {
		resolved.ProcessorCount = *resource.ProcessorCount
		if supplied.ProcessorCount > 0 && supplied.ProcessorCount != resolved.ProcessorCount {
			return resolved, "supplemental_processor_conflict"
		}
	}
	model, identity, family, missing := "", "", "", ""
	suppliedID := catalog.ProcessorIdentity(supplied.Processor)
	for _, processor := range resource.Processors {
		observedFamily := processorFamily(processor.Model)
		if observedFamily != "" {
			if family != "" && family != observedFamily {
				return resolved, "mixed_processors"
			}
			family = observedFamily
			if suppliedID != "" && !strings.HasPrefix(suppliedID, family) {
				return resolved, "supplemental_processor_conflict"
			}
		}
		observed, id, code := observedProcessor(processor)
		if code == "processor_identity_conflict" || code == "unsupported_processor_identity" {
			return resolved, code
		}
		if code != "" {
			missing = code
			continue
		}
		if identity != "" && identity != id {
			resolved.Processor = ""
			return resolved, "mixed_processors"
		}
		if identity == "" {
			model, identity = observed, id
		}
	}
	if model != "" {
		resolved.Processor = model
		if supplied.Processor != "" && suppliedID != identity && !strings.EqualFold(supplied.Processor, model) {
			return resolved, "supplemental_processor_conflict"
		}
	}
	if len(resource.Processors) > 0 {
		if (resource.ProcessorCount != nil || resolved.ProcessorCount > 0) && resolved.ProcessorCount != len(resource.Processors) {
			return resolved, "processor_count_mismatch"
		}
		if missing != "" && (supplied.Processor == "" || (missing == "processor_sku_missing" && suppliedID == "")) {
			return resolved, missing
		}
	}
	if resolved.Processor == "" && resolved.ProcessorCount == 0 {
		return resolved, "missing_processor"
	}
	if resolved.Processor == "" {
		return resolved, "missing_processor_model"
	}
	if resolved.ProcessorCount == 0 {
		return resolved, "missing_processor_count"
	}
	return resolved, ""
}

func observedProcessor(p classic.Processor) (string, string, string) {
	name := strings.TrimSpace(p.Model)
	version := strings.TrimSpace(p.Version)
	nameID := catalog.ProcessorIdentity(name)
	versionID := catalog.ProcessorIdentity(version)
	family := processorFamily(name)
	if versionID == "" && family != "" && version != "" {
		versionID = catalog.ProcessorIdentity(family + " " + version)
	}
	if versionID != "" && ((nameID != "" && nameID != versionID) || (family != "" && !strings.HasPrefix(versionID, family))) {
		return "", "", "processor_identity_conflict"
	}
	if nameID != "" {
		return name, nameID, ""
	}
	if versionID != "" {
		return versionID, versionID, ""
	}
	if version != "" {
		return "", "", "unsupported_processor_identity"
	}
	if name != "" {
		return "", "", "processor_sku_missing"
	}
	return "", "", "missing_processor_model"
}
func processorFamily(value string) string {
	value = strings.ToUpper(value)
	if strings.Contains(value, "XEON") {
		return "XEON"
	}
	if strings.Contains(value, "EPYC") {
		return "EPYC"
	}
	return ""
}
