package discovery

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

// scriptedClassic fails successive collection calls with the scripted errors, then succeeds.
type scriptedClassic struct {
	script    []error
	inventory classic.Inventory
	collects  int
}

func (f *scriptedClassic) ValidateAccount(context.Context, string) (int64, error) { return 77, nil }

func (f *scriptedClassic) CollectInventory(context.Context, int64, string) (classic.Inventory, error) {
	call := f.collects
	f.collects++
	if call < len(f.script) && f.script[call] != nil {
		return classic.Inventory{}, f.script[call]
	}
	return f.inventory, nil
}

func unavailable() error { return integrations.Diagnostic("provider_unavailable") }

func retryService(t *testing.T, client *scriptedClassic, policy RetryPolicy) *Service {
	t.Helper()
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewService(Dependencies{Classic: client, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Timeout: time.Minute, Mode: evidence.Autonomous, Retry: policy})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestTransientFailuresRetryWithinBound(t *testing.T) {
	client := &scriptedClassic{script: []error{unavailable(), unavailable()}, inventory: fixture()}
	result, err := retryService(t, client, RetryPolicy{MaxAttempts: 3}).Discover(t.Context(), "secret-key")
	if err != nil || client.collects != 3 {
		t.Fatalf("err=%v collects=%d", err, client.collects)
	}
	want := []Attempt{{Number: 1, Outcome: "retry", Category: "provider_unavailable"}, {Number: 2, Outcome: "retry", Category: "provider_unavailable"}, {Number: 3, Outcome: "completed"}}
	if !slices.Equal(result.Attempts, want) {
		t.Fatalf("attempts = %+v", result.Attempts)
	}
}

func TestExhaustedRetriesStopWithSafeHistory(t *testing.T) {
	client := &scriptedClassic{script: []error{unavailable(), unavailable(), unavailable()}, inventory: fixture()}
	result, err := retryService(t, client, RetryPolicy{MaxAttempts: 2}).Discover(t.Context(), "secret-key")
	if !errors.Is(err, integrations.ErrDependency) || client.collects != 2 {
		t.Fatalf("err=%v collects=%d", err, client.collects)
	}
	want := []Attempt{{Number: 1, Outcome: "retry", Category: "provider_unavailable"}, {Number: 2, Outcome: "stopped", Category: "provider_unavailable"}}
	if !slices.Equal(result.Attempts, want) {
		t.Fatalf("attempts = %+v", result.Attempts)
	}
	if result.AccountID != 77 {
		t.Fatal("account identity was not retained for diagnosis")
	}
}

func TestPermanentFailuresNeverRetry(t *testing.T) {
	for _, failure := range []error{
		integrations.ErrPermission,
		integrations.ErrCredentials,
		integrations.ErrAPIKeyInvalid,
		integrations.ErrLimit,
		integrations.Diagnostic("provider_response_decode_failed"),
		integrations.Diagnostic("provider_identity_conflict"),
		integrations.Diagnostic("provider_http_error"),
		context.DeadlineExceeded,
	} {
		client := &scriptedClassic{script: []error{failure, failure, failure}, inventory: fixture()}
		if _, err := retryService(t, client, RetryPolicy{MaxAttempts: 3}).Discover(t.Context(), "secret-key"); err == nil || client.collects != 1 {
			t.Fatalf("%v retried: collects=%d err=%v", failure, client.collects, err)
		}
	}
}

func TestRequestTimeoutRetriesButKeepsDeadlineCategory(t *testing.T) {
	timeout := errors.Join(context.DeadlineExceeded, integrations.Diagnostic("provider_timeout"))
	client := &scriptedClassic{script: []error{timeout}, inventory: fixture()}
	result, err := retryService(t, client, RetryPolicy{MaxAttempts: 3}).Discover(t.Context(), "secret-key")
	if err != nil || client.collects != 2 || result.Attempts[0].Category != "provider_timeout" {
		t.Fatalf("err=%v collects=%d attempts=%+v", err, client.collects, result.Attempts)
	}
	client = &scriptedClassic{script: []error{timeout, timeout}, inventory: fixture()}
	if _, err := retryService(t, client, RetryPolicy{MaxAttempts: 2}).Discover(t.Context(), "secret-key"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("exhausted timeout lost its deadline category: %v", err)
	}
}

func TestZeroPolicyMakesSingleAttemptWithoutHistory(t *testing.T) {
	client := &scriptedClassic{script: []error{unavailable()}, inventory: fixture()}
	result, err := retryService(t, client, RetryPolicy{}).Discover(t.Context(), "secret-key")
	if err == nil || client.collects != 1 || result.Attempts != nil {
		t.Fatalf("err=%v collects=%d attempts=%+v", err, client.collects, result.Attempts)
	}
}

func TestBackoffNeverOutlivesOverallDeadline(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	client := &scriptedClassic{script: []error{unavailable(), unavailable()}, inventory: fixture()}
	service, err := NewService(Dependencies{Classic: client, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Timeout: 50 * time.Millisecond, Mode: evidence.Autonomous, Retry: RetryPolicy{MaxAttempts: 3, Backoff: time.Hour}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Discover(t.Context(), "secret-key"); !errors.Is(err, context.DeadlineExceeded) || client.collects != 1 {
		t.Fatalf("err=%v collects=%d", err, client.collects)
	}
}

func TestInvalidRetryPolicyRejected(t *testing.T) {
	agent, err := NewAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, policy := range []RetryPolicy{{MaxAttempts: -1}, {MaxAttempts: maxRetryAttempts + 1}, {MaxAttempts: 2, Backoff: -time.Second}} {
		if _, err := NewService(Dependencies{Classic: &scriptedClassic{}, ManagedServices: fakeManaged{}, Analyzer: agent}, ServiceConfig{Timeout: time.Minute, Retry: policy}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("policy %+v accepted: %v", policy, err)
		}
	}
}
