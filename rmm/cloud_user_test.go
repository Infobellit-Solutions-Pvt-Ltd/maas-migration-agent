package rmm_test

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

	"github.com/abdul-manaf-2/maas-lite/rmm"
)

func lookupResponse(info string) string {
	return `{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{"info":` + info + `}}`
}

const readyRow = `{"name":"trial","provider":"CLOUD_PROVIDER_IBM_GEN2","datacenter":"us-south","state":"CLOUDUSER_STATE_READY","apikey":"never-expose-key","cloud":{"inventory":"never-expose-inventory"}}`

func TestShowCloudUserParsing(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		found, bad bool
	}{
		{name: "ready", body: lookupResponse(`[` + readyRow + `]`), found: true},
		{name: "empty", body: lookupResponse(`[]`)},
		{name: "exact name only", body: lookupResponse(`[ {"name":"trial-other"}, {"name":"TRIAL"} ]`)},
		{name: "different state", body: strings.Replace(lookupResponse(`[`+readyRow+`]`), "CLOUDUSER_STATE_READY", "CLOUDUSER_STATE_LOADING", 1), found: true},
		{name: "duplicate", body: lookupResponse(`[` + readyRow + `,` + readyRow + `]`), bad: true},
		{name: "wrong message", body: strings.Replace(lookupResponse(`[]`), "NTC_CLOUDUSER_SHOWN", "OTHER", 1), bad: true},
		{name: "missing info", body: `{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{}}`, bad: true},
		{name: "null info", body: lookupResponse(`null`), bad: true},
		{name: "object info", body: lookupResponse(`{}`), bad: true},
		{name: "missing state", body: lookupResponse(`[{"name":"trial","provider":"CLOUD_PROVIDER_IBM_GEN2","datacenter":"us-south"}]`), bad: true},
		{name: "invalid state type", body: lookupResponse(`[{"name":"trial","provider":"CLOUD_PROVIDER_IBM_GEN2","datacenter":"us-south","state":7}]`), bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, wrapped := range []bool{false, true} {
				server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					var command map[string]any
					_ = json.NewDecoder(req.Body).Decode(&command)
					if command["cmd"] == "auth user" {
						authResponse(w, false)
						return
					}
					if len(command) != 1 || command["cmd"] != "clouduser show" {
						t.Error("lookup must contain only the captured clouduser show command")
					}
					if wrapped {
						_ = json.NewEncoder(w).Encode(tc.body)
						return
					}
					_, _ = io.WriteString(w, tc.body)
				}))
				client := newTestClient(t, configForServer(t, server))
				observation, err := client.ShowCloudUser(context.Background(), "trial")
				server.Close()
				if tc.bad {
					if !errors.Is(err, rmm.ErrInvalidResponse) {
						t.Fatalf("ShowCloudUser()=%v, want invalid response", err)
					}
					continue
				}
				if err != nil || observation.Found != tc.found || observation.HTTPStatus != 200 {
					t.Fatalf("lookup result incorrect: found=%v, err=%v", observation.Found, err)
				}
				if observation.Found && (observation.Name != "trial" || observation.Region != "us-south" || observation.Provider != rmm.CloudUserProviderIBMGen2) {
					t.Fatal("selected metadata differs")
				}
				output, _ := json.Marshal(observation)
				if strings.Contains(string(output), "never-expose") {
					t.Fatal("lookup returned an API key or inventory")
				}
			}
		})
	}
}

func TestLookupResponseLimitIsSeparateFromCreation(t *testing.T) {
	for _, tc := range []struct {
		name string
		size int
		bad  bool
	}{
		{name: "larger than one MiB", size: 2 << 20},
		{name: "over sixteen MiB", size: 16 << 20, bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := strings.TrimSuffix(readyRow, "}") + `,"extra_inventory":"` + strings.Repeat("x", tc.size) + `"}`
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var input map[string]any
				_ = json.NewDecoder(req.Body).Decode(&input)
				if input["cmd"] == "auth user" {
					authResponse(w, false)
					return
				}
				_, _ = io.WriteString(w, lookupResponse(`[`+row+`]`))
			}))
			defer server.Close()
			client := newTestClient(t, configForServer(t, server))
			observation, err := client.ShowCloudUser(context.Background(), "trial")
			if tc.bad {
				if !errors.Is(err, rmm.ErrInvalidResponse) {
					t.Fatal("lookup accepted an oversized body")
				}
				return
			}
			if err != nil || !observation.Found {
				t.Fatal("lookup rejected a valid response larger than 1 MiB", err)
			}
			if _, err := client.CreateCloudUser(context.Background(), rmm.CloudUserInput{Name: "trial"}); !errors.Is(err, rmm.ErrInvalidResponse) {
				t.Fatal("creation unexpectedly inherited the larger lookup limit")
			}
		})
	}
}

func TestLookupReauthenticatesOnce(t *testing.T) {
	for _, alwaysReject := range []bool{false, true} {
		var authentications, lookups atomic.Int32
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			var input map[string]any
			_ = json.NewDecoder(req.Body).Decode(&input)
			if input["cmd"] == "auth user" {
				number := authentications.Add(1)
				_ = json.NewEncoder(w).Encode(map[string]any{"msgid": "RSP_AUTH_METHOD", "payload": map[string]string{"success": "AUTH_USER_SUCCESS", "msg": fmt.Sprintf("token%d", number)}})
				return
			}
			number := lookups.Add(1)
			if req.Header.Get("Authorization") != fmt.Sprintf("Token token%d", number) {
				t.Error("lookup reused an invalidated token")
			}
			if number == 1 || alwaysReject {
				w.WriteHeader(401)
				return
			}
			_, _ = io.WriteString(w, lookupResponse(`[`+readyRow+`]`))
		}))
		client := newTestClient(t, configForServer(t, server))
		observation, err := client.ShowCloudUser(context.Background(), "trial")
		server.Close()
		if authentications.Load() != 2 || lookups.Load() != 2 {
			t.Fatal("read lookup did not retry exactly once")
		}
		if alwaysReject {
			if !errors.Is(err, rmm.ErrHTTPStatus) {
				t.Fatal("second 401 was not returned")
			}
			continue
		}
		if err != nil || !observation.Found {
			t.Fatal("lookup failed after successful reauthentication", err)
		}
	}
}

func TestLookupCancellation(t *testing.T) {
	entered := make(chan struct{})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var input map[string]any
		_ = json.NewDecoder(req.Body).Decode(&input)
		if input["cmd"] == "auth user" {
			authResponse(w, false)
			return
		}
		close(entered)
		<-req.Context().Done()
	}))
	defer server.Close()
	client := newTestClient(t, configForServer(t, server))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := client.ShowCloudUser(ctx, "trial"); done <- err }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("lookup never reached server")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal("lookup lost cancellation", err)
	}
	if _, err := client.ShowCloudUser(context.Background(), " "); !errors.Is(err, rmm.ErrInvalidRequest) {
		t.Fatal("blank lookup name accepted")
	}
}
