package handlers_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abdul-manaf-2/maas-lite/handlers"
	"github.com/abdul-manaf-2/maas-lite/middlewares"
	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/labstack/echo/v5"
)

type workflowHandlerRepo struct {
	services.MigrationWorkflowRepository
}

func (workflowHandlerRepo) Summary(context.Context, string) (models.DashboardSummary, error) {
	return models.DashboardSummary{SavedServers: 4, Migrations: 2, Recent: []models.MigrationDetail{}}, nil
}
func (workflowHandlerRepo) ByRequestKey(context.Context, string) (models.MigrationDetail, error) {
	return models.MigrationDetail{}, stores.ErrNotFound
}
func (workflowHandlerRepo) Get(context.Context, string) (models.MigrationDetail, error) {
	return models.MigrationDetail{}, stores.ErrNotFound
}
func (workflowHandlerRepo) List(context.Context, string, int, int) ([]models.MigrationDetail, error) {
	return []models.MigrationDetail{}, nil
}

type workflowHandlerCloud struct{}

func (workflowHandlerCloud) Get(context.Context, string) (*models.CloudUser, error) {
	return nil, stores.ErrNotFound
}

type workflowToken struct{}

func (workflowToken) ValidateToken(token string) (string, error) {
	if token != "valid" {
		return "", stores.ErrInvalidInput
	}
	return "00000000-0000-4000-8000-000000008802", nil
}
func TestMigrationRoutesJWTValidationAndSanitizedResponses(t *testing.T) {
	service, err := services.NewMigrationWorkflowService(services.MigrationWorkflowDependencies{Store: workflowHandlerRepo{}, Clouds: workflowHandlerCloud{}})
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	handlers.NewMigrationWorkflowHandler(service).Register(e.Group("/api/v1", middlewares.JWT(workflowToken{})))
	body := `{"cloud_user_id":"00000000-0000-4000-8000-000000008801","inventory_page_id":"00000000-0000-4000-8000-000000008802","precheck_run_id":"00000000-0000-4000-8000-000000008803","server_type":"virtual","server_id":1,"source_username":"root","expected_address":"10.0.0.1","source_port":2222,"target_mode":"autoprovision","target_name":"target","region":"us-south","vpc":"vpc"}`
	for _, tc := range []struct {
		name, method, path, body, token, key string
		want                                 int
	}{
		{name: "JWT", method: "GET", path: "/api/v1/dashboard?cloud_user_id=00000000-0000-4000-8000-000000008801", want: 401},
		{name: "summary", method: "GET", path: "/api/v1/dashboard?cloud_user_id=00000000-0000-4000-8000-000000008801", token: "valid", want: 200},
		{name: "repeat query", method: "GET", path: "/api/v1/dashboard?cloud_user_id=x&cloud_user_id=y", token: "valid", want: 400},
		{name: "bad id", method: "GET", path: "/api/v1/migrations/invalid", token: "valid", want: 400},
		{name: "missing", method: "GET", path: "/api/v1/migrations/00000000-0000-4000-8000-000000008801", token: "valid", want: 404},
		{name: "missing idempotency", method: "POST", path: "/api/v1/migrations", body: body, token: "valid", want: 400},
		{name: "disabled", method: "POST", path: "/api/v1/migrations", body: body, token: "valid", key: "key", want: 503},
		{name: "unknown secret field", method: "POST", path: "/api/v1/migrations", body: strings.TrimSuffix(body, "}") + `,"password":"never echo"}`, token: "valid", key: "key", want: 400},
		{name: "oversized", method: "POST", path: "/api/v1/migrations", body: `{"source_username":"` + strings.Repeat("x", 17000) + `"}`, token: "valid", key: "key", want: 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			if tc.key != "" {
				req.Header.Set("Idempotency-Key", tc.key)
			}
			recorder := httptest.NewRecorder()
			e.ServeHTTP(recorder, req)
			if recorder.Code != tc.want {
				t.Fatalf("%s = %d %s, want %d", tc.path, recorder.Code, recorder.Body, tc.want)
			}
			if strings.Contains(recorder.Body.String(), "never echo") {
				t.Fatal("secret echoed")
			}
			if tc.want != 401 && recorder.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing no-store")
			}
		})
	}
}
