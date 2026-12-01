package evidence

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func processorInventory() classic.Inventory {
	count := 2
	return classic.Inventory{Resources: []classic.Resource{{Kind: "hardware", ID: "1", AccountID: 77, ProcessorCount: &count, Processors: []classic.Processor{{ID: "12", Model: "EPYC-7642-2.3GHz"}, {ID: "11", Model: " EPYC-7642-2.3GHz "}}}}}
}
func TestCanonicalProcessorFacts(t *testing.T) {
	input := processorInventory()
	before, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	normalized, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	want, err := Hash(77, normalized)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.Resources[0].Processors[0].ID != "11" || normalized.Resources[0].Processors[0].Model != "EPYC-7642-2.3GHz" {
		t.Fatal("not canonical")
	}
	after, err := json.Marshal(input)
	if err != nil || string(before) != string(after) {
		t.Fatal("input mutated")
	}
	slices.Reverse(input.Resources[0].Processors)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			result, err := Normalize(t.Context(), input, 77)
			if err != nil {
				t.Error(err)
				return
			}
			hash, err := Hash(77, result)
			if err != nil || hash != want {
				t.Error("processor order changed hash")
			}
		})
	}
	wg.Wait()
	input.Resources[0].Processors[0].Model = "different observed model"
	changed, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := Hash(77, changed)
	if err != nil || hash == want {
		t.Fatal("models not hash-bound")
	}
}
func TestInvalidProcessorSnapshots(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*classic.Resource)
	}{
		{"negative count", func(r *classic.Resource) { negative := -1; r.ProcessorCount = &negative }},
		{"duplicate", func(r *classic.Resource) { r.Processors[1].ID = r.Processors[0].ID }},
		{"missing id", func(r *classic.Resource) { r.Processors[0].ID = "" }},
		{"nonpositive id", func(r *classic.Resource) { r.Processors[0].ID = "0" }},
		{"ambiguous numeric id", func(r *classic.Resource) { r.Processors[0].ID = "012" }},
		{"control", func(r *classic.Resource) { r.Processors[0].Model = "model\n" }},
		{"invalid UTF8", func(r *classic.Resource) { r.Processors[0].Model = "\xff" }},
		{"wrong kind", func(r *classic.Resource) { r.Kind = "vm" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			input := processorInventory()
			tt.change(&input.Resources[0])
			if _, err := Normalize(t.Context(), input, 77); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid processor facts accepted: %v", err)
			}
		})
	}
}
func TestOptionalProcessorsDoNotChangeDiscoveryAcceptance(t *testing.T) {
	input := completeFixture()
	baseline, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	_, review, err := Evaluate(t.Context(), 77, baseline, Autonomous)
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"", "EPYC"} {
		enriched := completeFixture()
		count := 3
		enriched.Resources[1].ProcessorCount = &count
		enriched.Resources[1].Processors = []classic.Processor{{ID: "11", Model: model}, {ID: "12", Model: "Xeon"}}
		canonical, err := Normalize(t.Context(), enriched, 77)
		if err != nil {
			t.Fatal(err)
		}
		_, after, err := Evaluate(t.Context(), 77, canonical, Autonomous)
		if err != nil || after.Status != review.Status {
			t.Fatal("new Discovery acceptance gate introduced", err)
		}
	}
	data, err := json.Marshal(baseline)
	if err != nil || strings.Contains(string(data), `"processors"`) || strings.Contains(string(data), `"processor_count"`) {
		t.Fatal("legacy snapshot wire shape changed")
	}
}
