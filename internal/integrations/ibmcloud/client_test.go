package ibmcloud_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/ibmcloud"
)

func TestServiceMetadataPaginationAndSecretRedaction(t *testing.T) {
	t.Parallel()
	var exchanges, pages atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/identity/token" {
			exchanges.Add(1)
			if r.Method != http.MethodPost || r.ParseForm() != nil || r.Form.Get("apikey") != "fixture-key" || r.Form.Get("grant_type") != "urn:ibm:params:oauth:grant-type:apikey" {
				t.Error("invalid IAM request")
			}
			_, _ = w.Write([]byte(`{"access_token":"fixture-token","token_type":"Bearer","refresh_token":"discard"}`))
			return
		}
		if r.URL.Path != "/v2/resource_instances" || r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer fixture-token" || strings.Contains(r.URL.RawQuery, "fixture-key") {
			t.Error("unexpected request")
		}
		page := pages.Add(1)
		next := "/v2/resource_instances?start=page-two"
		if page == 2 {
			next = ""
			if r.URL.Query().Get("start") != "page-two" {
				t.Error("cursor missing")
			}
		} else if r.URL.Query().Get("type") != "service_instance" {
			t.Error("missing service filter")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"rows_count": 1, "next_url": next, "resources": []map[string]any{{"guid": fmt.Sprintf("instance-%d", page), "crn": fmt.Sprintf("crn:v1:bluemix:public:cloud-object-storage:global:a/account:instance-%d::", page), "name": "service-fixture-key-fixture-token", "account_id": "account", "region_id": "global", "resource_id": "catalog-id", "type": "service_instance", "resource_group_id": "group", "state": "active", "parameters": map[string]any{"password": "provider-secret"}, "credentials": map[string]any{"apikey": "provider-secret"}}}})
	}))
	defer server.Close()
	client, err := ibmcloud.NewClient(ibmcloud.Config{IAMURL: server.URL + "/identity/token", BaseURL: server.URL, HTTPClient: server.Client(), PageSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	inventory, err := client.CollectInventory(t.Context(), "fixture-key")
	if err != nil || exchanges.Load() != 1 || pages.Load() != 2 || len(inventory.Resources) != 2 || !inventory.Categories[0].Complete {
		t.Fatalf("collection failed: %v", err)
	}
	for _, r := range inventory.Resources {
		if r.AccountID != 0 || r.DataCenter != "" || r.ManagedService.CloudAccountID != "account" || r.ManagedService.Region != "global" {
			t.Fatal("cloud account or location confused with Classic")
		}
	}
	data, _ := json.Marshal(inventory)
	for _, secret := range []string{"fixture-key", "fixture-token", "provider-secret", "refresh_token", "credentials", "parameters"} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("retained secret-bearing data: %s", secret)
		}
	}
}

func TestManagedServiceFailuresAndSafePartialResults(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, body, next string
		status           int
		want             error
		code             string
	}{
		{name: "unauthorized", status: 401, want: integrations.ErrCredentials, code: "credentials_rejected"},
		{name: "forbidden", status: 403, want: integrations.ErrPermission, code: "permission_denied"},
		{name: "rate limit", status: 429, want: integrations.ErrDependency, code: "provider_unavailable"},
		{name: "malformed", body: `{"resources":`, want: integrations.ErrDependency, code: "provider_response_decode_failed"},
		{name: "null", body: `{"resources":null}`, want: integrations.ErrDependency, code: "provider_response_decode_failed"},
		{name: "account mismatch", body: `{"resources":[{"guid":"x","crn":"crn-x","account_id":"other","resource_id":"catalog-id","type":"service_instance"}]}`, want: integrations.ErrDependency, code: "provider_identity_conflict"},
		{name: "external next", next: "https://example.invalid/v2/resource_instances?start=x", want: integrations.ErrDependency, code: "provider_pagination_invalid"},
		{name: "credential path", next: "/v2/resource_keys?start=x", want: integrations.ErrDependency, code: "provider_pagination_invalid"},
		{name: "scheme relative", next: "//example.invalid/v2/resource_instances?start=x", want: integrations.ErrDependency, code: "provider_pagination_invalid"},
		{name: "missing cursor", next: "/v2/resource_instances?limit=1", want: integrations.ErrDependency, code: "provider_pagination_invalid"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var requests atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/identity/token" {
					_, _ = w.Write([]byte(`{"access_token":"token","token_type":"Bearer"}`))
					return
				}
				request := requests.Add(1)
				if request == 1 {
					_, _ = w.Write([]byte(`{"resources":[{"guid":"first","crn":"crn-first","account_id":"account","resource_id":"catalog-id","type":"service_instance","region_id":"us-south"}],"next_url":"/v2/resource_instances?start=second"}`))
					return
				}
				if tt.status != 0 {
					w.WriteHeader(tt.status)
					_, _ = w.Write([]byte(`{"error":"fixture-secret"}`))
					return
				}
				if tt.next != "" {
					_ = json.NewEncoder(w).Encode(map[string]any{"resources": []map[string]string{{"guid": "second", "crn": "crn-second", "account_id": "account", "resource_id": "catalog-id", "type": "service_instance"}}, "next_url": tt.next})
					return
				}
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			client, err := ibmcloud.NewClient(ibmcloud.Config{IAMURL: server.URL + "/identity/token", BaseURL: server.URL, HTTPClient: server.Client(), PageSize: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			inventory, err := client.CollectInventory(t.Context(), "fixture-secret")
			if !errors.Is(err, tt.want) || inventory.Categories[0].Complete || inventory.Categories[0].ErrorCode != tt.code || len(inventory.Resources) == 0 {
				t.Fatalf("error=%v category=%+v", err, inventory.Categories[0])
			}
			if strings.Contains(err.Error(), "fixture-secret") {
				t.Fatal("unsafe diagnostics")
			}
			if requests.Load() != 2 {
				t.Fatal("retried or followed an unsafe URL")
			}
		})
	}
}

func TestManagedServiceLimitsCancellationAndTimeout(t *testing.T) {
	for _, mode := range []string{"cancel", "timeout", "body timeout", "limit", "oversized", "iam failure"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if mode == "timeout" || mode == "cancel" {
					_, _ = io.Copy(io.Discard, r.Body)
					if mode == "cancel" {
						cancel()
					}
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
					return
				}
				if mode == "iam failure" {
					w.WriteHeader(401)
					return
				}
				if r.URL.Path == "/identity/token" {
					_, _ = w.Write([]byte(`{"access_token":"token","token_type":"Bearer"}`))
					return
				}
				if mode == "body timeout" {
					_, _ = w.Write([]byte(`{"resources":[`))
					if flusher, ok := w.(http.Flusher); ok {
						flusher.Flush()
					}
					select {
					case <-r.Context().Done():
					case <-time.After(time.Second):
					}
					return
				}
				if mode == "oversized" {
					_, _ = w.Write([]byte(strings.Repeat(" ", (8<<20)+1)))
					return
				}
				_, _ = w.Write([]byte(`{"resources":[{"guid":"x","crn":"crn-x","account_id":"account","resource_id":"catalog-id","type":"service_instance"}],"next_url":"/v2/resource_instances?start=second"}`))
			}))
			defer server.Close()
			timeout := 5 * time.Second
			if mode == "timeout" || mode == "body timeout" {
				timeout = 100 * time.Millisecond
			}
			client, err := ibmcloud.NewClient(ibmcloud.Config{IAMURL: server.URL + "/identity/token", BaseURL: server.URL, HTTPClient: server.Client(), MaxPages: 1, Timeout: timeout})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, err = client.CollectInventory(ctx, "fixture-key")
			want := integrations.ErrLimit
			switch mode {
			case "cancel":
				want = context.Canceled
			case "timeout", "body timeout":
				want = context.DeadlineExceeded
			case "iam failure":
				want = integrations.ErrCredentials
			}
			if !errors.Is(err, want) {
				t.Fatalf("error=%v want=%v", err, want)
			}
			if calls.Load() > 2 {
				t.Fatal("unexpected replay")
			}
		})
	}
}

func TestConfigurationAndInvalidKey(t *testing.T) {
	for _, cfg := range []ibmcloud.Config{{BaseURL: "http://example.invalid"}, {IAMURL: "https://user:secret@example.invalid"}, {BaseURL: "https://example.invalid?x=y"}, {Timeout: -time.Second}, {PageSize: -1}, {MaxPages: -1}} {
		if _, err := ibmcloud.NewClient(cfg); !errors.Is(err, integrations.ErrInvalid) {
			t.Fatal("invalid configuration accepted")
		}
	}
	client, err := ibmcloud.NewClient(ibmcloud.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if _, err = client.CollectInventory(t.Context(), ""); !errors.Is(err, integrations.ErrInvalid) {
		t.Fatal("empty key accepted")
	}
}
