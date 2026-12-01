package rmm_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/rmm"
)

func configForServer(t *testing.T, server *httptest.Server) rmm.Config {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	return rmm.Config{Endpoint: server.URL + "/rackware/api/v2/", Username: "admin", Password: " exact password ", CAFile: file}
}

func newTestClient(t *testing.T, config rmm.Config) *rmm.Client {
	t.Helper()
	client, err := rmm.NewClient(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func authResponse(w http.ResponseWriter, wrapped bool) {
	body := `{"msgid":"RSP_AUTH_METHOD","payload":{"msg":"test-session-token","success":"AUTH_USER_SUCCESS"}}`
	if wrapped {
		_ = json.NewEncoder(w).Encode(body)
		return
	}
	_, _ = io.WriteString(w, body)
}

func TestCloudUserPayloadAndConcurrentTokenReuse(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		name := "object"
		if wrapped {
			name = "wrapped object"
		}
		t.Run(name, func(t *testing.T) {
			var authentications, creations atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var input struct {
					Command string            `json:"cmd"`
					Name    string            `json:"name"`
					Args    map[string]string `json:"args"`
				}
				if err := json.NewDecoder(req.Body).Decode(&input); err != nil {
					t.Error("request was not JSON")
					w.WriteHeader(400)
					return
				}
				if req.Method != "POST" || req.URL.Path != "/rackware/api/v2/" || req.Header.Get("Content-Type") != "application/json" {
					t.Error("incorrect request method, endpoint, or content type")
				}
				if input.Command == "auth user" {
					authentications.Add(1)
					if input.Args["--user"] != "admin" || input.Args["--password"] != " exact password " || req.Header.Get("Authorization") != "" {
						t.Error("authentication request did not preserve credentials or included an existing token")
					}
					authResponse(w, wrapped)
					return
				}
				creations.Add(1)
				if input.Command != "clouduser add" || input.Name != "trial" || len(input.Args) != 3 || input.Args["-p"] != "ibmgen2" || input.Args["--region"] != "us-south" || input.Args["--apikey"] != " exact API key " || req.Header.Get("Authorization") != "Token test-session-token" {
					t.Error("incorrect cloud-user command, provisional mapping, or token")
				}
				if wrapped {
					_ = json.NewEncoder(w).Encode(`{"unknown_vendor_result":true}`)
					return
				}
				_, _ = io.WriteString(w, `{"unknown_vendor_result":true}`)
			}))
			defer server.Close()
			client := newTestClient(t, configForServer(t, server))
			var wg sync.WaitGroup
			for range 8 {
				wg.Go(func() {
					result, err := client.CreateCloudUser(context.Background(), rmm.CloudUserInput{Name: "trial", Region: "us-south", APIKey: " exact API key "})
					if err != nil || result.HTTPStatus != 200 {
						t.Errorf("CreateCloudUser() failed: %v", err)
					}
				})
			}
			wg.Wait()
			if authentications.Load() != 1 || creations.Load() != 8 {
				t.Errorf("request counts: auth=%d, create=%d; want 1 and 8", authentications.Load(), creations.Load())
			}
		})
	}
}

func TestRejectedCreationIsNotRetried(t *testing.T) {
	var authentications, creations atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var input map[string]any
		_ = json.NewDecoder(req.Body).Decode(&input)
		if input["cmd"] == "auth user" {
			authentications.Add(1)
			authResponse(w, false)
			return
		}
		creations.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "sensitive vendor response")
	}))
	defer server.Close()
	client := newTestClient(t, configForServer(t, server))
	for want := int32(1); want <= 2; want++ {
		_, err := client.CreateCloudUser(context.Background(), rmm.CloudUserInput{Name: "trial"})
		var requestError *rmm.RequestError
		if !errors.Is(err, rmm.ErrHTTPStatus) || !errors.As(err, &requestError) || requestError.StatusCode != 401 || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("unexpected sanitized status error: %v", err)
		}
		if authentications.Load() != want || creations.Load() != want {
			t.Fatal("creation retried or token was not invalidated for the next operation")
		}
	}
}

func TestAuthenticationAndResponseFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{name: "rejected HTTP", status: 400, body: "private vendor details", want: rmm.ErrAuthentication},
		{name: "rejected marker", status: 200, body: `{"msgid":"RSP_AUTH_METHOD","payload":{"success":"AUTH_USER_FAILURE"}}`, want: rmm.ErrAuthentication},
		{name: "missing token", status: 200, body: `{"msgid":"RSP_AUTH_METHOD","payload":{"success":"AUTH_USER_SUCCESS"}}`, want: rmm.ErrInvalidResponse},
		{name: "wrong message", status: 200, body: `{"msgid":"other"}`, want: rmm.ErrInvalidResponse},
		{name: "token header injection", status: 200, body: `{"msgid":"RSP_AUTH_METHOD","payload":{"success":"AUTH_USER_SUCCESS","msg":"token\r\nheader"}}`, want: rmm.ErrInvalidResponse},
		{name: "malformed", status: 200, body: `{`, want: rmm.ErrInvalidResponse},
		{name: "array", status: 200, body: `[]`, want: rmm.ErrInvalidResponse},
		{name: "multiple documents", status: 200, body: `{} {}`, want: rmm.ErrInvalidResponse},
		{name: "oversized", status: 200, body: strings.Repeat("x", (1<<20)+1), want: rmm.ErrInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			err := newTestClient(t, configForServer(t, server)).Authenticate(context.Background())
			if !errors.Is(err, tc.want) || strings.Contains(err.Error(), "private vendor details") {
				t.Fatalf("Authenticate() = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCreationResponseLimitsAndRedirects(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{name: "bad status", status: 400, body: `{}`, want: rmm.ErrHTTPStatus},
		{name: "redirect", status: 302, body: `{}`, want: rmm.ErrHTTPStatus},
		{name: "malformed", status: 200, body: `not-json`, want: rmm.ErrInvalidResponse},
		{name: "array", status: 200, body: `[]`, want: rmm.ErrInvalidResponse},
		{name: "oversized", status: 200, body: strings.Repeat("x", (1<<20)+1), want: rmm.ErrInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var redirected atomic.Int32
			target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Add(1) }))
			defer target.Close()
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var input map[string]any
				_ = json.NewDecoder(req.Body).Decode(&input)
				if input["cmd"] == "auth user" {
					authResponse(w, false)
					return
				}
				w.Header().Set("Location", target.URL)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			_, err := newTestClient(t, configForServer(t, server)).CreateCloudUser(context.Background(), rmm.CloudUserInput{Name: "trial"})
			if !errors.Is(err, tc.want) || redirected.Load() != 0 {
				t.Fatalf("CreateCloudUser() = %v; redirects=%d", err, redirected.Load())
			}
		})
	}
}

func TestTLSConfigurationAndValidation(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { authResponse(w, false) }))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	config := configForServer(t, server)
	if err := newTestClient(t, config).Authenticate(context.Background()); err != nil {
		t.Fatal("custom CA was rejected", err)
	}
	config.CAFile = ""
	if err := newTestClient(t, config).Authenticate(context.Background()); !errors.Is(err, rmm.ErrTransport) {
		t.Fatal("untrusted certificate accepted", err)
	}
	for _, endpoint := range []string{"", "http://example.com/rackware/api/v2/", "https://user:password@example.com/api/", "https://example.com/", "https://example.com/api/#fragment", "https://example.com/api/?query=value"} {
		bad := config
		bad.Endpoint = endpoint
		if _, err := rmm.NewClient(bad); !errors.Is(err, rmm.ErrInvalidConfig) {
			t.Fatal("invalid endpoint accepted")
		}
	}
	for _, mutate := range []func(*rmm.Config){
		func(c *rmm.Config) { c.Username = " " }, func(c *rmm.Config) { c.Password = "" },
		func(c *rmm.Config) { c.Timeout = -time.Second }, func(c *rmm.Config) { c.CAFile = "missing-private-ca-path" },
	} {
		bad := config
		mutate(&bad)
		if _, err := rmm.NewClient(bad); !errors.Is(err, rmm.ErrInvalidConfig) || strings.Contains(err.Error(), "private-ca-path") {
			t.Fatal("invalid configuration accepted or leaked")
		}
	}
}

func TestCancellationAndTimeouts(t *testing.T) {
	entered := make(chan struct{}, 2)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, _ = io.Copy(io.Discard, req.Body)
		entered <- struct{}{}
		<-req.Context().Done()
	}))
	defer server.Close()
	config := configForServer(t, server)
	config.Timeout = 30 * time.Millisecond
	client := newTestClient(t, config)
	if err := client.Authenticate(context.Background()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("client timeout not detectable: %v", err)
	}
	<-entered
	config.Timeout = time.Second
	client = newTestClient(t, config)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- client.Authenticate(ctx) }()
	<-entered
	waiting, stop := context.WithCancel(context.Background())
	stop()
	if err := client.Authenticate(waiting); !errors.Is(err, context.Canceled) {
		t.Fatalf("auth waiter cancellation lost: %v", err)
	}
	waiting, stop = context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer stop()
	if err := client.Authenticate(waiting); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline while waiting for authentication lost: %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("in-flight cancellation lost: %v", err)
	}
}

func TestExplicitOptInForCertificateWithoutServerIdentity(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce the installed RMM certificate: organization only, no CN or SAN.
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{Organization: []string{"MMM"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		authResponse(w, false)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.StartTLS()
	defer server.Close()
	config := configForServer(t, server)
	if err := newTestClient(t, config).Authenticate(context.Background()); !errors.Is(err, rmm.ErrTransport) || calls.Load() != 0 {
		t.Fatal("CA trust alone must not bypass a missing server identity")
	}
	config.CAFile = ""
	config.InsecureSkipVerify = true
	if err := newTestClient(t, config).Authenticate(context.Background()); err != nil || calls.Load() != 1 {
		t.Fatalf("explicit insecure option did not permit the legacy certificate: %v", err)
	}
	config.InsecureSkipVerify = false
	if err := newTestClient(t, config).Authenticate(context.Background()); !errors.Is(err, rmm.ErrTransport) || calls.Load() != 1 {
		t.Fatal("insecure client changed verification for another client")
	}
}

func TestCreationReturnsVendorDiagnosticsOnBothHTTPOutcomes(t *testing.T) {
	for _, status := range []int{200, 400} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var input map[string]any
				_ = json.NewDecoder(req.Body).Decode(&input)
				if input["cmd"] == "auth user" {
					authResponse(w, false)
					return
				}
				w.WriteHeader(status)
				_ = json.NewEncoder(w).Encode(`{"msgid":"RSP_ERROR","payload":{"error":"INVALID_ARGUMENT","msg":"unknown --region; exact-key; test-session-token; exact password"}}`)
			}))
			defer server.Close()
			config := configForServer(t, server)
			config.Password = "exact password"
			result, err := newTestClient(t, config).CreateCloudUser(context.Background(), rmm.CloudUserInput{Name: "trial", Region: "us-south", APIKey: "exact-key"})
			if status == 200 && err != nil || status == 400 && !errors.Is(err, rmm.ErrHTTPStatus) {
				t.Fatalf("unexpected transport outcome for status %d: %v", status, err)
			}
			details := result.Diagnostics
			if details.MessageID != "RSP_ERROR" || details.ErrorCode != "INVALID_ARGUMENT" || !strings.Contains(details.Message, "unknown --region") || result.HTTPStatus != status {
				t.Fatal("vendor diagnostics not returned for creation response")
			}
			for _, secret := range []string{"exact-key", "test-session-token", "exact password"} {
				if strings.Contains(details.Message, secret) {
					t.Fatal("upstream response diagnostics exposed a credential")
				}
			}
		})
	}
}
