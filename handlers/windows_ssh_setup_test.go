package handlers

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/labstack/echo/v5"
)

type windowsHandlerHistory struct{}

func (windowsHandlerHistory) Append(context.Context, models.WindowsSSHSetup) error { return nil }
func (windowsHandlerHistory) List(context.Context, string, []models.ClassicServerReference) ([]models.WindowsSSHSetup, error) {
	return []models.WindowsSSHSetup{}, nil
}

func TestWindowsSSHSetupHTTPValidationAndDisabledReads(t *testing.T) {
	s := services.NewWindowsSSHSetupService(handlerSavedInventory{}, windowsHandlerHistory{}, nil)
	e := echo.New()
	NewWindowsSSHSetupHandler(s).Register(e.Group("/api/v1"))
	for _, tc := range []struct {
		method, path, body, content string
		want                        int
	}{
		{"GET", "/api/v1/classic/windows-ssh-setups", "", "", 400},
		{"GET", "/api/v1/classic/windows-ssh-setups?cloud_user_id=bad&inventory_page_id=bad", "", "", 400},
		{"POST", "/api/v1/classic/windows-ssh-setups", "{}", "text/plain", 415},
		{"POST", "/api/v1/classic/windows-ssh-setups", "{", "application/json", 400},
		{"POST", "/api/v1/classic/windows-ssh-setups", `{"password":"private-secret","unknown":true}`, "application/json", 400},
		{"POST", "/api/v1/classic/windows-ssh-setups", `{"password":"` + strings.Repeat("x", 17000) + `"}`, "application/json", 413},
		{"POST", "/api/v1/classic/windows-ssh-setups", `{} {}`, "application/json", 400},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", tc.content)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" || strings.Contains(rec.Body.String(), "private-secret") {
			t.Fatalf("%s returned unsafe status %d, want %d", tc.method, rec.Code, tc.want)
		}
	}
}
