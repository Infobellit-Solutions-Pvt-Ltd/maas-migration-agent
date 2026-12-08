package integrations

import (
	"errors"
	"net/http"
)

// ProviderError contains allowlisted diagnostics, never provider messages.
// Constructors use Diagnostic to ensure callers cannot add response text.
type ProviderError struct {
	code, description string
	cause             error
}

func (e *ProviderError) Error() string { return e.code + ": " + e.description }
func (e *ProviderError) Unwrap() error { return e.cause }

// Code returns a stable safe category.
func (e *ProviderError) Code() string { return e.code }

// Description returns a fixed diagnostic without infrastructure values.
func (e *ProviderError) Description() string { return e.description }

// Diagnostic constructs only known categories; unknown codes become dependency failures.
func Diagnostic(code string) *ProviderError {
	descriptions := map[string]string{
		"storage_location_lookup_failed":  "Storage billing locations could not be verified against IBM datacenters",
		"provider_http_error":             "IBM returned an unsuccessful HTTP response",
		"provider_unavailable":            "IBM is rate limiting requests or temporarily unavailable",
		"provider_timeout":                "IBM request timed out",
		"provider_transport_error":        "IBM request could not be completed",
		"provider_response_decode_failed": "IBM inventory response could not be decoded; check numeric and relationship field types",
		"provider_identity_conflict":      "IBM returned an invalid, duplicate or conflicting resource identity",
		"provider_pagination_invalid":     "IBM inventory pagination metadata is inconsistent",
	}
	description, ok := descriptions[code]
	if !ok {
		code = "provider_transport_error"
		description = descriptions[code]
	}
	return &ProviderError{code: code, description: description, cause: ErrDependency}
}

// Unavailable upgrades a generic HTTP-status diagnostic to the transient category when the
// status is a rate limit or server error. Other statuses keep their permanent category.
func Unavailable(status int, err error) error {
	var provider *ProviderError
	if (status == http.StatusTooManyRequests || status >= http.StatusInternalServerError) && errors.As(err, &provider) && provider.Code() == "provider_http_error" {
		return Diagnostic("provider_unavailable")
	}
	return err
}
