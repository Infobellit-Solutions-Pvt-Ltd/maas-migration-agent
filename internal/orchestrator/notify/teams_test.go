package notify

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestTeamsProviderAcceptedAndTransient(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		if len(body) == 0 {
			t.Error("empty body")
		}
		n := hits.Load()
		if n == 1 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	p := NewTeamsProvider(srv.URL, 2*time.Second)
	p.HTTPClient = srv.Client()

	ack, err := p.Send(context.Background(), []byte(`{"type":"message","attachments":[]}`))
	if err != nil || ack.StatusCode != http.StatusAccepted {
		t.Fatalf("first send: ack=%v err=%v", ack, err)
	}
	_, err = p.Send(context.Background(), []byte(`{"type":"message","attachments":[]}`))
	if ClassifyError(err) != DeliveryTransient {
		t.Fatalf("expected transient, got %v", err)
	}
	var de *DeliveryError
	if !asDelivery(err, &de) || de.RetryAfter != 2*time.Second {
		t.Fatalf("retry-after not parsed: %#v", err)
	}
}

func asDelivery(err error, target **DeliveryError) bool {
	if err == nil {
		return false
	}
	if de, ok := err.(*DeliveryError); ok {
		*target = de
		return true
	}
	return false
}

type mockProvider struct {
	fn func(ctx context.Context, body []byte) (WorkflowAcceptedAck, error)
}

func (m mockProvider) Send(ctx context.Context, body []byte) (WorkflowAcceptedAck, error) {
	return m.fn(ctx, body)
}
