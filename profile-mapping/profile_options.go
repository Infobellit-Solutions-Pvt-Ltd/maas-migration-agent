package profilemapping

import (
	"sort"
	"strings"
)

const (
	intentCost        = "cost"
	intentBalanced    = "balanced"
	intentPerformance = "performance"
	intentWorkload    = "workload"
)

var designStrategyIntents = []string{intentCost, intentBalanced, intentPerformance, intentWorkload}

// RefreshProfileOptions enriches saved designs using the current catalog without
// changing their selected targets, placement, or diagrams.
func RefreshProfileOptions(design map[string]any) error {
	c, err := catalog()
	if err != nil {
		return err
	}
	sets := object(design["recommendation_set"])
	for _, mapping := range list(object(sets["vsi"])["mappings"]) {
		target := object(mapping["original_target"])
		if len(target) == 0 {
			target = object(mapping["target"])
		}
		mapping["profile_options"] = vsiProfileOptions(c, object(mapping["source"]), target)
	}
	for _, set := range list(sets["bare_metal"]) {
		for _, mapping := range list(set["mappings"]) {
			source := object(mapping["source"])
			entry := c.matchBareMetal(text(source["processor"]), number(source["processor_count"], 0),
				number(source["total_cores"], 0), number(source["ram_gb"], 0))
			mapping["profile_options"] = bareMetalProfileOptions(entry)
		}
	}
	return nil
}

// Compute alternatives reuse the source mapping's storage decisions. Only
// compute facts come from the other catalog rows.
func vsiProfileOptions(c *mappingCatalog, source, target map[string]any) []any {
	cpu, ram := number(source["vcpus"], 0), number(source["ram_gb"], 0)
	options := []any{}
	if cpu <= 0 || ram <= 0 || text(target["profile"]) == "" {
		return options
	}
	profiles := map[string]vsiTarget{}
	for _, entry := range c.VSI.Mappings {
		profiles[entry.Target.FlexProfile] = entry.Target
	}
	var lower *vsiTarget
	upper := []vsiTarget{}
	for _, candidate := range profiles {
		if candidate.VCPUs <= cpu && candidate.RAMGB <= ram && (candidate.VCPUs < cpu || candidate.RAMGB < ram) {
			// Minimize the combined proportional CPU and RAM reduction.
			score := candidate.VCPUs*ram + candidate.RAMGB*cpu
			if lower == nil || score > lower.VCPUs*ram+lower.RAMGB*cpu ||
				(score == lower.VCPUs*ram+lower.RAMGB*cpu && candidate.FlexProfile < lower.FlexProfile) {
				copy := candidate
				lower = &copy
			}
		} else if candidate.VCPUs >= cpu && candidate.RAMGB >= ram && (candidate.VCPUs > cpu || candidate.RAMGB > ram) {
			upper = append(upper, candidate)
		}
	}
	sort.Slice(upper, func(i, j int) bool {
		if upper[i].VCPUs != upper[j].VCPUs {
			return upper[i].VCPUs < upper[j].VCPUs
		}
		if upper[i].RAMGB != upper[j].RAMGB {
			return upper[i].RAMGB < upper[j].RAMGB
		}
		return upper[i].FlexProfile < upper[j].FlexProfile
	})
	appendOption := func(candidate vsiTarget, category string) {
		alternative := map[string]any{}
		for key, value := range target {
			alternative[key] = value
		}
		alternative["profile"], alternative["family"] = candidate.FlexProfile, candidate.Family
		alternative["vcpus"], alternative["ram_gb"] = candidate.VCPUs, candidate.RAMGB
		alternative["network_gbps"] = candidate.NetworkGbps
		options = append(options, map[string]any{"category": category, "target": alternative})
	}
	if lower != nil {
		appendOption(*lower, "downsize")
	}
	options = append(options, map[string]any{"category": "recommended", "target": target})
	for _, candidate := range upper {
		if candidate.FlexProfile != text(target["profile"]) {
			appendOption(candidate, "upgrade")
		}
	}
	return annotateVSIIntents(options, source, target)
}

func bareMetalProfileOptions(entry *bareMetalMapping) []any {
	options := []any{}
	if entry == nil {
		return options
	}
	seen := map[string]bool{}
	add := func(category string, target *profileRecommendation) {
		if target != nil && target.Profile != "" && !seen[target.Profile] {
			seen[target.Profile] = true
			options = append(options, map[string]any{"category": category, "target": targetMap(target)})
		}
	}
	lower := entry.Recommendations.Downsize
	if lower == nil {
		lower = entry.Recommendations.SignificantDownsize
	}
	add("downsize", lower)
	for _, category := range []string{"equivalent", "upgrade", "significant_upgrade", "bare_metal"} {
		add(category, entry.Recommendations.get(category))
	}
	return annotateBareMetalIntents(options)
}

func annotateVSIIntents(options []any, source, recommended map[string]any) []any {
	if len(options) == 0 {
		return options
	}
	sourceRAM := number(source["ram_gb"], 0)
	recommendedCPU := number(recommended["vcpus"], 0)
	recommendedRAM := number(recommended["ram_gb"], 0)
	recommendedProfile := text(recommended["profile"])

	byCategory := map[string]map[string]any{}
	for _, raw := range options {
		option := object(raw)
		byCategory[text(option["category"])] = option
	}

	defaults := map[string]map[string]any{}

	if downsize := byCategory["downsize"]; len(downsize) > 0 {
		defaults[intentCost] = downsize
	} else {
		defaults[intentCost] = pickVSIOption(options, func(a, b map[string]any) bool {
			return vsiCostScore(a) < vsiCostScore(b) ||
				(vsiCostScore(a) == vsiCostScore(b) && text(object(a["target"])["profile"]) < text(object(b["target"])["profile"]))
		})
	}

	if recommendedOption := byCategory["recommended"]; len(recommendedOption) > 0 {
		defaults[intentBalanced] = recommendedOption
	} else {
		defaults[intentBalanced] = optionByProfile(options, recommendedProfile)
	}

	performancePool := []any{}
	for _, raw := range options {
		target := object(object(raw)["target"])
		if number(target["vcpus"], 0) >= recommendedCPU && number(target["ram_gb"], 0) >= recommendedRAM {
			performancePool = append(performancePool, raw)
		}
	}
	if len(performancePool) == 0 {
		performancePool = options
	}
	defaults[intentPerformance] = pickVSIOption(performancePool, func(a, b map[string]any) bool {
		at, bt := object(a["target"]), object(b["target"])
		if number(at["network_gbps"], 0) != number(bt["network_gbps"], 0) {
			return number(at["network_gbps"], 0) > number(bt["network_gbps"], 0)
		}
		if number(at["vcpus"], 0) != number(bt["vcpus"], 0) {
			return number(at["vcpus"], 0) > number(bt["vcpus"], 0)
		}
		return text(at["profile"]) < text(bt["profile"])
	})

	workloadPool := []any{}
	for _, raw := range options {
		if number(object(object(raw)["target"])["ram_gb"], 0) >= sourceRAM {
			workloadPool = append(workloadPool, raw)
		}
	}
	if len(workloadPool) == 0 {
		workloadPool = options
	}
	defaults[intentWorkload] = pickVSIOption(workloadPool, func(a, b map[string]any) bool {
		at, bt := object(a["target"]), object(b["target"])
		aRAM, bRAM := number(at["ram_gb"], 0), number(bt["ram_gb"], 0)
		if aRAM != bRAM {
			return aRAM > bRAM
		}
		aCPU, bCPU := number(at["vcpus"], 0), number(bt["vcpus"], 0)
		aRatio, bRatio := float64(0), float64(0)
		if aCPU > 0 {
			aRatio = float64(aRAM) / float64(aCPU)
		}
		if bCPU > 0 {
			bRatio = float64(bRAM) / float64(bCPU)
		}
		if aRatio != bRatio {
			return aRatio > bRatio
		}
		return text(at["profile"]) < text(bt["profile"])
	})

	return markIntentDefaults(options, defaults)
}

func annotateBareMetalIntents(options []any) []any {
	if len(options) == 0 {
		return options
	}
	byCategory := map[string]map[string]any{}
	for _, raw := range options {
		option := object(raw)
		byCategory[text(option["category"])] = option
	}
	defaults := map[string]map[string]any{}
	if downsize := byCategory["downsize"]; len(downsize) > 0 {
		defaults[intentCost] = downsize
	} else if significant := byCategory["significant_downsize"]; len(significant) > 0 {
		defaults[intentCost] = significant
	} else if equivalent := byCategory["equivalent"]; len(equivalent) > 0 {
		defaults[intentCost] = equivalent
	}

	if equivalent := byCategory["equivalent"]; len(equivalent) > 0 {
		defaults[intentBalanced] = equivalent
	} else if len(options) > 0 {
		defaults[intentBalanced] = object(options[0])
	}

	if significant := byCategory["significant_upgrade"]; len(significant) > 0 {
		defaults[intentPerformance] = significant
	} else if upgrade := byCategory["upgrade"]; len(upgrade) > 0 {
		defaults[intentPerformance] = upgrade
	} else {
		defaults[intentPerformance] = defaults[intentBalanced]
	}

	if bareMetal := byCategory["bare_metal"]; len(bareMetal) > 0 {
		defaults[intentWorkload] = bareMetal
	} else {
		defaults[intentWorkload] = defaults[intentBalanced]
	}

	return markIntentDefaults(options, defaults)
}

func markIntentDefaults(options []any, defaults map[string]map[string]any) []any {
	for _, raw := range options {
		option := object(raw)
		delete(option, "intent")
		delete(option, "intent_default")
		delete(option, "intents")
	}
	for _, intent := range designStrategyIntents {
		option := defaults[intent]
		if len(option) == 0 || text(object(option["target"])["profile"]) == "" {
			continue
		}
		option["intents"] = append(stringList(option["intents"]), intent)
		option["intent_default"] = true
		if text(option["intent"]) == "" {
			option["intent"] = intent
		}
	}
	return options
}

func stringList(value any) []any {
	switch items := value.(type) {
	case []any:
		return append([]any{}, items...)
	case []string:
		result := make([]any, 0, len(items))
		for _, item := range items {
			result = append(result, item)
		}
		return result
	default:
		return nil
	}
}

func pickVSIOption(options []any, better func(a, b map[string]any) bool) map[string]any {
	var best map[string]any
	for _, raw := range options {
		option := object(raw)
		if len(best) == 0 || better(option, best) {
			best = option
		}
	}
	return best
}

func optionByProfile(options []any, profile string) map[string]any {
	for _, raw := range options {
		option := object(raw)
		if text(object(option["target"])["profile"]) == profile {
			return option
		}
	}
	if len(options) > 0 {
		return object(options[0])
	}
	return nil
}

func vsiCostScore(option map[string]any) int {
	target := object(option["target"])
	return number(target["vcpus"], 0) * number(target["ram_gb"], 0)
}

func intentDefaultProfile(options any, intent string) string {
	intent = strings.ToLower(strings.TrimSpace(intent))
	for _, option := range optionMaps(options) {
		if option["intent_default"] != true {
			continue
		}
		for _, value := range stringList(option["intents"]) {
			if text(value) == intent {
				return text(object(option["target"])["profile"])
			}
		}
		if text(option["intent"]) == intent {
			return text(object(option["target"])["profile"])
		}
	}
	return ""
}

func optionMaps(options any) []map[string]any {
	switch items := options.(type) {
	case []map[string]any:
		return items
	case []any:
		return list(items)
	default:
		return list(options)
	}
}

func validDesignStrategy(strategy string) bool {
	strategy = strings.ToLower(strings.TrimSpace(strategy))
	for _, intent := range designStrategyIntents {
		if strategy == intent {
			return true
		}
	}
	return false
}
