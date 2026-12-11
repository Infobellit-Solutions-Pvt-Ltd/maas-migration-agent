package profilemapping

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEmbeddedCatalogBaseline(t *testing.T) {
	catalog, err := readCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(catalog.BareMetal.Mappings); got != 214 {
		t.Fatalf("bare-metal row count = %d, want 214", got)
	}
	if got := len(catalog.VSI.Mappings); got != 94 {
		t.Fatalf("VSI row count = %d, want 94", got)
	}
	if catalog.BareMetal.Metadata.SourceSHA256 != "07352b287d2ddedfde0042ffac428e8b852e28a3ac428e07516d91c7d748e37f" {
		t.Fatal("unexpected bare-metal source hash")
	}
	if catalog.VSI.Metadata.SourceSHA256 != "42d0f2ac4e55a9cdef4a756387ddec94924c2c349f807079e5d5577f0ea327e9" {
		t.Fatal("unexpected VSI source hash")
	}
}

func TestEmbeddedCatalogHasNoWorksheetRowFields(t *testing.T) {
	for _, name := range []string{"testdata/classic-bm-to-vpc-v1.yml", "testdata/classic-vsi-to-vpc-v1.yml"} {
		content, err := mappingFiles.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "worksheet_row:") {
			t.Fatalf("%s still contains worksheet_row, which strict catalog decoding rejects", name)
		}
	}
}

func TestProcessorIdentity(t *testing.T) {
	tests := map[string]string{
		"AMD EPYC 7642 48-Core Processor": "EPYC7642",
		"EPYC-7642-2.3GHz":                "EPYC7642",
		"Intel Xeon E5-2690 v4":           "XEONE52690V4",
		"Xeon-E5-2690-v4-2.6GHz":          "XEONE52690V4",
	}
	for input, want := range tests {
		if got := processorIdentity(input); got != want {
			t.Errorf("processorIdentity(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestFallbackPrefersGreaterCapacityAtEqualDistance(t *testing.T) {
	entry := &bareMetalMapping{Recommendations: bareMetalRecommendations{
		Downsize: &profileRecommendation{Profile: "bxf-4x16"},
		Upgrade:  &profileRecommendation{Profile: "bxf-16x64"},
	}}
	category, target, fallback := fallbackRecommendation(entry, "equivalent")
	if !fallback || category != "upgrade" || target.Profile != "bxf-16x64" {
		t.Fatalf("fallback = %q %#v %v, want upgrade", category, target, fallback)
	}
}

func TestEquivalentFallbackPrefersUpgradeOverDownsize(t *testing.T) {
	entry := &bareMetalMapping{Recommendations: bareMetalRecommendations{
		Downsize:           &profileRecommendation{Profile: "bxf-4x16"},
		SignificantUpgrade: &profileRecommendation{Profile: "bxf-32x128"},
	}}
	category, target, fallback := fallbackRecommendation(entry, "equivalent")
	if !fallback || category != "significant_upgrade" || target.Profile != "bxf-32x128" {
		t.Fatalf("fallback = %q %#v %v, want significant_upgrade", category, target, fallback)
	}
}

func TestInvalidDeltaFailsCatalogValidation(t *testing.T) {
	catalog, err := readCatalog()
	if err != nil {
		t.Fatal(err)
	}
	target := catalog.BareMetal.Mappings[0].Recommendations.Upgrade
	bad := 999
	target.DeltaVCPU = &bad
	err = catalog.validate()
	if err == nil || !strings.Contains(err.Error(), "invalid vCPU delta") {
		t.Fatalf("validate error = %v, want invalid vCPU delta", err)
	}
}

func TestMalformedProfileFailsCatalogValidation(t *testing.T) {
	catalog, err := readCatalog()
	if err != nil {
		t.Fatal(err)
	}
	catalog.VSI.Mappings[0].Target.FlexProfile = "not a profile"
	err = catalog.validate()
	if err == nil || !strings.Contains(err.Error(), "invalid VSI profile") {
		t.Fatalf("validate error = %v, want invalid VSI profile", err)
	}
}

func TestExactIntelAMDHighMemoryAndVSIMatches(t *testing.T) {
	catalog, err := readCatalog()
	if err != nil {
		t.Fatal(err)
	}
	indexes := []int{0, 136, 200}
	for _, index := range indexes {
		source := catalog.BareMetal.Mappings[index].Source
		match := catalog.matchBareMetal(source.Processor, source.ProcessorCount, source.TotalCores, source.RAMGB)
		if match != &catalog.BareMetal.Mappings[index] {
			t.Errorf("exact match failed for %s/%d GiB", source.Processor, source.RAMGB)
		}
	}
	vsi := catalog.vsiByKey[canonicalProfile("C1.1x1x100")]
	if vsi == nil || vsi.Target.FlexProfile != "nxf-1x1" {
		t.Fatalf("exact VSI match failed: %#v", vsi)
	}
}

func TestPublicReadinessRecommendationsUseWorkloadSpecificCatalogs(t *testing.T) {
	vsi, err := RecommendVSI("B1.4x16x100", 4, 16)
	if err != nil {
		t.Fatal(err)
	}
	if vsi.MappingVersion != "classic-vsi-to-vpc-v1" || vsi.MappingStatus != "mapped" || vsi.TargetProfile != "bxf-4x16" {
		t.Fatalf("unexpected VSI recommendation: %+v", vsi)
	}
	if len(vsi.VSIOptions) != 1 || vsi.VSIOptions[0].Source.ClassicProfile != "B1.4x16x100" || vsi.VSIOptions[0].Target.BootVolumeGB != 100 {
		t.Fatalf("exact VSI mapping details are incomplete: %+v", vsi.VSIOptions)
	}

	bm, err := RecommendBareMetal("EPYC-7642-2.3GHz", 2, 96, 256, "equivalent")
	if err != nil {
		t.Fatal(err)
	}
	if bm.MappingVersion != "classic-bm-to-vpc-v1" || bm.MappingStatus != "fallback" || bm.TargetProfile != "cx3d-128x320" {
		t.Fatalf("unexpected bare-metal recommendation: %+v", bm)
	}
	if bm.RequestedCategory != "equivalent" || bm.ResolvedCategory != "upgrade" || bm.RelativePerfPct == nil || *bm.RelativePerfPct != 102 {
		t.Fatalf("bare-metal equivalent correlation is incomplete: %+v", bm)
	}
	if bm.CustomerNote == "" || bm.InternalNote == "" {
		t.Fatalf("bare-metal notes are incomplete: %+v", bm)
	}
	if bm.BareMetalMapping == nil || bm.BareMetalMapping.Source.Processor != "EPYC-7642-2.3GHz" || bm.BareMetalMapping.Recommendations.Upgrade == nil || bm.BareMetalMapping.Recommendations.SignificantUpgrade == nil {
		t.Fatalf("complete bare-metal YAML mapping is missing: %+v", bm.BareMetalMapping)
	}
	encoded, err := json.Marshal(bm)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "worksheet_row") {
		t.Fatalf("mapping still exposes worksheet row: %s", encoded)
	}
}

func TestVSISpecConsensusIncludesEveryMatchingYAMLOption(t *testing.T) {
	vsi, err := RecommendVSI("", 2, 4)
	if err != nil {
		t.Fatal(err)
	}
	if vsi.MappingStatus != "fallback" || vsi.ResolvedCategory != "spec_consensus" || vsi.TargetProfile != "cxf-2x4" {
		t.Fatalf("unexpected spec-consensus recommendation: %+v", vsi)
	}
	if len(vsi.VSIOptions) != 6 {
		t.Fatalf("got %d VSI mapping options, want 6", len(vsi.VSIOptions))
	}
	for _, option := range vsi.VSIOptions {
		if option.Source.VCPUs != 2 || option.Source.RAMGB != 4 || option.Target.FlexProfile != "cxf-2x4" {
			t.Fatalf("incorrect VSI mapping option: %+v", option)
		}
	}
	encoded, err := json.Marshal(vsi)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "worksheet_row") {
		t.Fatalf("VSI mapping still exposes worksheet row: %s", encoded)
	}
}

func TestRecommendVSIForSizePicksSmallestFittingGeneralProfile(t *testing.T) {
	cases := []struct {
		vcpus, ramGB int
		want         string
	}{
		{3, 6, "cxf-4x8"},   // no Classic preset has 3 vCPU / 6 GB
		{1, 16, "mxf-2x16"}, // memory-heavy: fewest vCPU that carries the RAM
		{2, 2, "nxf-2x2"},
		{8, 32, "bxf-8x32"},
		{64, 512, "mxf-64x512"},
	}
	for _, tc := range cases {
		mapping, err := RecommendVSIForSize(tc.vcpus, tc.ramGB)
		if err != nil {
			t.Fatal(err)
		}
		if mapping.MappingStatus != "mapped" || mapping.TargetProfile != tc.want || mapping.TargetVCPUs < tc.vcpus || mapping.TargetRAMGB < tc.ramGB {
			t.Errorf("%d vCPU / %d GB: got %s (%s), want %s", tc.vcpus, tc.ramGB, mapping.TargetProfile, mapping.MappingStatus, tc.want)
		}
	}
}

func TestRecommendVSIForSizeLeavesUnknownOrOversizedUnresolved(t *testing.T) {
	for _, size := range [][2]int{{0, 4}, {4, 0}, {65, 64}, {8, 1024}} {
		mapping, err := RecommendVSIForSize(size[0], size[1])
		if err != nil {
			t.Fatal(err)
		}
		if mapping.MappingStatus != "unresolved" || mapping.TargetProfile != "" || mapping.Resolution == "" {
			t.Errorf("%v: expected unresolved with a reason, got %+v", size, mapping)
		}
	}
	catalog, _ := readCatalog()
	for _, target := range catalog.vsiTargets {
		if strings.HasPrefix(target.FlexProfile, "gx") {
			t.Fatalf("GPU profile %s must not be offered for size fitting", target.FlexProfile)
		}
	}
}
