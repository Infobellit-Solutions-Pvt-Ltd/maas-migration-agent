package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
	"github.com/labstack/echo/v5"
)

const precheckJSON = `{"inventory_page_id":"00000000-0000-4000-8000-000000000001","cloud_user_id":"00000000-0000-4000-8000-000000000001","targets":[{"server_type":"virtual","server_id":1,"expected_address":"203.0.113.1","os":"linux","username":"root","password":" exact secret "}]}`

type handlerPrecheckStore struct{ err error }

func (s handlerPrecheckStore) ActiveCloudUser(context.Context, string) error { return s.err }
func (s handlerPrecheckStore) GetSnapshot(context.Context, string, string) (models.ClassicInventoryPage, error) {
	id := 1
	ip := "203.0.113.1"
	return models.ClassicInventoryPage{Servers: []models.ClassicServer{{ID: &id, Type: "virtual", PublicIP: &ip}}}, nil
}

type handlerPrecheckProbe struct{}

func (handlerPrecheckProbe) Check(context.Context, utils.ConnectionTarget) (bool, error) {
	return false, errors.New("private secret source error")
}
func precheckHTTP(t *testing.T, service *services.ClassicPrecheckService, body, content string) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	e.POST("/prechecks", NewClassicPrecheckHandler(service).Run)
	req := httptest.NewRequest("POST", "/prechecks", strings.NewReader(body))
	req.Header.Set("Content-Type", content)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}
func TestPrecheckHTTPValidationAndDisabled(t *testing.T) {
	for _, tc := range []struct {
		body, content string
		status        int
	}{{precheckJSON, "application/json", 503}, {precheckJSON, "text/plain", 400}, {`{`, "application/json", 400}, {precheckJSON + ` {}`, "application/json", 400}, {strings.Replace(precheckJSON, `"os":"linux"`, `"os":"auto"`, 1), "application/json", 400}, {strings.Replace(precheckJSON, `"os":"linux"`, `"os":"linux","host":"127.0.0.1"`, 1), "application/json", 400}, {strings.Replace(precheckJSON, " exact secret ", strings.Repeat("x", 128*1024), 1), "application/json", 413}} {
		rec := precheckHTTP(t, nil, tc.body, tc.content)
		if rec.Code != tc.status || rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(rec.Body.String(), "secret") {
			t.Fatalf("precheck validation failed: %d %s", rec.Code, rec.Body.String())
		}
	}
}
func TestPrecheckHTTPErrorMappings(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{stores.ErrNotFound, 404}, {stores.ErrConflict, 409}, {errors.New("private secret db error"), 500}, {context.DeadlineExceeded, 504}, {nil, 200}} {
		service, err := services.NewClassicPrecheckService(handlerPrecheckStore{tc.err}, handlerPrecheckProbe{}, handlerPrecheckHistory{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		rec := precheckHTTP(t, service, precheckJSON, "application/json")
		if rec.Code != tc.status || strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "password") {
			t.Fatalf("unsafe mapping %d %s", rec.Code, rec.Body.String())
		}
		if tc.status == 200 {
			var result models.ClassicPrecheckResponse
			if json.Unmarshal(rec.Body.Bytes(), &result) != nil || len(result.Items) != 1 || result.Items[0].Status != "failed" {
				t.Fatal("incorrect result")
			}
		}
	}
}
func TestPrecheckTimeoutCarriesSanitizedStage(t *testing.T) {
	service, _ := services.NewClassicPrecheckService(handlerPrecheckStore{context.DeadlineExceeded}, handlerPrecheckProbe{}, handlerPrecheckHistory{}, nil)
	response := precheckHTTP(t, service, precheckJSON, "application/json")
	var body struct {
		Stage   string `json:"stage"`
		Message string `json:"message"`
	}
	if json.Unmarshal(response.Body.Bytes(), &body) != nil || response.Code != 504 || body.Stage != "batch" {
		t.Fatal("missing timeout stage")
	}
}

type handlerPrecheckHistory struct{}

func (handlerPrecheckHistory) Save(context.Context, models.SavedClassicPrecheckRun) error { return nil }
func (handlerPrecheckHistory) Read(context.Context, string, []models.ClassicServerReference) (models.SavedClassicPrechecks, error) {
	return models.SavedClassicPrechecks{Items: []models.SavedClassicPrecheckResult{}}, nil
}

type failingPrecheckSave struct{ handlerPrecheckHistory }

func (failingPrecheckSave) Save(context.Context, models.SavedClassicPrecheckRun) error {
	return errors.New("private secret persistence error")
}
func TestPrecheckCompletedButNotSaved(t *testing.T) {
	service, _ := services.NewClassicPrecheckService(handlerPrecheckStore{}, handlerPrecheckProbe{}, failingPrecheckSave{}, nil)
	rec := precheckHTTP(t, service, precheckJSON, "application/json")
	var response struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &response) != nil || rec.Code != 500 || response.Code != "precheck_results_not_saved" || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("unsafe persistence error %d %s", rec.Code, rec.Body.String())
	}
}
func TestSavedPrecheckHTTPValidationAndErrors(t *testing.T) {
	for _, tc := range []struct {
		query  string
		cause  error
		status int
	}{
		{"?cloud_user_id=00000000-0000-4000-8000-000000000001&inventory_page_id=00000000-0000-4000-8000-000000000002", nil, 200},
		{"", nil, 400},
		{"?cloud_user_id=bad&inventory_page_id=bad", nil, 400},
		{"?cloud_user_id=00000000-0000-4000-8000-000000000001&cloud_user_id=00000000-0000-4000-8000-000000000001&inventory_page_id=00000000-0000-4000-8000-000000000002", nil, 400},
		{"?cloud_user_id=00000000-0000-4000-8000-000000000001&inventory_page_id=00000000-0000-4000-8000-000000000002", stores.ErrNotFound, 404},
		{"?cloud_user_id=00000000-0000-4000-8000-000000000001&inventory_page_id=00000000-0000-4000-8000-000000000002", stores.ErrConflict, 409},
		{"?cloud_user_id=00000000-0000-4000-8000-000000000001&inventory_page_id=00000000-0000-4000-8000-000000000002", errors.New("private secret database error"), 500},
	} {
		service, _ := services.NewClassicPrecheckService(handlerPrecheckStore{tc.cause}, handlerPrecheckProbe{}, handlerPrecheckHistory{}, nil)
		e := echo.New()
		e.GET("/prechecks", NewClassicPrecheckHandler(service).Saved)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest("GET", "/prechecks"+tc.query, nil))
		if rec.Code != tc.status || rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(rec.Body.String(), "secret") {
			t.Fatalf("history mapping %d %s", rec.Code, rec.Body.String())
		}
		if tc.status == 200 && rec.Body.String() != "{\"latest_run\":null,\"items\":[]}\n" {
			t.Fatal("unexpected empty history", rec.Body.String())
		}
	}
}
