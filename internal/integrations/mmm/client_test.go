package mmm_test

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/mmm"
	"go.uber.org/goleak"
)

const authResponse = `{"msgid":"RSP_AUTH_METHOD","payload":{"success":"AUTH_USER_SUCCESS","msg":"private-session"}}`
const readyResponse = `{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{"info":[{"name":"trial","provider":"CLOUD_PROVIDER_IBM_GEN2","datacenter":"us-south","state":"CLOUDUSER_STATE_READY","apikey":"private-api-key"}]}}`

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func testClient(t *testing.T, handler http.HandlerFunc, timeout time.Duration) *mmm.Client {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	client, err := mmm.NewClient(mmm.Config{Endpoint: server.URL + "/rackware/api/v2/", Username: "operator", Password: "private-password", CAFile: ca, Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func readCommand(t *testing.T, r *http.Request) string {
	t.Helper()
	var command struct{ Cmd string }
	if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
		t.Error("could not decode RackWare command")
	}
	return command.Cmd
}

func TestCloudUserCommandsAndConcurrentSessionReuse(t *testing.T) {
	t.Parallel()
	var authentications atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/rackware/api/v2/" || r.Header.Get("Content-Type") != "application/json" || r.URL.RawQuery != "" {
			t.Error("incorrect command endpoint, method, or content type")
		}
		var cmd struct {
			Cmd, Name string
			Args      map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&cmd); err != nil {
			t.Error("could not decode command")
		}
		if cmd.Cmd == "auth user" {
			authentications.Add(1)
			if cmd.Args["--user"] != "operator" || cmd.Args["--password"] != "private-password" || r.Header.Get("Authorization") != "" {
				t.Error("incorrect appliance authentication")
			}
			_, _ = io.WriteString(w, authResponse)
			return
		}
		if r.Header.Get("Authorization") != "Token private-session" {
			t.Error("command did not use the cached session token")
		}
		switch cmd.Cmd {
		case "clouduser add":
			if cmd.Name != "trial" || len(cmd.Args) != 3 || cmd.Args["-p"] != "ibmgen2" || cmd.Args["--region"] != "us-south" || cmd.Args["--apikey"] != "private-api-key" {
				t.Error("incorrect clouduser add arguments")
			}
			_, _ = io.WriteString(w, `{"msgid":"creation-received","payload":{"message":"private-api-key"}}`)
		case "clouduser show":
			if cmd.Name != "" || len(cmd.Args) != 0 {
				t.Error("clouduser show must use the captured list command")
			}
			_, _ = io.WriteString(w, readyResponse)
		default:
			t.Error("unexpected RackWare command")
		}
	}, 0)
	var calls sync.WaitGroup
	for range 8 {
		calls.Go(func() {
			result, err := client.ShowCloudUser(t.Context(), "trial")
			if err != nil || !result.Found || result.State != "CLOUDUSER_STATE_READY" {
				t.Error("concurrent lookup did not return ready metadata")
			}
			data, err := json.Marshal(result)
			if err != nil || strings.Contains(string(data), "private-") {
				t.Error("lookup returned credentials")
			}
		})
	}
	calls.Wait()
	err := client.CreateCloudUser(t.Context(), mmm.RegisterInput{Name: "trial", Region: "us-south", APIKey: "private-api-key"})
	if err != nil || authentications.Load() != 1 {
		t.Fatal("create or concurrent session caching failed")
	}
}

func TestLookupRefreshesExpiredSessionOnce(t *testing.T) {
	t.Parallel()
	for _, expiredStatus := range []int{http.StatusBadRequest, http.StatusUnauthorized} {
		t.Run(http.StatusText(expiredStatus), func(t *testing.T) {
			t.Parallel()
			var authentications, lookups atomic.Int32
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if readCommand(t, r) == "auth user" {
					authentications.Add(1)
					_, _ = io.WriteString(w, authResponse)
					return
				}
				if lookups.Add(1) == 1 {
					w.WriteHeader(expiredStatus)
					_, _ = io.WriteString(w, "private-session")
					return
				}
				_, _ = io.WriteString(w, readyResponse)
			}, 0)
			result, err := client.ShowCloudUser(t.Context(), "trial")
			if err != nil || !result.Found || authentications.Load() != 2 || lookups.Load() != 2 {
				t.Fatal("lookup did not refresh the session exactly once")
			}
		})
	}
}

func TestCreateFailureIsSafeAndNeverReplayed(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			var creations atomic.Int32
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if readCommand(t, r) == "auth user" {
					_, _ = io.WriteString(w, authResponse)
					return
				}
				creations.Add(1)
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"error":"private-api-key private-password private-session"}`)
			}, 0)
			err := client.CreateCloudUser(t.Context(), mmm.RegisterInput{Name: "trial", Region: "us-south", APIKey: "private-api-key"})
			want := integrations.ErrDependency
			if status == http.StatusForbidden {
				want = integrations.ErrPermission
			}
			if !errors.Is(err, want) || creations.Load() != 1 {
				t.Fatal("create failure lost its status/category or repeated submission")
			}
			if strings.Contains(err.Error(), "private-") {
				t.Fatal("create failure exposed provider content or credentials")
			}
		})
	}
}

func TestLookupRejectsMalformedAndOversizedResponses(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`not JSON`,
		`{"msgid":"wrong","payload":{"info":[]}}`,
		`{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{}}`,
		`{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{"info":[{"name":"trial","provider":true}]}}`,
		strings.Repeat("x", (16<<20)+1),
	} {
		t.Run("malformed lookup", func(t *testing.T) {
			t.Parallel()
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if readCommand(t, r) == "auth user" {
					_, _ = io.WriteString(w, authResponse)
					return
				}
				_, _ = io.WriteString(w, body)
			}, 0)
			result, err := client.ShowCloudUser(t.Context(), "trial")
			if !errors.Is(err, integrations.ErrDependency) || result.Found {
				t.Fatal("malformed lookup returned valid metadata")
			}
		})
	}
}

func TestRequestCancellationAndTimeout(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var creations atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if readCommand(t, r) == "auth user" {
			_, _ = io.WriteString(w, authResponse)
			return
		}
		creations.Add(1)
		<-release
	}, 100*time.Millisecond)
	t.Cleanup(func() { close(release) })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	input := mmm.RegisterInput{Name: "trial", Region: "us-south", APIKey: "private-api-key"}
	if err := client.CreateCloudUser(ctx, input); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled create = %v, want context.Canceled", err)
	}
	if err := client.CreateCloudUser(t.Context(), input); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timed out create = %v, want context.DeadlineExceeded", err)
	}
	if creations.Load() != 1 {
		t.Fatal("uncertain creation was replayed or cancellation submitted a request")
	}
}

func TestInvalidRegistrationInputs(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	client := testClient(t, func(http.ResponseWriter, *http.Request) { requests.Add(1) }, 0)
	for _, input := range []mmm.RegisterInput{
		{Region: "us-south", APIKey: "private-api-key"},
		{Name: "trial", APIKey: "private-api-key"},
		{Name: "trial", Region: "us-south"},
		{Name: "bad\nname", Region: "us-south", APIKey: "private-api-key"},
		{Name: "trial", Region: "bad\nregion", APIKey: "private-api-key"},
		{Name: strings.Repeat("x", 129), Region: "us-south", APIKey: "private-api-key"},
		{Name: "trial", Region: "us-south", APIKey: strings.Repeat("x", 4097)},
	} {
		if err := client.CreateCloudUser(t.Context(), input); !errors.Is(err, mmm.ErrInvalidRequest) {
			t.Errorf("invalid registration = %v", err)
		}
	}
	if _, err := client.ShowCloudUser(t.Context(), " "); !errors.Is(err, mmm.ErrInvalidRequest) || requests.Load() != 0 {
		t.Fatal("invalid input made a request or lost its category")
	}
	data, err := json.Marshal(mmm.RegisterInput{Name: "trial", Region: "us-south", APIKey: "private-api-key"})
	if err != nil || strings.Contains(string(data), "private-api-key") {
		t.Fatal("registration input serializes API key")
	}
}

func TestLookupMissingAndDuplicateUsers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body string
		wantError  bool
	}{
		{"missing", `{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{"info":[]}}`, false},
		{"duplicate", `{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{"info":[{"name":"trial","provider":"CLOUD_PROVIDER_IBM_GEN2","datacenter":"us-south","state":"CLOUDUSER_STATE_READY"},{"name":"trial"}]}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if readCommand(t, r) == "auth user" {
					_, _ = io.WriteString(w, authResponse)
					return
				}
				_, _ = io.WriteString(w, tc.body)
			}, 0)
			result, err := client.ShowCloudUser(t.Context(), "trial")
			if result.Found || (err != nil) != tc.wantError {
				t.Fatalf("lookup found=%v, error=%v", result.Found, err)
			}
		})
	}
}

func TestLookupRefreshIsBounded(t *testing.T) {
	t.Parallel()
	var authentications, lookups atomic.Int32
	client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if readCommand(t, r) == "auth user" {
			authentications.Add(1)
			_, _ = io.WriteString(w, authResponse)
			return
		}
		lookups.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}, 0)
	if _, err := client.ShowCloudUser(t.Context(), "trial"); err == nil || authentications.Load() != 2 || lookups.Load() != 2 {
		t.Fatal("lookup did not stop after its one session refresh")
	}
}

func TestAuthenticationFailuresDoNotSubmitCreation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"unauthorized", http.StatusUnauthorized, "private-password", integrations.ErrCredentials},
		{"rejected", http.StatusOK, `{"msgid":"RSP_AUTH_METHOD","payload":{"success":"DENIED"}}`, integrations.ErrCredentials},
		{"missing token", http.StatusOK, `{"msgid":"RSP_AUTH_METHOD","payload":{"success":"AUTH_USER_SUCCESS"}}`, integrations.ErrDependency},
		{"malformed", http.StatusOK, "private-password", integrations.ErrDependency},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				if readCommand(t, r) != "auth user" {
					t.Error("creation followed failed authentication")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}, 0)
			err := client.CreateCloudUser(t.Context(), mmm.RegisterInput{Name: "trial", Region: "us-south", APIKey: "private-api-key"})
			if !errors.Is(err, tc.want) {
				t.Fatalf("CreateCloudUser(%s authentication) = %v, want %v", tc.name, err, tc.want)
			}
		})
	}
}
