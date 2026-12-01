package handlers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/handlers"
	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
)

const verifyID = "00000000-0000-4000-8000-000000001234"

func callVerify(t *testing.T, d *trialDependencies, id, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	e := trialEndpoint(t, d, false)
	req := httptest.NewRequest("POST", "/api/v1/cloud-users/"+id+"/verify", strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)
	return rec
}
func verificationDependencies() *trialDependencies {
	return &trialDependencies{user: &models.CloudUser{ID: verifyID, Name: "trial", Provider: "ibm", Region: "us-south", UpdatedAt: time.Now().UTC(), RegistrationStatus: models.CloudUserPending}, observation: rmm.CloudUserObservation{Found: true, Name: "trial", Provider: rmm.CloudUserProviderIBMGen2, Region: "us-south", State: rmm.CloudUserStateReady, HTTPStatus: 200}}
}

func TestVerifyCloudUserHTTP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*trialDependencies)
		status int
	}{
		{name: "ready", status: 200},
		{name: "missing remote", change: func(d *trialDependencies) { d.observation = rmm.CloudUserObservation{HTTPStatus: 200} }, status: 202},
		{name: "non-ready", change: func(d *trialDependencies) { d.observation.State = "CLOUDUSER_STATE_LOADING" }, status: 202},
		{name: "wrong provider", change: func(d *trialDependencies) { d.observation.Provider = "OTHER" }, status: 409},
		{name: "wrong region", change: func(d *trialDependencies) { d.observation.Region = "eu-de" }, status: 409},
		{name: "archived", change: func(d *trialDependencies) { now := time.Now(); d.user.ArchivedAt = &now }, status: 404},
		{name: "lookup error", change: func(d *trialDependencies) { d.lookupErr = errors.New("secret upstream details") }, status: 502},
		{name: "timeout", change: func(d *trialDependencies) { d.lookupErr = context.DeadlineExceeded }, status: 504},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := verificationDependencies()
			if tc.change != nil {
				tc.change(d)
			}
			rec := callVerify(t, d, verifyID, "", "valid-test-token")
			if rec.Code != tc.status || d.creates != 0 || d.submissions != 0 || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Verify() status=%d, want %d; creates=%d", rec.Code, tc.status, d.creates)
			}
			if strings.Contains(rec.Body.String(), "secret") {
				t.Fatal("verification exposed upstream details")
			}
			if tc.status == 200 {
				var result handlers.VerifyCloudUserResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.RegistrationStatus != models.CloudUserRegistered || result.LastVerifiedAt == nil || result.RMMState != rmm.CloudUserStateReady {
					t.Fatal("Ready response did not include verified metadata")
				}
			}
		})
	}
	for _, tc := range []struct {
		id, body, token string
		status          int
	}{
		{id: verifyID, status: 401},
		{id: "bad", token: "valid-test-token", status: 400},
		{id: "00000000-0000-4000-8000-000000009999", token: "valid-test-token", status: 404},
		{id: verifyID, body: `{}`, token: "valid-test-token", status: 400},
	} {
		d := verificationDependencies()
		rec := callVerify(t, d, tc.id, tc.body, tc.token)
		if rec.Code != tc.status || d.creates != 0 || d.submissions != 0 || d.lookups != 0 {
			t.Fatalf("invalid verification reached RMM or wrong status: %d", rec.Code)
		}
	}
}

func TestCreateReturns201OnlyAfterReadyReadBack(t *testing.T) {
	d := verificationDependencies()
	e := trialEndpoint(t, d, false)
	response := callTrial(e, trialJSON, "application/json", "valid-test-token")
	var result handlers.CreateCloudUserResponse
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || response.Code != 201 || result.SubmissionStatus != "verified" || result.LastVerifiedAt == nil || d.submissions != 1 || d.lookups != 1 {
		t.Fatalf("ready creation did not return 201: %d", response.Code)
	}
}
