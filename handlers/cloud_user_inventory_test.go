package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/abdul-manaf-2/maas-lite/handlers"
	"github.com/abdul-manaf-2/maas-lite/middlewares"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/labstack/echo/v5"
)

type handlerInventoryReader struct{ dependencies *trialDependencies }

func (r handlerInventoryReader) ShowCloudUserInventory(ctx context.Context, name string) (rmm.CloudUserInventory, error) {
	r.dependencies.lookups++
	return rmm.CloudUserInventory{Observation: r.dependencies.observation, ResourceGroups: []string{"group"}, Regions: []rmm.ProvisioningRegion{{Name: "region", Zones: []string{}, Images: []string{}, VSIProfiles: []string{}, VPCs: []rmm.ProvisioningVPC{}}}}, r.dependencies.lookupErr
}

func TestCloudUserProvisioningOptionsHTTP(t *testing.T) {
	for _, kind := range []string{"ready", "unauthenticated", "bad token", "invalid ID", "missing local", "archived", "missing remote", "provider", "region", "not ready", "upstream", "timeout", "cancelled", "disabled"} {
		t.Run(kind, func(t *testing.T) {
			d := verificationDependencies()
			before := *d.user
			id, token, status := verifyID, "valid-test-token", 200
			switch kind {
			case "unauthenticated":
				token = ""
				status = 401
			case "bad token":
				token = "bad"
				status = 401
			case "invalid ID":
				id = "bad"
				status = 400
			case "missing local":
				id = "00000000-0000-4000-8000-000000009999"
				status = 404
			case "archived":
				d.user.ArchivedAt = &d.user.UpdatedAt
				before = *d.user
				status = 404
			case "missing remote":
				d.observation.Found = false
				status = 409
			case "provider":
				d.observation.Provider = "OTHER"
				status = 409
			case "region":
				d.observation.Region = "OTHER"
				status = 409
			case "not ready":
				d.observation.State = "LOADING"
				status = 409
			case "upstream":
				d.lookupErr = errors.New("secret upstream response")
				status = 502
			case "timeout":
				d.lookupErr = context.DeadlineExceeded
				status = 504
			case "cancelled":
				d.lookupErr = context.Canceled
				status = 502
			case "disabled":
				status = 503
			}
			var service *services.CloudUserInventoryService
			if kind != "disabled" {
				var err error
				service, err = services.NewCloudUserInventoryService(d, handlerInventoryReader{d}, services.CloudUserServiceConfig{})
				if err != nil {
					t.Fatal(err)
				}
			}
			e := echo.New()
			e.Group("/api/v1", middlewares.JWT(d)).GET("/cloud-users/:id/provisioning-options", handlers.NewCloudUserInventoryHandler(service).ProvisioningOptions)
			req := httptest.NewRequest("GET", "/api/v1/cloud-users/"+id+"/provisioning-options", nil)
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			if rec.Code != status {
				t.Fatalf("GET provisioning-options status=%d, want %d", rec.Code, status)
			}
			if status != 401 && rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("inventory response lacks no-store")
			}
			if d.creates != 0 || d.submissions != 0 || !reflect.DeepEqual(before, *d.user) {
				t.Fatal("GET inventory changed local or remote configuration")
			}
			for _, secret := range []string{"secret", "api_key", "password", "token"} {
				if strings.Contains(rec.Body.String(), secret) {
					t.Fatalf("response exposed %q", secret)
				}
			}
			if status == 200 {
				var result services.CloudUserProvisioningOptions
				if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.CloudUserID != verifyID || len(result.Regions) != 1 || len(result.ResourceGroups) != 1 {
					t.Fatalf("unexpected inventory response: %s", rec.Body.String())
				}
			}
			if status == 401 || status == 400 || status == 404 || status == 503 {
				if d.lookups != 0 {
					t.Fatal("rejected request reached RMM")
				}
			}
		})
	}
}
