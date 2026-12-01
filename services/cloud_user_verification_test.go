package services_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
)

const verificationID = "00000000-0000-4000-8000-000000001234"

func readyObservation() rmm.CloudUserObservation {
	return rmm.CloudUserObservation{Found: true, Name: "trial", Provider: rmm.CloudUserProviderIBMGen2, Region: "us-south", State: rmm.CloudUserStateReady, HTTPStatus: 200}
}

func TestCloudUserVerificationReadyAndPending(t *testing.T) {
	for _, state := range []string{rmm.CloudUserStateReady, "CLOUDUSER_STATE_LOADING", ""} {
		t.Run(state, func(t *testing.T) {
			previous := time.Now().Add(-time.Hour).UTC()
			name := "trial"
			creator := &cloudCreator{user: &models.CloudUser{ID: verificationID, Name: name, Provider: "ibm", Region: "us-south", HasAPIKey: true, RegistrationStatus: models.CloudUserRegistered, RMMFriendlyName: &name, LastVerifiedAt: &previous, CreatedAt: previous, UpdatedAt: previous}}
			registrar := &cloudRegistrar{observation: readyObservation()}
			registrar.observation.State = state
			if state == "" {
				registrar.observation = rmm.CloudUserObservation{HTTPStatus: 200}
			}
			service, _ := services.NewCloudUserService(creator, registrar, services.CloudUserServiceConfig{OperationTimeout: 3 * time.Second})
			result, err := service.Verify(context.Background(), verificationID)
			if err != nil {
				t.Fatal(err)
			}
			if registrar.calls != 0 || registrar.lookups != 1 || creator.updates != 1 || time.Until(registrar.lookupDeadline) > 3*time.Second {
				t.Fatal("verification created a remote resource or did not bound lookup")
			}
			user := result.CloudUser
			if user.Name != name || user.Provider != "ibm" || user.Region != "us-south" || !user.CreatedAt.Equal(previous) || !user.HasAPIKey {
				t.Fatal("verification changed configuration identity")
			}
			if state == rmm.CloudUserStateReady {
				if user.RegistrationStatus != models.CloudUserRegistered || user.LastVerifiedAt == nil || !user.LastVerifiedAt.After(previous) || user.RMMFriendlyName == nil || *user.RMMFriendlyName != name || result.SubmissionStatus != "verified" {
					t.Fatal("Ready was not confirmed")
				}
			} else if user.RegistrationStatus != models.CloudUserPending || user.LastVerifiedAt != nil || result.SubmissionStatus != "unverified" {
				t.Fatal("unknown/missing state was inferred successful")
			}
			if state == "" && user.RMMFriendlyName != nil {
				t.Fatal("missing remote entry retained a friendly name")
			}
		})
	}
}

func TestCloudUserVerificationConflictsAndFailures(t *testing.T) {
	for _, kind := range []string{"provider", "region", "name", "stale update", "archived during lookup", "lookup failure", "timeout"} {
		t.Run(kind, func(t *testing.T) {
			user := &models.CloudUser{ID: verificationID, Name: "trial", Provider: "ibm", Region: "us-south", RegistrationStatus: models.CloudUserPending, UpdatedAt: time.Now().UTC()}
			before := *user
			creator := &cloudCreator{user: user}
			registrar := &cloudRegistrar{observation: readyObservation()}
			want := stores.ErrConflict
			switch kind {
			case "provider":
				registrar.observation.Provider = "OTHER"
			case "region":
				registrar.observation.Region = "eu-de"
			case "name":
				registrar.observation.Name = "different"
			case "stale update":
				creator.updateErr = stores.ErrConflict
			case "archived during lookup":
				creator.updateErr = stores.ErrNotFound
				want = stores.ErrNotFound
			case "lookup failure":
				registrar.lookupErr = rmm.ErrInvalidResponse
				want = rmm.ErrInvalidResponse
			case "timeout":
				registrar.lookupErr = context.DeadlineExceeded
				want = context.DeadlineExceeded
			}
			service, _ := services.NewCloudUserService(creator, registrar, services.CloudUserServiceConfig{})
			_, err := service.Verify(context.Background(), verificationID)
			if !errors.Is(err, want) || creator.updates != 0 || registrar.calls != 0 || !reflect.DeepEqual(before, *creator.user) {
				t.Fatalf("verification failure changed local state: %v", err)
			}
		})
	}
	creator := &cloudCreator{}
	registrar := &cloudRegistrar{}
	service, _ := services.NewCloudUserService(creator, registrar, services.CloudUserServiceConfig{})
	for _, id := range []string{"invalid", verificationID} {
		_, err := service.Verify(context.Background(), id)
		want := stores.ErrNotFound
		if id == "invalid" {
			want = stores.ErrInvalidInput
		}
		if !errors.Is(err, want) || registrar.lookups != 0 {
			t.Fatal("invalid/missing record reached RMM")
		}
	}
	archived := time.Now().UTC()
	creator.user = &models.CloudUser{ID: verificationID, ArchivedAt: &archived}
	if _, err := service.Verify(context.Background(), verificationID); !errors.Is(err, stores.ErrNotFound) || registrar.lookups != 0 {
		t.Fatal("archived record reached RMM")
	}
}

func TestCloudUserCreationReadBackAndTimeoutRecovery(t *testing.T) {
	for _, kind := range []string{"ready", "not ready", "timeout then ready", "timeout then missing", "timeout then lookup error", "caller cancelled", "rejected"} {
		t.Run(kind, func(t *testing.T) {
			creator := &cloudCreator{}
			registrar := &cloudRegistrar{result: rmm.CommandResult{HTTPStatus: 200}, observation: readyObservation()}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch kind {
			case "not ready":
				registrar.observation.State = "CLOUDUSER_STATE_LOADING"
			case "timeout then ready":
				registrar.err = context.DeadlineExceeded
			case "timeout then missing":
				registrar.err = context.DeadlineExceeded
				registrar.observation = rmm.CloudUserObservation{HTTPStatus: 200}
			case "timeout then lookup error":
				registrar.err = context.DeadlineExceeded
				registrar.lookupErr = rmm.ErrInvalidResponse
			case "caller cancelled":
				registrar.err = context.DeadlineExceeded
				registrar.onCreate = cancel
			case "rejected":
				registrar.err = &rmm.RequestError{Reason: rmm.ErrHTTPStatus, StatusCode: 400}
			}
			service, _ := services.NewCloudUserService(creator, registrar, services.CloudUserServiceConfig{})
			result, err := service.Create(ctx, services.CreateCloudUserInput{Name: "trial", Provider: "ibm", Region: "us-south", APIKey: "secret"})
			if registrar.calls != 1 {
				t.Fatal("creation was replayed")
			}
			switch kind {
			case "ready", "timeout then ready":
				if err != nil || result.CloudUser.RegistrationStatus != models.CloudUserRegistered || registrar.lookups != 1 {
					t.Fatal("ready read-back did not complete creation", err)
				}
			case "not ready":
				if err != nil || result.CloudUser.RegistrationStatus != models.CloudUserPending || registrar.lookups != 1 {
					t.Fatal("non-ready result not retained")
				}
			case "caller cancelled", "rejected":
				if err == nil || registrar.lookups != 0 {
					t.Fatal("lookup ran after explicit rejection/caller cancellation")
				}
			default:
				if !errors.Is(err, context.DeadlineExceeded) || registrar.lookups != 1 || creator.user.RegistrationStatus != models.CloudUserPending {
					t.Fatal("unresolved timeout not retained", err)
				}
			}
		})
	}
}
