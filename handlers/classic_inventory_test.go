package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"

	"github.com/labstack/echo/v5"
)

type classicInventoryFunc func(context.Context, int, int) (models.ClassicInventoryPage, error)

func (f classicInventoryFunc) Close() {}

func (f classicInventoryFunc) List(ctx context.Context, limit, offset int) (models.ClassicInventoryPage, error) {
	return f(ctx, limit, offset)
}

func TestClassicListServers(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name          string
		query         string
		upstreamError error
		want          int
	}{
		{name: "empty account", want: http.StatusOK},
		{name: "invalid limit", query: "?limit=101", want: http.StatusBadRequest},
		{name: "negative offset", query: "?offset=-1", want: http.StatusBadRequest},
		{name: "duplicate limit", query: "?limit=1&limit=2", want: http.StatusBadRequest},
		{name: "duplicate offset", query: "?offset=1&offset=2", want: http.StatusBadRequest},
		{name: "offset overflow", query: "?offset=1000000001", want: http.StatusBadRequest},
		{name: "limit overflow", query: "?limit=9999999999999999999999999", want: http.StatusBadRequest},
		{name: "malformed encoding", query: "?limit=%zz", want: http.StatusBadRequest},
		{name: "empty limit", query: "?limit=", want: http.StatusBadRequest},
		{name: "upstream error", upstreamError: errors.New("secret-key upstream body"), want: http.StatusBadGateway},
		{name: "timeout", upstreamError: context.DeadlineExceeded, want: http.StatusGatewayTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			called := false
			inventory := classicInventoryFunc(func(ctx context.Context, limit, offset int) (models.ClassicInventoryPage, error) {
				called = true
				if _, ok := ctx.Deadline(); !ok {
					t.Error("List context has no deadline")
				}
				if limit != 50 || offset != 0 {
					t.Errorf("List pagination = %d,%d, want 50,0", limit, offset)
				}
				return models.ClassicInventoryPage{Servers: []models.ClassicServer{}, Limit: limit, Offset: offset}, tc.upstreamError
			})
			service, err := services.NewClassicInventoryService(classicHandlerCredentials{}, func(string) (services.ClassicInventoryReader, error) { return inventory, nil }, handlerSavedInventory{})
			if err != nil {
				t.Fatal(err)
			}
			e := echo.New()
			e.GET("/api/v1/classic/servers", NewClassicInventoryHandler(service).ListServers)
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/classic/servers?cloud_user_id=00000000-0000-4000-8000-000000000001"+strings.Replace(tc.query, "?", "&", 1), nil))
			if rec.Code != tc.want {
				t.Fatalf("GET %s = %d (%s), want %d", tc.query, rec.Code, rec.Body.String(), tc.want)
			}
			if tc.want == http.StatusBadRequest && called {
				t.Error("invalid pagination triggered upstream call")
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("missing no-store header")
			}
			if tc.want != http.StatusOK {
				var body map[string]any
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["message"] == nil || body["error"] != nil {
					t.Error("unexpected error envelope")
				}
			}
			if strings.Contains(rec.Body.String(), "secret-key") {
				t.Error("response exposed upstream error")
			}
			if tc.want == http.StatusOK {
				var body map[string]json.RawMessage
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if string(body["servers"]) != "[]" {
					t.Errorf("empty servers JSON = %s, want []", body["servers"])
				}
			}
		})
	}
}

type classicHandlerCredentials struct{}

func (classicHandlerCredentials) GetAPIKey(context.Context, string) (string, error) {
	return "key", nil
}

func TestClassicCloudUserParameter(t *testing.T) {
	for _, query := range []string{"", "?cloud_user_id=", "?cloud_user_id=bad", "?cloud_user_id=00000000-0000-4000-8000-000000000001&cloud_user_id=00000000-0000-4000-8000-000000000001"} {
		e := echo.New()
		e.GET("/api/v1/classic/servers", NewClassicInventoryHandler(nil).ListServers)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/classic/servers"+query, nil))
		if rec.Code != 400 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("invalid cloud user parameter accepted: %d", rec.Code)
		}
	}
}

type failingClassicCredentials struct{ err error }

func (f failingClassicCredentials) GetAPIKey(context.Context, string) (string, error) {
	return "", f.err
}
func TestClassicCredentialErrorMappings(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{{stores.ErrNotFound, 404}, {stores.ErrCredentialUnavailable, 409}, {stores.ErrCredentialDecryption, 409}, {errors.New("secret database failure"), 500}, {context.DeadlineExceeded, 504}} {
		service, err := services.NewClassicInventoryService(failingClassicCredentials{tc.err}, func(string) (services.ClassicInventoryReader, error) {
			t.Fatal("unexpected IBM request")
			return nil, nil
		}, handlerSavedInventory{})
		if err != nil {
			t.Fatal(err)
		}
		e := echo.New()
		e.GET("/api/v1/classic/servers", NewClassicInventoryHandler(service).ListServers)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/classic/servers?cloud_user_id=00000000-0000-4000-8000-000000000001", nil))
		if rec.Code != tc.status || strings.Contains(rec.Body.String(), "secret") {
			t.Fatalf("unsafe credential error mapping: %d %s", rec.Code, rec.Body.String())
		}
		if errors.Is(tc.err, stores.ErrCredentialDecryption) && !strings.Contains(rec.Body.String(), "administrator must recover") {
			t.Fatal("unreadable credential response did not explain recovery")
		}
	}
}

type handlerSavedInventory struct{}

func (handlerSavedInventory) ActiveCloudUser(context.Context, string) error { return nil }
func (handlerSavedInventory) GetPage(context.Context, string, int, int) (models.ClassicInventoryPage, error) {
	return models.ClassicInventoryPage{}, stores.ErrNotFound
}
func (handlerSavedInventory) GetSnapshot(context.Context, string, string) (models.ClassicInventoryPage, error) {
	return models.ClassicInventoryPage{}, stores.ErrNotFound
}
func (handlerSavedInventory) Replace(_ context.Context, _ string, p models.ClassicInventoryPage) (models.ClassicInventoryPage, error) {
	p.InventoryPageID = "00000000-0000-4000-8000-000000000001"
	p.FetchedAt = time.Now()
	return p, nil
}
