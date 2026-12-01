package classic_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestHardwareProcessorFixtures(t *testing.T) {
	for _, tt := range []struct {
		name, fields, code string
		count              *int
		models             []string
	}{
		{name: "single", fields: `"processorCount":1,"processors":[{"id":11,"hardwareComponentModel":{"name":"Intel Xeon E5-2690 v4"}}]`, count: processorCount(1), models: []string{"Intel Xeon E5-2690 v4"}},
		{name: "dual reordered", fields: `"processorCount":2,"processors":[{"id":12,"hardwareComponentModel":{"name":"EPYC-7642-2.3GHz"}},{"id":11,"hardwareComponentModel":{"name":"EPYC-7642-2.3GHz"}}]`, count: processorCount(2), models: []string{"EPYC-7642-2.3GHz", "EPYC-7642-2.3GHz"}},
		{name: "missing", fields: `"processors":null`},
		{name: "unknown count", fields: `"processors":[{"id":11,"hardwareComponentModel":{"name":"Xeon"}}]`, models: []string{"Xeon"}},
		{name: "unknown model", fields: `"processorCount":1,"processors":[{"id":11}]`, count: processorCount(1), models: []string{""}},
		{name: "mixed models retained", fields: `"processorCount":2,"processors":[{"id":11,"hardwareComponentModel":{"name":"EPYC"}},{"id":12,"hardwareComponentModel":{"name":"Xeon"}}]`, count: processorCount(2), models: []string{"EPYC", "Xeon"}},
		{name: "count mismatch retained", fields: `"processorCount":2,"processors":[{"id":11}]`, count: processorCount(2), models: []string{""}},
		{name: "duplicate identities", fields: `"processorCount":2,"processors":[{"id":11},{"id":11}]`, code: "provider_identity_conflict"},
		{name: "missing identity", fields: `"processors":[{"hardwareComponentModel":{"name":"Xeon"}}]`, code: "provider_identity_conflict"},
		{name: "negative count", fields: `"processorCount":-1`, code: "provider_response_decode_failed"},
		{name: "malformed count", fields: `"processorCount":"secret"`, code: "provider_response_decode_failed"},
		{name: "malformed list", fields: `"processors":{}`, code: "provider_response_decode_failed"},
		{name: "control text", fields: `"processors":[{"id":11,"hardwareComponentModel":{"name":"secret\u001b"}}]`, code: "provider_response_decode_failed"},
		{name: "credential redaction", fields: `"processorCount":1,"processors":[{"id":11,"hardwareComponentModel":{"name":"Xeon-fixture-key"}}]`, count: processorCount(1), models: []string{"Xeon-[REDACTED]"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, "getHardware") {
					mask := r.URL.Query().Get("objectMask")
					if !strings.Contains(mask, "processorCount,processors[id,hardwareComponentModel[id,manufacturer,name,version]]") {
						t.Error("processor mask missing")
					}
					_, _ = w.Write([]byte(`[{"id":1,"accountId":77,` + tt.fields + `}]`))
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
			if tt.code != "" {
				if category.Complete || category.ErrorCode != tt.code || category.ErrorDescription == "" {
					t.Fatalf("category %+v", category)
				}
				return
			}
			if !category.Complete || len(result.Resources) != 1 {
				t.Fatalf("missing hardware: %+v", category)
			}
			hardware := result.Resources[0]
			if !reflect.DeepEqual(hardware.ProcessorCount, tt.count) {
				t.Fatal("unknown/observed count changed")
			}
			models := []string(nil)
			for _, p := range hardware.Processors {
				models = append(models, p.Model)
			}
			if !reflect.DeepEqual(models, tt.models) {
				t.Fatalf("models %v", models)
			}
			if len(hardware.Processors) > 0 && hardware.Processors[0].ID != "11" {
				t.Fatal("processor order not canonical")
			}
			data, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "fixture-key") {
				t.Fatal("credential leaked")
			}
		})
	}
}
func processorCount(value int) *int { return &value }

func TestHardwareProcessorPartialAndCancellation(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, "getHardware") {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		w.Header().Set("SoftLayer-Total-Items", "2")
		if r.URL.Query().Get("resultLimit") == "0,1" {
			_, _ = w.Write([]byte(`[{"id":1,"accountId":77,"processorCount":1,"processors":[{"id":11,"hardwareComponentModel":{"name":"Xeon"}}]}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":2,"accountId":77,"processors":[{"id":12},{"id":12}]}]`))
	}))
	defer server.Close()
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client(), PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	result, err := client.CollectInventory(t.Context(), 77, "fixture-key")
	if err != nil || len(result.Resources) != 1 || result.Resources[0].Processors[0].Model != "Xeon" || result.Categories[1].Complete {
		t.Fatal("partial processor facts lost", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.CollectInventory(ctx, 77, "fixture-key"); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
}
