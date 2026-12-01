package discovery

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestProcessorRedactionAndPartialResults(t *testing.T) {
	for _, failure := range []error{nil, context.DeadlineExceeded} {
		agent, err := NewAgent(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		inventory := fixture()
		count := 1
		inventory.Resources = append(inventory.Resources, classic.Resource{Kind: "hardware", ID: "9", AccountID: 77, ProcessorCount: &count, Processors: []classic.Processor{{ID: "11", Model: "CPU-secret-key", Manufacturer: "maker-secret-key", Version: "version-secret-key"}}, Hardware: &classic.HardwareDetails{Domain: "domain-secret-key", SerialNumber: "serial-secret-key", ManufacturerSerialNumber: "manufacturer-secret-key", OSReferenceCode: "OS-secret-key", MemoryModules: []classic.HardwareComponent{{ID: "12", Model: "RAM-secret-key", Manufacturer: "maker-secret-key", Version: "version-secret-key"}}, RAIDControllers: []classic.HardwareComponent{{ID: "13", RAIDMode: "RAID-secret-key"}}, NetworkInterfaces: []classic.NetworkInterface{{ID: "14", Name: "eth-secret-key", MACAddress: "MAC-secret-key", PrimaryIP: "IP-secret-key", Status: "status-secret-key"}}}})
		for i := range inventory.Categories {
			if inventory.Categories[i].Kind == "hardware" {
				inventory.Categories[i].Count = 1
			}
		}
		client := &fakeClassic{inventory: inventory, collectionErr: failure}
		service, err := NewService(Dependencies{Classic: client, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Mode: evidence.Assisted, Timeout: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		result, err := service.Discover(t.Context(), "secret-key")
		if !errors.Is(err, failure) {
			t.Fatal(err)
		}
		data, err := json.Marshal(result)
		if err != nil || strings.Contains(string(data), "secret-key") {
			t.Fatal("processor credential redaction failed")
		}
		found := false
		for _, r := range result.Inventory.Resources {
			if r.Kind == "hardware" {
				found = true
				if *r.ProcessorCount != 1 || r.Processors[0].Model != "CPU-[REDACTED]" {
					t.Fatal("processor facts lost")
				}
			}
		}
		if !found || inventory.Resources[len(inventory.Resources)-1].Processors[0].Model != "CPU-secret-key" {
			t.Fatal("missing hardware or source mutated")
		}
	}
}
