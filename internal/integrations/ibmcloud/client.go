// Package ibmcloud collects metadata for IAM-visible Resource Controller instances.
package ibmcloud

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

const maxResponseBytes = 8 << 20

// Config bounds read-only collection and supplies trusted HTTPS endpoints.
type Config struct {
	IAMURL     string
	BaseURL    string
	Timeout    time.Duration
	PageSize   int
	MaxPages   int
	HTTPClient *http.Client
}

// Client keeps credentials and access tokens scoped to one collection invocation.
type Client struct {
	iamURL, baseURL    string
	http               *http.Client
	pageSize, maxPages int
}

// NewClient validates configuration without making a network request.
func NewClient(cfg Config) (*Client, error) {
	if cfg.IAMURL == "" {
		cfg.IAMURL = "https://iam.cloud.ibm.com/identity/token"
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://resource-controller.cloud.ibm.com"
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	if cfg.PageSize == 0 {
		cfg.PageSize = 200
	}
	if cfg.MaxPages == 0 {
		cfg.MaxPages = 100
	}
	if !validEndpoint(cfg.IAMURL) || !validEndpoint(cfg.BaseURL) || cfg.Timeout <= 0 || cfg.PageSize < 1 || cfg.PageSize > 1000 || cfg.MaxPages < 1 || cfg.MaxPages > 10000 {
		return nil, integrations.ErrInvalid
	}
	client := http.Client{}
	if cfg.HTTPClient != nil {
		client = *cfg.HTTPClient
	} else {
		transport, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			return nil, integrations.ErrInvalid
		}
		client.Transport = transport.Clone()
	}
	client.Timeout = cfg.Timeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{iamURL: cfg.IAMURL, baseURL: strings.TrimRight(cfg.BaseURL, "/"), http: &client, pageSize: cfg.PageSize, maxPages: cfg.MaxPages}, nil
}

// Close releases idle HTTP connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// CollectInventory exchanges the key once and lists visible service-instance metadata.
// Resource Controller visibility is permission-scoped, not proof of account-wide access.
// It never requests resource keys, parameters, service credentials or deprecated bindings.
func (c *Client) CollectInventory(ctx context.Context, apiKey string) (classic.Inventory, error) {
	inv := classic.Inventory{Resources: []classic.Resource{}, Categories: []classic.Category{{Kind: "managed_service"}}}
	if strings.TrimSpace(apiKey) == "" || len(apiKey) > 4096 {
		return inv, integrations.ErrInvalid
	}
	token, err := c.accessToken(ctx, apiKey)
	if err == nil {
		inv.Resources, err = c.instances(ctx, token, apiKey)
	}
	category := &inv.Categories[0]
	category.Count = len(inv.Resources)
	category.Complete = err == nil
	if err != nil {
		category.ErrorCode, category.ErrorDescription = diagnostic(err)
	}
	return inv, err
}

func (c *Client) accessToken(ctx context.Context, key string) (string, error) {
	form := url.Values{"grant_type": {"urn:ibm:params:oauth:grant-type:apikey"}, "apikey": {key}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.iamURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", integrations.ErrInvalid
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var response struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	if err = c.request(ctx, request, &response); err != nil {
		return "", err
	}
	if response.AccessToken == "" || len(response.AccessToken) > 64<<10 || strings.ContainsAny(response.AccessToken, "\r\n") || !strings.EqualFold(response.TokenType, "Bearer") {
		return "", integrations.Diagnostic("provider_response_decode_failed")
	}
	return response.AccessToken, nil
}

type instance struct {
	ID              string `json:"id"`
	GUID            string `json:"guid"`
	CRN             string `json:"crn"`
	Name            string `json:"name"`
	AccountID       string `json:"account_id"`
	RegionID        string `json:"region_id"`
	ResourceID      string `json:"resource_id"`
	ResourcePlanID  string `json:"resource_plan_id"`
	ResourceGroupID string `json:"resource_group_id"`
	TargetCRN       string `json:"target_crn"`
	State           string `json:"state"`
	Type            string `json:"type"`
}

func (c *Client) instances(ctx context.Context, token, key string) ([]classic.Resource, error) {
	result := []classic.Resource{}
	seen := map[string]bool{}
	pages := map[string]bool{}
	next := c.baseURL + "/v2/resource_instances?limit=" + strconv.Itoa(c.pageSize) + "&type=service_instance"
	account := ""
	for page := 0; page < c.maxPages; page++ {
		if pages[next] {
			return result, integrations.Diagnostic("provider_pagination_invalid")
		}
		pages[next] = true
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return result, integrations.Diagnostic("provider_pagination_invalid")
		}
		request.Header.Set("Authorization", "Bearer "+token)
		var response struct {
			Resources []instance `json:"resources"`
			NextURL   string     `json:"next_url"`
			RowsCount *int       `json:"rows_count"`
		}
		if err = c.request(ctx, request, &response); err != nil {
			return result, err
		}
		if response.Resources == nil || len(response.Resources) > c.pageSize || (response.RowsCount != nil && *response.RowsCount != len(response.Resources)) {
			return result, integrations.Diagnostic("provider_response_decode_failed")
		}
		for _, row := range response.Resources {
			if row.GUID == "" || row.CRN == "" || row.AccountID == "" || row.ResourceID == "" || seen[row.GUID] || (account != "" && row.AccountID != account) || row.Type != "service_instance" {
				return result, integrations.Diagnostic("provider_identity_conflict")
			}
			account = row.AccountID
			seen[row.GUID] = true
			r := classic.Resource{Kind: "managed_service", ID: row.GUID, Name: row.Name, ManagedService: &classic.ManagedService{CloudAccountID: row.AccountID, CRN: row.CRN, Region: row.RegionID, ServiceID: row.ResourceID, PlanID: row.ResourcePlanID, ResourceGroupID: row.ResourceGroupID, State: row.State, Type: row.Type, DeploymentCRN: row.TargetCRN}}
			redact(&r, key, token)
			result = append(result, r)
		}
		if response.NextURL == "" {
			return result, nil
		}
		if len(response.Resources) == 0 {
			return result, integrations.Diagnostic("provider_pagination_invalid")
		}
		next, err = c.nextPage(response.NextURL)
		if err != nil {
			return result, err
		}
	}
	return result, integrations.ErrLimit
}

// nextPage uses only a validated cursor. Provider links cannot change host or path.
func (c *Client) nextPage(raw string) (string, error) {
	base, _ := url.Parse(c.baseURL)
	link, err := url.Parse(raw)
	if err != nil || link.User != nil || link.Fragment != "" {
		return "", integrations.Diagnostic("provider_pagination_invalid")
	}
	if link.IsAbs() && (link.Scheme != base.Scheme || link.Host != base.Host) {
		return "", integrations.Diagnostic("provider_pagination_invalid")
	}
	if link.Host != "" && link.Host != base.Host {
		return "", integrations.Diagnostic("provider_pagination_invalid")
	}
	if link.Path != "/v2/resource_instances" {
		return "", integrations.Diagnostic("provider_pagination_invalid")
	}
	query, err := url.ParseQuery(link.RawQuery)
	if err != nil || len(query["start"]) != 1 || query.Get("start") == "" || len(query.Get("start")) > 8192 {
		return "", integrations.Diagnostic("provider_pagination_invalid")
	}
	return c.baseURL + "/v2/resource_instances?" + url.Values{"start": {query.Get("start")}}.Encode(), nil
}

func (c *Client) request(ctx context.Context, request *http.Request, destination any) error {
	request.Header.Set("Accept", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return requestError(ctx, err)
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return integrations.ErrCredentials
	case http.StatusForbidden:
		return integrations.ErrPermission
	default:
		return integrations.Unavailable(response.StatusCode, integrations.Diagnostic("provider_http_error"))
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return requestError(ctx, err)
	}
	if len(data) > maxResponseBytes {
		return integrations.ErrLimit
	}
	if json.Unmarshal(data, destination) != nil {
		return integrations.Diagnostic("provider_response_decode_failed")
	}
	return nil
}

func validEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && !strings.Contains(raw, "#")
}

func diagnostic(err error) (string, string) {
	var provider *integrations.ProviderError
	if errors.As(err, &provider) {
		return provider.Code(), provider.Description()
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "collection_cancelled", "Managed-service collection was cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "provider_timeout", "IBM Cloud request timed out"
	case errors.Is(err, integrations.ErrCredentials):
		return "credentials_rejected", "IBM Cloud rejected authentication"
	case errors.Is(err, integrations.ErrPermission):
		return "permission_denied", "IBM Cloud denied resource access"
	case errors.Is(err, integrations.ErrLimit):
		return "collection_limit", "Managed-service collection exceeded a configured limit"
	default:
		return "collection_failed", "Managed-service collection failed"
	}
}

func redact(r *classic.Resource, secrets ...string) {
	fields := []*string{&r.ID, &r.Name, &r.ManagedService.CloudAccountID, &r.ManagedService.CRN, &r.ManagedService.Region, &r.ManagedService.ServiceID, &r.ManagedService.PlanID, &r.ManagedService.ResourceGroupID, &r.ManagedService.State, &r.ManagedService.Type, &r.ManagedService.DeploymentCRN}
	for _, field := range fields {
		for _, secret := range secrets {
			if secret != "" {
				*field = strings.ReplaceAll(*field, secret, "[REDACTED]")
			}
		}
	}
}

func requestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return errors.Join(context.DeadlineExceeded, integrations.Diagnostic("provider_timeout"))
	}
	return integrations.Diagnostic("provider_transport_error")
}
