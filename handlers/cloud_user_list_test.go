package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/handlers"
	"github.com/abdul-manaf-2/maas-lite/middlewares"
	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/labstack/echo/v5"
)

type cloudListStore struct {
	users []models.CloudUser
	err   error
	calls int
	ctx   context.Context
}

func (s *cloudListStore) ListActive(ctx context.Context) ([]models.CloudUser, error) {
	s.calls++
	s.ctx = ctx
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return s.users, s.err
}

func TestCloudUserListHTTP(t *testing.T) {
	now := time.Now().UTC()
	for _, kind := range []string{"unauthenticated", "invalid token", "empty", "saved", "database failure", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			store := &cloudListStore{}
			if kind == "saved" {
				store.users = []models.CloudUser{{ID: verifyID, Name: "Maaslatest", Provider: "ibm", Region: "us-south", RegistrationStatus: models.CloudUserRegistered, LastVerifiedAt: &now, CreatedAt: now, HasAPIKey: true}}
			}
			if kind == "database failure" {
				store.err = errors.New("password=private connection details")
			}
			service, err := services.NewCloudUserListService(store)
			if err != nil {
				t.Fatal(err)
			}
			e := echo.New()
			group := e.Group("/api/v1", middlewares.JWT(&trialDependencies{}))
			group.GET("/cloud-users", handlers.NewCloudUserListHandler(service).List)
			req := httptest.NewRequest("GET", "/api/v1/cloud-users", nil)
			if kind != "unauthenticated" {
				token := "valid-test-token"
				if kind == "invalid token" {
					token = "wrong"
				}
				req.Header.Set("Authorization", "Bearer "+token)
			}
			if kind == "cancelled" {
				ctx, cancel := context.WithCancel(req.Context())
				cancel()
				req = req.WithContext(ctx)
			}
			rec := httptest.NewRecorder()
			e.ServeHTTP(rec, req)
			want := 200
			if kind == "unauthenticated" || kind == "invalid token" {
				want = 401
			} else if kind == "database failure" || kind == "cancelled" {
				want = 500
			}
			if rec.Code != want {
				t.Fatalf("GET cloud-users(%s) status=%d, want %d", kind, rec.Code, want)
			}
			if want == 401 {
				if store.calls != 0 {
					t.Fatal("unauthorized list reached database")
				}
				return
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("list response is cacheable")
			}
			if strings.Contains(rec.Body.String(), "private") || strings.Contains(rec.Body.String(), "password") || strings.Contains(rec.Body.String(), "HasAPIKey") {
				t.Fatal("list response exposed private fields")
			}
			if want != 200 {
				return
			}
			var result map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if string(result["items"]) == "null" {
				t.Fatal("empty list must be []")
			}
			var rows []map[string]json.RawMessage
			if err := json.Unmarshal(result["items"], &rows); err != nil {
				t.Fatal(err)
			}
			if kind == "saved" {
				if len(rows) != 1 || len(rows[0]) != 7 {
					t.Fatalf("list item fields=%v", rows)
				}
				for _, field := range []string{"id", "name", "provider", "region", "registration_status", "last_verified_at", "created_at"} {
					if _, ok := rows[0][field]; !ok {
						t.Fatalf("missing field %s", field)
					}
				}
			} else if len(rows) != 0 {
				t.Fatal("empty store returned records")
			}
		})
	}
}
