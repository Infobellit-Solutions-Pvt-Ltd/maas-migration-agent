package profilemapping

import (
	"encoding/json"
	"testing"
)

func TestEnrichedBMRecommendationsAndSkipped(t *testing.T) {
	input := fixture(t)
	agent := newAgent(t, config())
	result, err := agent.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Catalogs) != 2 {
		t.Fatalf("catalogs=%v", result.Catalogs)
	}
	if len(result.SkippedResources) == 0 {
		t.Fatal("expected skipped non-compute resources")
	}
	foundSkip := false
	for _, s := range result.SkippedResources {
		if s.Resource.Status == "skipped" && s.Resource.Reason == "kind_unsupported" {
			foundSkip = true
			break
		}
	}
	if !foundSkip {
		t.Fatalf("skipped shape: %+v", result.SkippedResources)
	}
	var bm *Mapping
	for i := range result.Mappings {
		if result.Mappings[i].Resource.Kind == "hardware" {
			bm = &result.Mappings[i]
			break
		}
	}
	if bm == nil || bm.Recommendations == nil {
		t.Fatal("expected BM recommendations block")
	}
	raw, err := json.Marshal(bm.Recommendations)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"significant_downsize", "downsize", "equivalent", "upgrade", "significant_upgrade", "bare_metal"} {
		if _, ok := obj[k]; !ok {
			t.Fatalf("missing tier key %s in %s", k, string(raw))
		}
	}
	if bm.Resource.Source == nil || bm.Resource.ID == "" || bm.Selection.SelectedProfile == "" {
		t.Fatalf("incomplete enriched row: %+v", bm)
	}
	if bm.Mapping.MappingStatus == "" || bm.Guidance.CustomerNote == "" && bm.View == nil {
		t.Fatalf("mapping meta/view missing: %+v", bm.Mapping)
	}
}

func TestAgentCatalogsLoadFromInternalRules(t *testing.T) {
	if err := EnsureAgentCatalogs(); err != nil {
		t.Fatal(err)
	}
}
