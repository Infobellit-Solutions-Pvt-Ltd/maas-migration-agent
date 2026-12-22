package notify

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// TeamsProvider POSTs Adaptive Card envelopes to a Power Automate Workflows webhook.
type TeamsProvider struct {
	URL        string
	HTTPClient *http.Client
	Timeout    time.Duration
}

// NewTeamsProvider constructs a Teams webhook client.
func NewTeamsProvider(url string, timeout time.Duration) *TeamsProvider {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &TeamsProvider{
		URL: strings.TrimSpace(url),
		HTTPClient: &http.Client{
			Timeout: timeout,
		},
		Timeout: timeout,
	}
}

// Send posts formatted JSON to the webhook URL.
func (p *TeamsProvider) Send(ctx context.Context, formatted []byte) (WorkflowAcceptedAck, error) {
	if p == nil || strings.TrimSpace(p.URL) == "" {
		return WorkflowAcceptedAck{}, &DeliveryError{Class: DeliveryPermanent, Message: "teams webhook URL is not configured"}
	}
	if !strings.HasPrefix(strings.ToLower(p.URL), "https://") {
		return WorkflowAcceptedAck{}, &DeliveryError{Class: DeliveryPermanent, Message: "teams webhook URL must be https"}
	}
	client := p.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: p.Timeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.URL, bytes.NewReader(formatted))
	if err != nil {
		return WorkflowAcceptedAck{}, &DeliveryError{Class: DeliveryPermanent, Message: err.Error()}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return WorkflowAcceptedAck{}, &DeliveryError{Class: DeliveryTransient, Message: err.Error()}
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))

	ack := WorkflowAcceptedAck{StatusCode: resp.StatusCode, AcceptedAt: time.Now().UTC()}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return ack, nil
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
		return ack, &DeliveryError{
			Class:      DeliveryTransient,
			Message:    fmt.Sprintf("teams webhook HTTP %d", resp.StatusCode),
			RetryAfter: retryAfter,
			StatusCode: resp.StatusCode,
		}
	}
	return ack, &DeliveryError{
		Class:      DeliveryPermanent,
		Message:    fmt.Sprintf("teams webhook HTTP %d", resp.StatusCode),
		StatusCode: resp.StatusCode,
	}
}

func parseRetryAfter(v string) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		d := time.Until(t)
		if d > 0 {
			return d
		}
	}
	return 0
}
