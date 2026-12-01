package classic_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

const fullHardware = `[{"id":1,"accountId":77,"domain":"example.invalid","serialNumber":"serial-fixture-key","manufacturerSerialNumber":"manufacturer-fixture-key","operatingSystemReferenceCode":"OS-fixture-key","processorPhysicalCoreAmount":10,"memoryCapacity":64,"processorCount":1,"processors":[{"id":11,"hardwareComponentModel":{"id":91,"manufacturer":"Intel","name":"Xeon-Cascade-Lake","version":"4210"}}],"memory":[{"id":12,"capacity":"16.5","hardwareComponentModel":{"id":92,"name":"DIMM-fixture-key","manufacturer":"Memory","version":"v1","capacity":32}}],"hardDrives":[{"id":13,"capacity":"1000.25","hardwareComponentModel":{"id":93,"name":"SSD-fixture-key","manufacturer":"Disk","version":"v2","capacity":"960"}}],"raidControllers":[{"id":14,"raidMode":"RAID1","hardwareComponentModel":{"id":94,"name":"RAID-fixture-key","manufacturer":"RAID","version":"v3"}}],"networkComponents":[{"id":15,"name":"eth","port":0,"macAddress":"02:00:00:00:00:01","primaryIpAddress":"192.0.2.10","status":"ACTIVE","speed":1000,"maxSpeed":10000,"networkVlanId":16}],"allowedNetworkStorage":[{"id":17}]}]`

func TestFullHardwareCollection(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "getHardware") {
			mask := r.URL.Query().Get("objectMask")
			for _, field := range []string{"domain", "serialNumber", "manufacturerSerialNumber", "operatingSystemReferenceCode", "processors[id,hardwareComponentModel[id,manufacturer,name,version]]", "memory[id,capacity,hardwareComponentModel[", "raidControllers[id,raidMode,hardwareComponentModel[", "networkComponents[id,name,port,macAddress,primaryIpAddress,status,speed,maxSpeed,networkVlanId]", "allowedNetworkStorage[id]", "hardDrives[id,capacity,hardwareComponentModel["} {
				if !strings.Contains(mask, field) {
					t.Errorf("missing mask field %s", field)
				}
			}
			for _, forbidden := range []string{"password", "remoteManagementAccounts", "notes", "subnets"} {
				if strings.Contains(mask, forbidden) {
					t.Errorf("unsafe mask field %s", forbidden)
				}
			}
			_, _ = w.Write([]byte(fullHardware))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CollectInventory(t.Context(), 77, "fixture-key")
	if err != nil {
		t.Fatal(err)
	}
	if !result.Categories[1].Complete || len(result.Resources) != 1 {
		t.Fatal("hardware missing")
	}
	r := result.Resources[0]
	h := r.Hardware
	if h == nil || h.Domain != "example.invalid" || *h.MemoryCapacityGB != 64 || h.SerialNumber != "serial-[REDACTED]" || h.OSReferenceCode != "OS-[REDACTED]" {
		t.Fatalf("hardware details lost: %+v", h)
	}
	if r.Processors[0].Model != "Xeon-Cascade-Lake" || r.Processors[0].Version != "4210" || r.Processors[0].ModelID != "91" || r.Processors[0].Manufacturer != "Intel" {
		t.Fatal("CPU identity missing")
	}
	if *h.MemoryModules[0].Capacity != 16.5 || *h.MemoryModules[0].ModelCapacity != 32 {
		t.Fatal("module observations collapsed")
	}
	if *r.Disks[0].CapacityGB != 960 || *r.Disks[0].ReportedCapacity != 1000.25 || r.Disks[0].ModelID != "93" {
		t.Fatal("disk observations collapsed")
	}
	if h.RAIDControllers[0].RAIDMode != "RAID1" || *h.NetworkInterfaces[0].Port != 0 || *h.NetworkInterfaces[0].SpeedMbps != 1000 || h.NetworkInterfaces[0].VLANID != "16" || h.AllowedNetworkStorageIDs[0] != "17" {
		t.Fatal("relationships lost")
	}
	if len(r.Attachments) != 0 || len(r.StorageVolumeIDs) != 0 {
		t.Fatal("storage access treated as attachment")
	}
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "fixture-key") {
		t.Fatal("hardware credentials leaked")
	}
}

func TestMalformedHardwareMetadata(t *testing.T) {
	for _, fields := range []string{
		`"memory":[{"id":0}]`,
		`"memory":[{"id":12},{"id":12}]`,
		`"raidControllers":[{"id":14,"raidMode":"bad\nmode"}]`,
		`"networkComponents":[{"id":15,"speed":-1}]`,
		`"networkComponents":[{"id":15},{"id":15}]`,
		`"allowedNetworkStorage":[{"id":0}]`,
		`"processors":[{"id":11,"hardwareComponentModel":{"id":-1}}]`,
		`"processors":[{"id":11,"hardwareComponentModel":{"version":"bad\u001b"}}]`,
		`"hardDrives":[{"id":13,"capacity":"bad"}]`,
		`"hardDrives":[{"id":13},{"id":13}]`,
	} {
		t.Run(fields, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "getHardware") {
					_, _ = w.Write([]byte(`[{"id":1,"accountId":77,` + fields + `}]`))
					return
				}
				_, _ = w.Write([]byte(`[]`))
			}))
			defer server.Close()
			client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			result, err := client.CollectInventory(t.Context(), 77, "fixture-key")
			if err != nil {
				t.Fatal(err)
			}
			category := result.Categories[1]
			if category.Complete || category.ErrorCode == "" || category.ErrorDescription == "" || len(result.Resources) != 0 {
				t.Fatal("malformed metadata accepted")
			}
		})
	}
}
