package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

func FuzzRequestDecode(f *testing.F) {
	f.Add([]byte(`{"role":"Tenant Administrator"}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`{bad`))
	f.Fuzz(func(t *testing.T, body []byte) {
		srv := NewServer(store.NewMemory(), nil)
		req := httptest.NewRequest(http.MethodPost, "/v1/tenants", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.Mux.ServeHTTP(rec, req)
		if rec.Code >= 500 {
			t.Fatalf("unexpected 5xx on fuzz payload: %d", rec.Code)
		}
	})
}
