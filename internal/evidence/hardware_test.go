package evidence

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestHardwareMetadataCanonicalAndImmutable(t *testing.T) {
	input := processorInventory()
	input.Resources[0].Processors[0].Version = "7642"
	input.Resources[0].Hardware = &classic.HardwareDetails{
		Domain: "example.invalid", SerialNumber: "serial", OSReferenceCode: "OS",
		MemoryModules:            []classic.HardwareComponent{{ID: "14", Model: "DIMM"}, {ID: "13", Model: "DIMM"}},
		RAIDControllers:          []classic.HardwareComponent{{ID: "16", RAIDMode: "RAID1"}, {ID: "15", RAIDMode: "RAID0"}},
		NetworkInterfaces:        []classic.NetworkInterface{{ID: "18", Name: "eth"}, {ID: "17", Name: "eth"}},
		AllowedNetworkStorageIDs: []string{"20", "19"},
	}
	before, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(input)
	if err != nil || string(before) != string(after) {
		t.Fatal("Normalize mutated hardware metadata")
	}
	hash, err := Hash(77, canonical)
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(input.Resources[0].Hardware.MemoryModules)
	slices.Reverse(input.Resources[0].Hardware.RAIDControllers)
	slices.Reverse(input.Resources[0].Hardware.NetworkInterfaces)
	slices.Reverse(input.Resources[0].Hardware.AllowedNetworkStorageIDs)
	reordered, err := Normalize(t.Context(), input, 77)
	if err != nil {
		t.Fatal(err)
	}
	reorderedHash, err := Hash(77, reordered)
	if err != nil || reorderedHash != hash {
		t.Fatal("metadata ordering changed hash")
	}
	// Check the original order remains untouched by Normalize.
	var original classic.Inventory
	if json.Unmarshal(before, &original) != nil {
		t.Fatal("fixture")
	}
	if original.Resources[0].Hardware.MemoryModules[0].ID != "14" || canonical.Resources[0].Hardware.MemoryModules[0].ID != "13" {
		t.Fatal("canonical ordering missing")
	}
	canonical.Resources[0].Hardware.SerialNumber = "changed"
	if input.Resources[0].Hardware.SerialNumber != "serial" {
		t.Fatal("input aliased")
	}
	reordered.Resources[0].Processors[0].Version = "different version"
	changed, err := Hash(77, reordered)
	if err != nil || changed == hash {
		t.Fatal("version not hash bound")
	}
}

func TestInvalidHardwareSnapshots(t *testing.T) {
	for _, change := range []func(*classic.Resource){
		func(r *classic.Resource) {
			r.Hardware = &classic.HardwareDetails{MemoryModules: []classic.HardwareComponent{{ID: "0"}}}
		},
		func(r *classic.Resource) {
			r.Hardware = &classic.HardwareDetails{RAIDControllers: []classic.HardwareComponent{{ID: "11"}, {ID: "11"}}}
		},
		func(r *classic.Resource) { r.Processors[0].Version = "version\n" },
		func(r *classic.Resource) { r.Processors[0].ModelID = "-1" },
		func(r *classic.Resource) { r.Hardware = &classic.HardwareDetails{SerialNumber: "serial\u001b"} },
		func(r *classic.Resource) {
			r.Kind = "vm"
			r.Processors = nil
			r.ProcessorCount = nil
			r.Hardware = &classic.HardwareDetails{}
		},
	} {
		input := processorInventory()
		change(&input.Resources[0])
		if _, err := Normalize(t.Context(), input, 77); err == nil {
			t.Fatal("invalid metadata accepted")
		}
	}
}
