package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/handlers"
	"github.com/abdul-manaf-2/maas-lite/middlewares"
	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"
)

type trialDependencies struct {
	creates, submissions  int
	storeErr, upstreamErr error
	diagnostics           rmm.CommandDiagnostics
	user                  *models.CloudUser
	observation           rmm.CloudUserObservation
	lookupErr             error
	lookups               int
}

func (d *trialDependencies) Create(_ context.Context, input models.CreateCloudUser) (*models.CloudUser, error) {
	d.creates++
	if d.storeErr != nil {
		return nil, d.storeErr
	}
	d.user = &models.CloudUser{ID: input.ID, Name: input.Name, Provider: "ibm", Region: input.Region, RegistrationStatus: models.CloudUserPending, UpdatedAt: time.Now().UTC()}
	return d.user, nil
}

func (d *trialDependencies) Get(_ context.Context, id string) (*models.CloudUser, error) {
	if d.user == nil || d.user.ID != id {
		return nil, stores.ErrNotFound
	}
	return d.user, nil
}
func (d *trialDependencies) UpdateRegistrationIfUnchanged(_ context.Context, id string, expected time.Time, input models.UpdateCloudUserRegistration) (*models.CloudUser, error) {
	if d.user == nil || d.user.ID != id {
		return nil, stores.ErrNotFound
	}
	if !d.user.UpdatedAt.Equal(expected) {
		return nil, stores.ErrConflict
	}
	copy := *d.user
	copy.RegistrationStatus = input.RegistrationStatus
	copy.RMMFriendlyName = input.RMMFriendlyName
	copy.LastVerifiedAt = input.LastVerifiedAt
	copy.UpdatedAt = time.Now().UTC()
	d.user = &copy
	return &copy, nil
}
func (d *trialDependencies) ShowCloudUser(context.Context, string) (rmm.CloudUserObservation, error) {
	d.lookups++
	return d.observation, d.lookupErr
}
func (d *trialDependencies) CreateCloudUser(context.Context, rmm.CloudUserInput) (rmm.CommandResult, error) {
	d.submissions++
	return rmm.CommandResult{HTTPStatus: 200, Diagnostics: d.diagnostics}, d.upstreamErr
}
func (d *trialDependencies) ValidateToken(token string) (string, error) {
	if token != "valid-test-token" {
		return "", errors.New("invalid token")
	}
	return "00000000-0000-4000-8000-000000000001", nil
}

func trialEndpoint(t *testing.T, d *trialDependencies, disabled bool) *echo.Echo {
	t.Helper()
	e := echo.New()
	e.HTTPErrorHandler = handlers.CloudUserHTTPErrorHandler(e.HTTPErrorHandler)
	var service *services.CloudUserService
	if !disabled {
		var err error
		service, err = services.NewCloudUserService(d, d, services.CloudUserServiceConfig{})
		if err != nil {
			t.Fatal(err)
		}
	}
	group := e.Group("/api/v1", middlewares.JWT(d))
	handler := handlers.NewCloudUserHandler(service)
	group.POST("/cloud-users", handler.Create)
	group.POST("/cloud-users/:id/verify", handler.Verify)
	return e
}

func callTrial(e *echo.Echo, body, media, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/v1/cloud-users", strings.NewReader(body))
	req.Header.Set("Content-Type", media)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}

const trialJSON = `{"name":"trial","provider":"ibm","region":"us-south","api_key":"secret-API-key"}`

func TestCloudUserEndpointProtectionAndAcceptance(t *testing.T) {
	d := &trialDependencies{}
	e := trialEndpoint(t, d, false)
	for _, token := range []string{"", "bad-token"} {
		rec := callTrial(e, trialJSON, "application/json", token)
		if rec.Code != 401 || d.creates != 0 || d.submissions != 0 {
			t.Fatal("unauthenticated request caused an effect")
		}
	}
	rec := callTrial(e, trialJSON, "application/json", "valid-test-token")
	var response handlers.CreateCloudUserResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != 202 || response.ID == "" || response.RegistrationStatus != models.CloudUserPending || response.SubmissionStatus != "unverified" || response.RMMHTTPStatus != 200 || d.submissions != 1 {
		t.Fatalf("incorrect trial acceptance: status=%d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret-API-key") || strings.Contains(rec.Body.String(), "api_key") || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("response exposed credentials or lacked no-store")
	}
	d.storeErr = stores.ErrAlreadyExists
	if duplicate := callTrial(e, trialJSON, "application/json", "valid-test-token"); duplicate.Code != 409 || d.submissions != 1 {
		t.Fatal("duplicate reached RMM")
	}
	disabled := trialEndpoint(t, &trialDependencies{}, true)
	if rec := callTrial(disabled, trialJSON, "application/json", "valid-test-token"); rec.Code != 503 {
		t.Fatal("disabled integration did not return 503")
	}
}

func TestCloudUserEndpointRequestBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, body, media string
		status            int
	}{
		{name: "media", body: trialJSON, media: "text/plain", status: 415},
		{name: "malformed", body: `{`, media: "application/json", status: 400},
		{name: "null", body: `null`, media: "application/json", status: 400},
		{name: "array", body: `[]`, media: "application/json", status: 400},
		{name: "unknown field", body: `{"name":"trial","provider":"ibm","region":"us-south","api_key":"secret","cmd":"anything"}`, media: "application/json", status: 400},
		{name: "multiple documents", body: trialJSON + ` {}`, media: "application/json", status: 400},
		{name: "oversized", body: strings.Repeat(" ", 16*1024) + trialJSON, media: "application/json", status: 413},
		{name: "unsupported provider", body: strings.Replace(trialJSON, `"ibm"`, `"aws"`, 1), media: "application/json", status: 400},
		{name: "missing key", body: `{"name":"trial","provider":"ibm","region":"us-south"}`, media: "application/json", status: 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &trialDependencies{}
			rec := callTrial(trialEndpoint(t, d, false), tc.body, tc.media, "valid-test-token")
			if rec.Code != tc.status || d.creates != 0 || d.submissions != 0 {
				t.Fatalf("invalid boundary caused effect or wrong status: %d", rec.Code)
			}
		})
	}
}

func TestCloudUserEndpointSanitizedErrors(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		cause                  error
		status, upstreamStatus int
	}{
		{name: "rejected", cause: &rmm.RequestError{Reason: rmm.ErrHTTPStatus, StatusCode: 400}, status: 502, upstreamStatus: 400},
		{name: "authentication", cause: &rmm.RequestError{Reason: rmm.ErrAuthentication, StatusCode: 401}, status: 502, upstreamStatus: 401},
		{name: "timeout", cause: context.DeadlineExceeded, status: 504, upstreamStatus: 200},
		{name: "transport", cause: errors.New("password and raw vendor body must not escape"), status: 502, upstreamStatus: 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &trialDependencies{upstreamErr: tc.cause}
			rec := callTrial(trialEndpoint(t, d, false), trialJSON, "application/json", "valid-test-token")
			var response handlers.CloudUserErrorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != tc.status || response.CloudUserID == "" || response.RegistrationStatus != models.CloudUserPending || response.RMMHTTPStatus != tc.upstreamStatus || d.creates != 1 || d.submissions != 1 {
				t.Fatalf("incorrect retained-record error response: %d", rec.Code)
			}
			if strings.Contains(rec.Body.String(), "password") || strings.Contains(rec.Body.String(), "secret-API-key") {
				t.Fatal("operation error exposed sensitive details")
			}
		})
	}
	d := &trialDependencies{storeErr: errors.New("private database details")}
	rec := callTrial(trialEndpoint(t, d, false), trialJSON, "application/json", "valid-test-token")
	if rec.Code != http.StatusInternalServerError || d.submissions != 0 || strings.Contains(rec.Body.String(), "private") {
		t.Fatal("persistence failure was not sanitized or reached RMM")
	}
}

func TestCloudUserErrorIsWrittenOnceWithRequestLogger(t *testing.T) {
	d := &trialDependencies{upstreamErr: context.DeadlineExceeded}
	e := trialEndpoint(t, d, false)
	// Match application startup: this middleware invokes the global error
	// handler, then returns the same error to Echo for final handling.
	e.Use(middleware.RequestLogger())
	response := callTrial(e, trialJSON, "application/json", "valid-test-token")
	var body handlers.CloudUserErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("expected one JSON error response, got invalid JSON: %v", err)
	}
	if response.Code != http.StatusGatewayTimeout || body.CloudUserID == "" || body.RegistrationStatus != models.CloudUserPending || d.submissions != 1 {
		t.Fatalf("unexpected timeout response or repeated submission: status=%d, submissions=%d", response.Code, d.submissions)
	}
}

func TestCloudUserEndpointExposesSanitizedDiagnosticsWithoutRegistration(t *testing.T) {
	d := &trialDependencies{diagnostics: rmm.CommandDiagnostics{MessageID: "RSP_ERROR", ErrorCode: "INVALID_ARGUMENT", Message: "unknown argument --region"}}
	e := trialEndpoint(t, d, false)
	response := callTrial(e, trialJSON, "application/json", "valid-test-token")
	var body handlers.CreateCloudUserResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if response.Code != 202 || body.SubmissionStatus != "unverified" || body.RegistrationStatus != models.CloudUserPending || body.RMMDiagnostics == nil || body.RMMDiagnostics.ErrorCode != "INVALID_ARGUMENT" || body.RMMDiagnostics.Message != "unknown argument --region" {
		t.Fatal("response dropped vendor evidence or incorrectly confirmed registration")
	}
	d.upstreamErr = &rmm.RequestError{Reason: rmm.ErrHTTPStatus, StatusCode: 400}
	response = callTrial(e, trialJSON, "application/json", "valid-test-token")
	var failure handlers.CloudUserErrorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &failure); err != nil || response.Code != 502 || failure.RMMDiagnostics == nil || failure.RMMDiagnostics.MessageID != "RSP_ERROR" {
		t.Fatal("submission failure dropped vendor evidence")
	}
}
