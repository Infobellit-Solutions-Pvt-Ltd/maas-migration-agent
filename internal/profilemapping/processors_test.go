package profilemapping

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/sourcedesign/drawio"
)

const observedModel = "EPYC-7642-2.3GHz"

func sourceFromDiscovery(t *testing.T, input discovery.Result) sourcedesign.Result {
	t.Helper()
	agent, err := sourcedesign.NewAgent(t.Context(), sourcedesign.AgentDependencies{Builder: sourcedesign.NewBuilder(), Renderer: drawio.NewRenderer()}, sourcedesign.AgentConfig{Mode: evidence.Assisted, Timeout: 30 * time.Second, MaxResources: 5000, MaxXMLBytes: 10 << 20})
	if err != nil {
		t.Fatal(err)
	}
	source, err := agent.Generate(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	return source
}
func inputWithProcessors(t *testing.T, processors []classic.Processor, count *int) Input {
	t.Helper()
	input := fixture(t)
	inventory := classic.Inventory{Resources: input.SourceDesign.Topology.Resources, Categories: input.SourceDesign.Topology.Categories}
	for i := range inventory.Resources {
		if inventory.Resources[i].Kind == "hardware" {
			inventory.Resources[i].Processors = processors
			inventory.Resources[i].ProcessorCount = count
		}
	}
	input.SourceDesign = sourceFromDiscovery(t, discovery.Result{AccountID: 77, Inventory: inventory})
	input.Facts = nil
	return input
}

func TestObservedAndSupplementalProcessorFacts(t *testing.T) {
	dual := []classic.Processor{{ID: "11", Model: observedModel}, {ID: "12", Model: observedModel}}
	for _, tt := range []struct {
		name       string
		processors []classic.Processor
		count      *int
		supplied   WorkloadFacts
		code       string
	}{
		{name: "observed", processors: dual, count: pointer(2), code: "fallback_review"},
		{name: "unknown model", processors: []classic.Processor{{ID: "11"}, {ID: "12"}}, count: pointer(2), code: "missing_processor_model"},
		{name: "unknown count", processors: dual, code: "missing_processor_count"},
		{name: "mixed", processors: []classic.Processor{{ID: "11", Model: observedModel}, {ID: "12", Model: "Xeon"}}, count: pointer(2), code: "mixed_processors"},
		{name: "mixed cannot override", processors: []classic.Processor{{ID: "11", Model: observedModel}, {ID: "12", Model: "Xeon"}}, count: pointer(2), supplied: WorkloadFacts{Processor: observedModel, ProcessorCount: 2}, code: "mixed_processors"},
		{name: "partial list", processors: dual[:1], count: pointer(2), code: "processor_count_mismatch"},
		{name: "partial cannot override", processors: dual[:1], count: pointer(2), supplied: WorkloadFacts{Processor: observedModel, ProcessorCount: 2}, code: "processor_count_mismatch"},
		{name: "zero reported count", processors: dual, count: pointer(0), code: "processor_count_mismatch"},
		{name: "fill count", processors: dual, supplied: WorkloadFacts{ProcessorCount: 2}, code: "fallback_review"},
		{name: "supplied count mismatch", processors: dual, supplied: WorkloadFacts{ProcessorCount: 3}, code: "processor_count_mismatch"},
		{name: "fill missing model", processors: []classic.Processor{{ID: "11"}, {ID: "12"}}, count: pointer(2), supplied: WorkloadFacts{Processor: observedModel}, code: "fallback_review"},
		{name: "fill one missing model", processors: []classic.Processor{{ID: "11", Model: observedModel}, {ID: "12"}}, count: pointer(2), supplied: WorkloadFacts{Processor: observedModel}, code: "fallback_review"},
		{name: "model conflict", processors: dual, count: pointer(2), supplied: WorkloadFacts{Processor: "Xeon"}, code: "supplemental_processor_conflict"},
		{name: "socket conflict", processors: dual, count: pointer(2), supplied: WorkloadFacts{ProcessorCount: 1}, code: "supplemental_processor_conflict"},
		{name: "legacy", supplied: WorkloadFacts{Processor: observedModel, ProcessorCount: 2}, code: "fallback_review"},
		{name: "missing legacy", code: "missing_processor"},
		{name: "fill legacy model", count: pointer(2), supplied: WorkloadFacts{Processor: observedModel}, code: "fallback_review"},
		{name: "unsupported observed", processors: []classic.Processor{{ID: "11", Model: "unknown cpu"}, {ID: "12", Model: "unknown cpu"}}, count: pointer(2), code: "processor_sku_missing"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := inputWithProcessors(t, tt.processors, tt.count)
			if tt.supplied != (WorkloadFacts{}) {
				supplied := tt.supplied
				supplied.ResourceKind = "hardware"
				supplied.ResourceID = "2"
				input.Facts = []WorkloadFacts{supplied}
			}
			before := encoded(t, input)
			result, err := newAgent(t, config()).Generate(t.Context(), input)
			if err != nil || !result.RequiresReview || !hasFinding(result, tt.code) {
				t.Fatalf("finding %s missing: %v %+v", tt.code, err, result.Findings)
			}
			row := result.Mappings[0]
			if tt.code == "fallback_review" {
				if row.Status() != "fallback" || row.Recommendation.Profile != "cx3d-128x320" || row.Resource.Source == nil || row.Resource.Source.Processor != observedModel || row.Resource.Source.ProcessorCount == nil || *row.Resource.Source.ProcessorCount != 2 {
					t.Fatalf("bad observed mapping %+v", row)
				}
			} else if row.Status() != "unresolved" || row.Recommendation != nil {
				t.Fatal("unsafe mapping", row)
			}
			if before != encoded(t, input) {
				t.Fatal("input mutated")
			}
		})
	}
}

// managedEmpty keeps the real Discovery service offline while reporting its own scope.
type managedEmpty struct{}

func (managedEmpty) CollectInventory(context.Context, string) (classic.Inventory, error) {
	return classic.Inventory{Categories: []classic.Category{{Kind: "managed_service", Complete: true}}}, nil
}

func TestCollectedProcessorsReachProfileMapping(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, key, ok := r.BasicAuth()
		if !ok || user != "apikey" || key != "fixture-key" {
			t.Error("credential boundary")
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "getObject.json"):
			_, _ = w.Write([]byte(`{"id":77}`))
		case strings.Contains(r.URL.Path, "getHardware"):
			_, _ = w.Write([]byte(`[{"id":2,"accountId":77,"processorPhysicalCoreAmount":96,"memoryCapacity":256,"processorCount":2,"processors":[{"id":12,"hardwareComponentModel":{"name":"EPYC-7642-2.3GHz"}},{"id":11,"hardwareComponentModel":{"id":91,"manufacturer":"AMD","name":"EPYC-7642-2.3GHz","version":"7642"}}],"domain":"example.invalid","serialNumber":"serial","memory":[{"id":13,"capacity":"16.5","hardwareComponentModel":{"name":"DIMM"}}],"raidControllers":[{"id":14,"raidMode":"RAID1"}],"networkComponents":[{"id":15,"name":"eth","port":0}],"allowedNetworkStorage":[{"id":16}]}]`))
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	}))
	defer server.Close()
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	analyzer, err := discovery.NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service, err := discovery.NewService(discovery.Dependencies{Classic: client, ManagedServices: managedEmpty{}, Analyzer: analyzer}, discovery.ServiceConfig{Mode: evidence.Assisted, Timeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	discovered, err := service.Discover(t.Context(), "fixture-key")
	if err != nil {
		t.Fatal(err)
	}
	source := sourceFromDiscovery(t, discovered)
	if !reflect.DeepEqual(source.Topology.Resources[0].Processors, discovered.Inventory.Resources[0].Processors) {
		t.Fatal("source design dropped processors")
	}
	if source.Topology.Resources[0].Hardware == nil || len(source.Topology.Resources[0].Hardware.MemoryModules) != 1 || len(source.Topology.Relationships) != 0 {
		t.Fatal("hardware metadata missing or storage access drawn as attachment")
	}
	result, err := newAgent(t, config()).Generate(t.Context(), Input{AccountID: 77, SourceDesign: source})
	if err != nil || len(result.Mappings) != 1 || result.Mappings[0].Status() == "unresolved" || result.Mappings[0].Resource.Source == nil || result.Mappings[0].Resource.Source.Processor != observedModel || len(result.Facts) != 0 {
		t.Fatalf("pipeline did not consume observed facts: %v %+v", err, result)
	}
	// Reordered components produce the same canonical input hash and diagram.
	slices.Reverse(discovered.Inventory.Resources[0].Processors)
	reordered := sourceFromDiscovery(t, discovered)
	again, err := newAgent(t, config()).Generate(t.Context(), Input{AccountID: 77, SourceDesign: reordered})
	if err != nil || encoded(t, again) != encoded(t, result) || source.Artifact.XML != reordered.Artifact.XML {
		t.Fatal("non-deterministic processor order", err)
	}
	// Processor metadata changes provenance, while diagram appearance stays the same.
	legacyData, err := json.Marshal(discovered)
	if err != nil {
		t.Fatal(err)
	}
	var legacy discovery.Result
	if err := json.Unmarshal(legacyData, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy.Inventory.Resources[0].Processors = nil
	legacy.Inventory.Resources[0].ProcessorCount = nil
	legacy.Inventory.Resources[0].Hardware = nil
	legacySource := sourceFromDiscovery(t, legacy)
	if legacySource.Artifact.XML != source.Artifact.XML || legacySource.InputHash == source.InputHash {
		t.Fatal("diagram changed or processor provenance was lost")
	}
	// Returned effective counts cannot mutate the snapshot.
	*result.Mappings[0].Resource.Source.ProcessorCount = 999
	if *source.Topology.Resources[0].ProcessorCount != 2 {
		t.Fatal("processor count alias escaped")
	}
	data, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "fixture-key") {
		t.Fatal("credential leaked")
	}
}
