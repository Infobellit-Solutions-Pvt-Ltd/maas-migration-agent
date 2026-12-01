package profilemapping

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
)

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func object(value any) map[string]any {
	if result, ok := value.(map[string]any); ok {
		return result
	}
	return map[string]any{}
}

func list(value any) []map[string]any {
	items, _ := value.([]any)
	result := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if entry, ok := item.(map[string]any); ok {
			result = append(result, entry)
		}
	}
	return result
}

func number(value any, fallback int) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case float32:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			return int(n)
		}
	case string:
		n, err := strconv.Atoi(v)
		if err == nil {
			return n
		}
	}
	return fallback
}

func text(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

func canonical(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}

func targetMap(target *profileRecommendation) map[string]any {
	if target == nil {
		return nil
	}
	return map[string]any{
		"profile":                      target.Profile,
		"delta_vcpu":                   target.DeltaVCPU,
		"delta_ram_gb":                 target.DeltaRAMGB,
		"estimated_cpu_mark":           target.EstimatedCPUMark,
		"relative_performance_percent": target.RelativePerformancePercent,
	}
}
