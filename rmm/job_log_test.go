package rmm_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/rmm"
)

func TestFetchJobLogEncodingsAndRedaction(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		t.Run(map[bool]string{false: "object", true: "wrapped"}[wrapped], func(t *testing.T) {
			var authCalls, logCalls atomic.Int32
			body := `{"job":33165,"payload":{"lines":["Copying files","token test-session-token","host sync --password 'source secret'"]},"password":" exact password ","api_key":"unknown-key","echo":"unknown-key"}`
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var request map[string]json.RawMessage
				if json.NewDecoder(req.Body).Decode(&request) != nil {
					t.Error("invalid JSON request")
					w.WriteHeader(400)
					return
				}
				var command string
				_ = json.Unmarshal(request["cmd"], &command)
				if command == "auth user" {
					authCalls.Add(1)
					authResponse(w, wrapped)
					return
				}
				logCalls.Add(1)
				if command != "log show" || len(request) != 2 || string(request["args"]) != `{"--jobid":"33165"}` || req.Header.Get("Authorization") != "Token test-session-token" {
					t.Error("incorrect typed job-log request")
				}
				if wrapped {
					_ = json.NewEncoder(w).Encode(body)
				} else {
					_, _ = io.WriteString(w, body)
				}
			}))
			defer server.Close()
			client := newTestClient(t, configForServer(t, server))
			response, err := client.FetchJobLog(t.Context(), 33165)
			if err != nil || response.JobID != 33165 || response.HTTPStatus != 200 || string(response.Body) != body {
				t.Fatal("incorrect normalized response", err)
			}
			encoded, _ := json.Marshal(response)
			if strings.Contains(string(encoded), "payload") || strings.Contains(string(encoded), "password") || strings.Contains(string(encoded), "test-session-token") {
				t.Fatal("raw body or authentication included by automatic serialization")
			}
			clean, err := response.RedactedBody()
			if err != nil || !strings.Contains(string(clean), "Copying files") {
				t.Fatal("diagnostic shape lost", err)
			}
			for _, secret := range []string{"exact password", "test-session-token", "source secret", "unknown-key"} {
				if strings.Contains(string(clean), secret) {
					t.Fatal("secret escaped redaction")
				}
			}
			if string(response.Body) != body || authCalls.Load() != 1 || logCalls.Load() != 1 {
				t.Fatal("response mutated or request repeated")
			}
		})
	}
}

func TestFetchJobLogFailuresAndNoRetry(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		want       error
	}{
		{"unauthorized", `{"password":"never echo"}`, 401, rmm.ErrHTTPStatus},
		{"upstream", `{"error":"never echo"}`, 500, rmm.ErrHTTPStatus},
		{"malformed", `{"broken":`, 200, rmm.ErrInvalidResponse},
		{"oversized", `{"log":"` + strings.Repeat("x", 1<<20) + `"}`, 200, rmm.ErrInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logCalls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var request struct {
					Command string `json:"cmd"`
				}
				_ = json.NewDecoder(req.Body).Decode(&request)
				if request.Command == "auth user" {
					authResponse(w, false)
					return
				}
				logCalls.Add(1)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client := newTestClient(t, configForServer(t, server))
			response, err := client.FetchJobLog(t.Context(), 1)
			if !errors.Is(err, tc.want) || response != nil || logCalls.Load() != 1 || strings.Contains(err.Error(), "never echo") {
				t.Fatal("incorrect failure or replay", err)
			}
		})
	}
}

func TestFetchJobLogCancellationAndTimeout(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var request struct {
			Command string `json:"cmd"`
		}
		_ = json.NewDecoder(req.Body).Decode(&request)
		if request.Command == "auth user" {
			authResponse(w, false)
			return
		}
		<-req.Context().Done()
	}))
	defer server.Close()
	client := newTestClient(t, configForServer(t, server))
	if _, err := client.FetchJobLog(t.Context(), 0); !errors.Is(err, rmm.ErrInvalidRequest) {
		t.Fatal("zero ID accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := client.FetchJobLog(ctx, 1); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
	if err := client.Authenticate(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	if _, err := client.FetchJobLog(ctx, 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("deadline lost", err)
	}
	config := configForServer(t, server)
	config.Timeout = 100 * time.Millisecond
	client = newTestClient(t, config)
	if _, err := client.FetchJobLog(t.Context(), 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("HTTP timeout lost", err)
	}
}

func TestFetchMigrationOutputUsesSingleReadAndRedactsKnownCredentials(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		t.Run(map[bool]string{false: "plain", true: "wrapped"}[wrapped], func(t *testing.T) {
			var logs atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var input struct {
					Command string            `json:"cmd"`
					Args    map[string]string `json:"args"`
				}
				if json.NewDecoder(req.Body).Decode(&input) != nil {
					t.Error("bad request")
					return
				}
				if input.Command == "auth user" {
					authResponse(w, wrapped)
					return
				}
				if input.Command != "log show" || input.Args["--jobid"] != "42" {
					t.Error("unexpected command")
					w.WriteHeader(400)
					return
				}
				logs.Add(1)
				body := `{"msgid":"RSP_LOG_REPORT","jobid":999,"payload":{"uilog":[{"seqnum":1,"timestamp":1793146241774869,"msghdr":{"jobid":42,"msgid":"RSP_SYNC_CHECKPOINT","status":"STATUS_INFO","web_session_id":"session-value-999"},"payload":{"message":"rsync copying exact password and session-value-999"}}]}}`
				if wrapped {
					_ = json.NewEncoder(w).Encode(body)
				} else {
					_, _ = io.WriteString(w, body)
				}
			}))
			defer server.Close()
			result, err := newTestClient(t, configForServer(t, server)).FetchMigrationOutput(t.Context(), 42, "source")
			if err != nil || len(result.Items) != 1 || logs.Load() != 1 {
				t.Fatalf("output %+v %v reads %d", result, err, logs.Load())
			}
			encoded, _ := json.Marshal(result)
			for _, secret := range []string{"exact password", "session-value-999", "test-session-token"} {
				if strings.Contains(string(encoded), secret) {
					t.Fatalf("secret exposed: %s", secret)
				}
			}
		})
	}
}
