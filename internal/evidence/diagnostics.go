package evidence

import (
	"sort"
	"strconv"
	"strings"
)

// BlockerSummary exposes bounded rule categories/counts, never resource values.
func BlockerSummary(findings []Finding) string {
	counts := map[string]int{}
	for _, finding := range findings {
		if finding.Severity != Blocker {
			continue
		}
		code := finding.Code
		switch code {
		case "service_region_unknown", "inventory_incomplete", "category_inconsistent", "no_resources", "account_unverified", "datacenter_unknown", "missing_reference", "identity_conflict", "location_conflict", "missing_os", "missing_vlan", "placement_conflict", "storage_container_unresolved", "collection_failed":
		default:
			code = "other"
		}
		counts[code]++
	}
	codes := make([]string, 0, len(counts))
	for code := range counts {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	parts := make([]string, 0, len(codes))
	for _, code := range codes {
		parts = append(parts, code+"="+strconv.Itoa(counts[code]))
	}
	if len(parts) == 0 {
		return "no blocker details reported"
	}
	return strings.Join(parts, ", ")
}
