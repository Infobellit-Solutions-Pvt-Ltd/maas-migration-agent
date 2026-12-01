package classic_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

func TestCollectionLimitsNeverClaimCompleteness(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, body, total string }{
		{"page limit", `[{"id":1,"accountId":77}]`, "2"},
		{"malformed response", `{"error":"secret-key"}`, ""},
		{"wrong account", `[{"id":1,"accountId":99}]`, "1"},
		{"empty inconsistent page", `[]`, "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				body := "[]"
				if strings.Contains(r.URL.Path, "getVirtualGuests") {
					body = tc.body
					if tc.total != "" {
						w.Header().Set("SoftLayer-Total-Items", tc.total)
					}
				}
				if _, err := io.WriteString(w, body); err != nil {
					t.Error(err)
				}
			}))
			t.Cleanup(server.Close)
			client, err := classic.NewClient(classic.Config{BaseURL: server.URL, PageSize: 1, MaxPages: 1, HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.Close)
			inv, err := client.CollectInventory(t.Context(), 77, "secret-key")
			if err != nil {
				t.Fatal(err)
			}
			if inv.Categories[0].Complete || inv.Categories[0].ErrorCode == "" {
				t.Fatalf("%s marked complete: %+v", tc.name, inv.Categories[0])
			}
			if !inv.Categories[1].Complete {
				t.Fatal("one failed category discarded independent successful reads")
			}
		})
	}
}

func TestCredentialRejectionAndCancellation(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(server.Close)
	client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	secret := "secret"
	if _, err := client.ValidateAccount(t.Context(), secret); !errors.Is(err, integrations.ErrCredentials) {
		t.Fatalf("rejected credentials = %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.ValidateAccount(ctx, secret); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request = %v", err)
	}
	if _, err := classic.NewClient(classic.Config{BaseURL: "http://untrusted"}); !errors.Is(err, integrations.ErrInvalid) {
		t.Fatal("client accepted an insecure production endpoint")
	}
}

func TestAccountProviderFaults(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		body string
		want error
	}{
		{"invalid API key", `{"code":"SoftLayer_Exception_User_Customer_Unauthorized","error":"Invalid API key."}`, integrations.ErrAPIKeyInvalid},
		{"unauthorized with private details", `{"code":"SoftLayer_Exception_User_Customer_Unauthorized","error":"secret-key"}`, integrations.ErrCredentials},
		{"identity link", `{"code":"SoftLayer_Exception","error":"Failed to exchange token"}`, integrations.ErrIdentityLink},
		{"access denied", `{"code":"SoftLayer_Exception_Public","error":"Access Denied. "}`, integrations.ErrCredentials},
		{"unknown fault", `{"code":"unknown-secret-key","error":"secret-key"}`, integrations.ErrDependency},
		{"non JSON", `<html>secret-key</html>`, integrations.ErrDependency},
		{"oversized fault", strings.Repeat("x", 16<<10) + `{"error":"Failed to exchange token"}`, integrations.ErrDependency},
		{"unrecognized code", `{"code":"other","error":"Failed to exchange token"}`, integrations.ErrDependency},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				if _, err := io.WriteString(w, tc.body); err != nil {
					t.Error(err)
				}
			}))
			t.Cleanup(server.Close)
			client, err := classic.NewClient(classic.Config{BaseURL: server.URL, HTTPClient: server.Client()})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(client.Close)
			_, err = client.ValidateAccount(t.Context(), "secret-key")
			if !errors.Is(err, tc.want) {
				t.Fatalf("ValidateAccount(%s) = %v, want %v", tc.name, err, tc.want)
			}
			if strings.Contains(err.Error(), "secret-key") {
				t.Fatal("ValidateAccount returned provider secrets")
			}
		})
	}
}
