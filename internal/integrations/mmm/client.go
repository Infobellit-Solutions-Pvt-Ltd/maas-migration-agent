// Package mmm adapts typed operations to RackWare's HTTPS command API.
package mmm

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
)

const (
	maxResponseBytes       = 1 << 20
	maxLookupResponseBytes = 16 << 20
	// DefaultRequestTimeout bounds appliance requests when no override is supplied.
	DefaultRequestTimeout = 90 * time.Second
	// Refresh before the documented default 15-minute MMM session expires.
	sessionCacheLifetime = 10 * time.Minute
)

// Safe appliance errors deliberately omit response bodies and credentials.
var (
	ErrInvalidConfig   = errors.New("invalid MMM configuration")
	ErrInvalidRequest  = errors.New("invalid MMM request")
	ErrAuthentication  = errors.New("MMM authentication rejected")
	ErrInvalidResponse = errors.New("invalid MMM response")
	ErrHTTPStatus      = errors.New("unsuccessful MMM HTTP status")
	ErrTransport       = errors.New("MMM connection failed")
)

// RequestError exposes safe diagnostics only. Bodies, URLs, tokens, and
// credentials are never included in its message or wrapped transport errors.
type RequestError struct {
	StatusCode int
	Reason     error
	cause      error
}

func (e *RequestError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("%s (HTTP %d)", e.Reason, e.StatusCode)
	}
	return e.Reason.Error()
}

// Is preserves safe, stable error identity.
func (e *RequestError) Is(target error) bool { return target == e.Reason }

// Unwrap exposes cancellation and deadline causes only.
func (e *RequestError) Unwrap() error { return e.cause }

// Config is trusted appliance configuration; it must never be logged.
type Config struct {
	Endpoint string
	Username string
	Password string `json:"-"`
	CAFile   string
	Timeout  time.Duration
	// InsecureSkipVerify disables server certificate and hostname checks for
	// explicitly configured test appliances. The default is false.
	InsecureSkipVerify bool
}

// Client owns its HTTP transport and an in-memory authentication token. It is
// safe for concurrent requests. Configuration is immutable after construction.
type Client struct {
	endpoint       string
	username       string
	password       string
	http           *http.Client
	transport      *http.Transport
	authGate       chan struct{}
	mu             sync.Mutex
	token          string
	tokenExpiresAt time.Time
}

// NewClient constructs a private transport and validates the appliance endpoint.
func NewClient(config Config) (*Client, error) {
	endpoint, err := url.Parse(config.Endpoint)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || strings.Contains(config.Endpoint, "#") {
		return nil, ErrInvalidConfig
	}
	if endpoint.Path == "" || endpoint.Path == "/" || strings.TrimSpace(config.Username) == "" || config.Password == "" || config.Timeout < 0 {
		return nil, ErrInvalidConfig
	}
	if config.Timeout == 0 {
		config.Timeout = DefaultRequestTimeout
	}
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Explicit operator opt-in for legacy RMM test certificates without SANs.
		InsecureSkipVerify: config.InsecureSkipVerify,
	}
	if config.CAFile != "" {
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		pem, err := os.ReadFile(config.CAFile)
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			return nil, ErrInvalidConfig
		}
		tlsConfig.RootCAs = roots
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, ErrInvalidConfig
	}
	transport := base.Clone()
	transport.TLSClientConfig = tlsConfig
	// Connect directly to the operator-configured appliance, not through an
	// ambient HTTP proxy. Requests cannot choose their own destination.
	transport.Proxy = nil
	return &Client{
		endpoint: config.Endpoint, username: config.Username, password: config.Password,
		transport: transport, authGate: make(chan struct{}, 1),
		http: &http.Client{Transport: transport, Timeout: config.Timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

// Close releases idle connections. The application owns the client lifetime.
func (c *Client) Close() { c.transport.CloseIdleConnections() }

type command struct {
	Command string `json:"cmd"`
	Name    string `json:"name,omitempty"`
	Args    any    `json:"args,omitempty"`
}

// CreateCloudUser sends one attempt only. ibmgen2 matches the installed RMM UI's
// IBM Cloud VPC option value. The caller must check readiness with ShowCloudUser.
func (c *Client) CreateCloudUser(ctx context.Context, input RegisterInput) error {
	input.Name = strings.TrimSpace(input.Name)
	input.Region = strings.TrimSpace(input.Region)
	if !validName(input.Name) || input.Region == "" || len(input.Region) > 128 || strings.ContainsFunc(input.Region, unicode.IsControl) || strings.TrimSpace(input.APIKey) == "" || len(input.APIKey) > 4096 {
		return ErrInvalidRequest
	}
	token, err := c.sessionToken(ctx)
	if err != nil {
		return registrationError(err)
	}
	args := struct {
		Provider string `json:"-p"`
		Region   string `json:"--region"`
		APIKey   string `json:"--apikey"`
	}{Provider: "ibmgen2", Region: input.Region, APIKey: input.APIKey}
	_, status, err := c.post(ctx, command{Command: "clouduser add", Name: input.Name, Args: args}, token)
	if status == http.StatusUnauthorized {
		c.invalidateToken(token)
	}
	return registrationError(err)
}

func validName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.RuneCountInString(name) <= 128 && !strings.ContainsFunc(name, unicode.IsControl)
}

func (c *Client) invalidateToken(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token == token {
		c.token = ""
		c.tokenExpiresAt = time.Time{}
	}
}

func (c *Client) sessionToken(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", &RequestError{Reason: ErrTransport, cause: err}
	}
	// Waiting for another authentication is cancellable. The token mutex is
	// never held across network I/O.
	select {
	case c.authGate <- struct{}{}:
		defer func() { <-c.authGate }()
	case <-ctx.Done():
		return "", &RequestError{Reason: ErrTransport, cause: ctx.Err()}
	}
	c.mu.Lock()
	token := c.token
	if !time.Now().Before(c.tokenExpiresAt) {
		token = ""
	}
	c.mu.Unlock()
	if token != "" {
		return token, nil
	}
	args := struct {
		User     string `json:"--user"`
		Password string `json:"--password"`
	}{User: c.username, Password: c.password}
	body, status, err := c.post(ctx, command{Command: "auth user", Args: args}, "")
	if err != nil {
		if status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden {
			return "", &RequestError{Reason: ErrAuthentication, StatusCode: status}
		}
		return "", err
	}
	var response struct {
		MessageID string `json:"msgid"`
		Payload   struct {
			Message string `json:"msg"`
			Success string `json:"success"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(body, &response); err != nil || response.MessageID != "RSP_AUTH_METHOD" {
		return "", &RequestError{Reason: ErrInvalidResponse, StatusCode: status}
	}
	if response.Payload.Success != "AUTH_USER_SUCCESS" {
		return "", &RequestError{Reason: ErrAuthentication, StatusCode: status}
	}
	token = response.Payload.Message
	if strings.TrimSpace(token) == "" || strings.ContainsAny(token, "\r\n") {
		return "", &RequestError{Reason: ErrInvalidResponse, StatusCode: status}
	}
	c.mu.Lock()
	c.token = token
	c.tokenExpiresAt = time.Now().Add(sessionCacheLifetime)
	c.mu.Unlock()
	return token, nil
}

// post owns bounded response reading and cleanup for RackWare commands.
func (c *Client) post(ctx context.Context, input command, token string) ([]byte, int, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return nil, 0, &RequestError{Reason: ErrInvalidResponse}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, &RequestError{Reason: ErrTransport, cause: ctx.Err()}
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Token "+token)
	}
	response, err := c.http.Do(request)
	if err != nil {
		cause := ctx.Err()
		var timeout net.Error
		if cause == nil && errors.As(err, &timeout) && timeout.Timeout() {
			cause = context.DeadlineExceeded
		}
		return nil, 0, &RequestError{Reason: ErrTransport, cause: cause}
	}
	defer func() { _ = response.Body.Close() }()
	status := response.StatusCode
	limit := maxResponseBytes
	if input.Command == "clouduser show" {
		limit = maxLookupResponseBytes
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if err != nil {
		cause := ctx.Err()
		var timeout net.Error
		if cause == nil && errors.As(err, &timeout) && timeout.Timeout() {
			cause = context.DeadlineExceeded
		}
		return nil, status, &RequestError{Reason: ErrTransport, StatusCode: status, cause: cause}
	}
	if len(body) > limit {
		return nil, status, &RequestError{Reason: ErrInvalidResponse, StatusCode: status}
	}
	if status < 200 || status >= 300 {
		return nil, status, &RequestError{Reason: ErrHTTPStatus, StatusCode: status}
	}
	normalized, err := normalizeObject(body)
	if err != nil {
		return nil, status, &RequestError{Reason: ErrInvalidResponse, StatusCode: status}
	}
	return normalized, status, nil
}

func normalizeObject(body []byte) ([]byte, error) {
	body = bytes.TrimSpace(body)
	if len(body) > 0 && body[0] == '"' {
		var wrapped string
		if err := json.Unmarshal(body, &wrapped); err != nil {
			return nil, ErrInvalidResponse
		}
		body = bytes.TrimSpace([]byte(wrapped))
	}
	if len(body) == 0 || body[0] != '{' || !json.Valid(body) {
		return nil, ErrInvalidResponse
	}
	return body, nil
}

// registrationError maps transport failures to safe provider error categories.
func registrationError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, ErrAuthentication) {
		return integrations.ErrCredentials
	}
	var requestErr *RequestError
	if errors.As(err, &requestErr) && requestErr.StatusCode == http.StatusForbidden {
		return integrations.ErrPermission
	}
	return integrations.ErrDependency
}
