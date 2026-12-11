package profilemapping

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestExactProcessorVersions(t *testing.T) {
	for _, tt := range []struct{ name, model, version, code, source string }{
		{"family version", "Xeon-Cascade-Lake", "4210", "", "XEON4210"},
		{"full version", "Xeon-Cascade-Lake", "Intel Xeon 4210", "", "XEON4210"},
		{"explicit name", "XEON-4210-Cascade-Lake", "", "", "XEON-4210-Cascade-Lake"},
		{"matching name version", "XEON-4210-Cascade-Lake", "4210", "", "XEON-4210-Cascade-Lake"},
		{"contradiction", "XEON-4210-Cascade-Lake", "5218", "processor_identity_conflict", ""},
		{"cross family", "Xeon-Cascade-Lake", "AMD EPYC 7642", "processor_identity_conflict", ""},
		{"family only", "Xeon-Cascade-Lake", "", "processor_sku_missing", ""},
		{"unknown version", "Xeon-Cascade-Lake", "not-a-sku", "unsupported_processor_identity", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cpu, memory, count := 10, 64*1024, 1
			source := sourceFromDiscovery(t, discovery.Result{AccountID: 77, Inventory: classic.Inventory{Resources: []classic.Resource{{Kind: "hardware", ID: "1", AccountID: 77, CPU: &cpu, MemoryMB: &memory, ProcessorCount: &count, Processors: []classic.Processor{{ID: "11", Model: tt.model, Version: tt.version}}}}}})
			result, err := newAgent(t, config()).Generate(t.Context(), Input{AccountID: 77, SourceDesign: source})
			if err != nil {
				t.Fatal(err)
			}
			row := result.Mappings[0]
			if tt.code != "" {
				if row.Status() != "unresolved" || !hasFinding(result, tt.code) {
					t.Fatalf("expected %s: %+v", tt.code, result)
				}
				return
			}
			if row.Resource.Source == nil || row.Resource.Source.Processor != tt.source || row.Status() != "fallback" || row.Recommendation.Profile != "bxf-16x64" || !result.RequiresReview {
				t.Fatalf("incorrect exact-SKU proposal: %+v", row)
			}
		})
	}
}

func TestCoffeeLakeESeriesVersion(t *testing.T) {
	cpu, memory, count := 4, 32*1024, 1
	source := sourceFromDiscovery(t, discovery.Result{AccountID: 77, Inventory: classic.Inventory{Resources: []classic.Resource{{Kind: "hardware", ID: "1", AccountID: 77, CPU: &cpu, MemoryMB: &memory, ProcessorCount: &count, Processors: []classic.Processor{{ID: "11", Model: "Xeon-CoffeeLake", Version: "E-2174G-Quadcore"}}}}}})
	result, err := newAgent(t, config()).Generate(t.Context(), Input{AccountID: 77, SourceDesign: source})
	if err != nil || len(result.Mappings) != 1 {
		t.Fatal(err)
	}
	row := result.Mappings[0]
	if row.Status() == "unresolved" || row.Resource.Source == nil || row.Resource.Source.Processor != "XEONE2174G" || row.Recommendation == nil || row.Recommendation.Profile != "bx3d-8x40" || !result.RequiresReview {
		t.Fatalf("E-series version unresolved: %+v", row)
	}
}
