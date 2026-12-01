package rmm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestSessionCacheExpiresAndRefreshesOnce(t *testing.T) {
	var authentications atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		n := authentications.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"msgid": "RSP_AUTH_METHOD", "payload": map[string]string{"success": "AUTH_USER_SUCCESS", "msg": fmt.Sprintf("token%d", n)}})
	}))
	defer server.Close()
	client, err := NewClient(Config{Endpoint: server.URL + "/api/", Username: "user", Password: "password", InsecureSkipVerify: true})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err := client.Authenticate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := client.Authenticate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if authentications.Load() != 1 {
		t.Fatal("fresh session was not reused")
	}
	client.mu.Lock()
	client.tokenExpiresAt = time.Now().Add(-24 * time.Hour)
	client.mu.Unlock()
	var group sync.WaitGroup
	for range 12 {
		group.Go(func() {
			if err := client.Authenticate(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if authentications.Load() != 2 {
		t.Fatal("expired session was not refreshed exactly once")
	}
}

func TestCloudLookupRefreshesLegacyExpiredSessionOnce(t *testing.T) {
	for _, rejectAlways := range []bool{false, true} {
		t.Run(fmt.Sprint(rejectAlways), func(t *testing.T) {
			var authentications, lookups atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				var input command
				_ = json.NewDecoder(req.Body).Decode(&input)
				if input.Command == "auth user" {
					n := authentications.Add(1)
					_ = json.NewEncoder(w).Encode(map[string]any{"msgid": "RSP_AUTH_METHOD", "payload": map[string]string{"success": "AUTH_USER_SUCCESS", "msg": fmt.Sprintf("token%d", n)}})
					return
				}
				n := lookups.Add(1)
				if req.Header.Get("Authorization") != fmt.Sprintf("Token token%d", n) {
					t.Error("stale session reused")
				}
				if n == 1 || rejectAlways {
					w.WriteHeader(400)
					_, _ = w.Write([]byte(`{"cliError":""}`))
					return
				}
				_, _ = w.Write([]byte(`{"msgid":"NTC_CLOUDUSER_SHOWN","payload":{"info":[]}}`))
			}))
			defer server.Close()
			client, err := NewClient(Config{Endpoint: server.URL + "/api/", Username: "user", Password: "password", InsecureSkipVerify: true})
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			_, err = client.ShowCloudUser(context.Background(), "saved-user")
			if rejectAlways && !errors.Is(err, ErrHTTPStatus) {
				t.Fatal("permanent rejection was hidden", err)
			}
			if !rejectAlways && err != nil {
				t.Fatal(err)
			}
			if authentications.Load() != 2 || lookups.Load() != 2 {
				t.Fatal("lookup must retry exactly once")
			}
		})
	}
}
