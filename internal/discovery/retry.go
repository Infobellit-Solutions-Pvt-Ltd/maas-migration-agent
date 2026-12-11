package discovery

import (
	"context"
	"errors"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/evidence"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
)

// maxRetryAttempts bounds total collection attempts, including the first.
const maxRetryAttempts = 5

// RetryPolicy bounds retries of transient provider failures. The zero value makes one attempt.
type RetryPolicy struct {
	MaxAttempts int
	Backoff     time.Duration // wait before the first retry; doubles before each later retry
}

// DefaultRetry is the policy used by the discovery CLI and the workspace.
var DefaultRetry = RetryPolicy{MaxAttempts: 3, Backoff: 2 * time.Second}

// Attempt records one collection try using safe categories only; it never holds provider text.
type Attempt struct {
	Number   int    `json:"number"`
	Outcome  string `json:"outcome"` // completed, retry, or stopped
	Category string `json:"category,omitempty"`
}

func (p RetryPolicy) valid() bool {
	return p.MaxAttempts >= 0 && p.MaxAttempts <= maxRetryAttempts && p.Backoff >= 0
}

func (p RetryPolicy) attempts() int {
	if p.MaxAttempts == 0 {
		return 1
	}
	return p.MaxAttempts
}

// retryable reports whether a failed collection may succeed on a later attempt without
// changing its inputs. Only provider rate limits, timeouts and transport failures qualify.
// Credentials, permissions, identity links, limits, invalid input, analysis failures,
// cancellation and an exhausted overall deadline never retry; neither do other HTTP statuses.
func retryable(err error) bool {
	for _, stop := range []error{context.Canceled, ErrInvalidInput, ErrAnalysis, evidence.ErrInvalid, integrations.ErrInvalid, integrations.ErrCredentials, integrations.ErrAPIKeyInvalid, integrations.ErrIdentityLink, integrations.ErrPermission, integrations.ErrLimit} {
		if errors.Is(err, stop) {
			return false
		}
	}
	var provider *integrations.ProviderError
	if !errors.As(err, &provider) {
		return false
	}
	switch provider.Code() {
	case "provider_unavailable", "provider_timeout", "provider_transport_error":
		return true
	}
	return false
}

// FailureCategory names a failure with a stable, non-sensitive label for attempt records.
func FailureCategory(err error) string {
	var provider *integrations.ProviderError
	if errors.As(err, &provider) {
		return provider.Code()
	}
	for _, named := range []struct {
		err  error
		name string
	}{
		{context.Canceled, "collection_cancelled"},
		{context.DeadlineExceeded, "deadline_exceeded"},
		{integrations.ErrAPIKeyInvalid, "invalid_api_key"},
		{integrations.ErrIdentityLink, "identity_link_required"},
		{integrations.ErrCredentials, "credentials_rejected"},
		{integrations.ErrPermission, "permission_denied"},
		{integrations.ErrLimit, "collection_limit"},
		{integrations.ErrInvalid, "invalid_input"},
		{ErrInvalidInput, "invalid_input"},
		{ErrAnalysis, "analysis_failed"},
		{evidence.ErrInvalid, "evidence_invalid"},
		{integrations.ErrDependency, "dependency_unavailable"},
	} {
		if errors.Is(err, named.err) {
			return named.name
		}
	}
	return "collection_failed"
}

// wait sleeps for the backoff unless the overall deadline ends first.
func wait(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
