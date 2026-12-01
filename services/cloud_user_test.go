package services_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
)

type cloudCreator struct {
	input     models.CreateCloudUser
	user      *models.CloudUser
	err       error
	calls     int
	updates   int
	updateErr error
}

func (s *cloudCreator) Create(ctx context.Context, input models.CreateCloudUser) (*models.CloudUser, error) {
	s.calls++
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if s.err != nil {
		return nil, s.err
	}
	s.input = input
	s.user = &models.CloudUser{ID: input.ID, Name: input.Name, Provider: "ibm", Region: input.Region, RegistrationStatus: models.CloudUserPending, HasAPIKey: true, UpdatedAt: time.Now().UTC()}
	return s.user, nil
}

func (s *cloudCreator) Get(ctx context.Context, id string) (*models.CloudUser, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if s.err != nil {
		return nil, s.err
	}
	if s.user == nil || s.user.ID != id {
		return nil, stores.ErrNotFound
	}
	copy := *s.user
	return &copy, nil
}

func (s *cloudCreator) UpdateRegistrationIfUnchanged(ctx context.Context, id string, expected time.Time, input models.UpdateCloudUserRegistration) (*models.CloudUser, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if s.updateErr != nil {
		return nil, s.updateErr
	}
	if s.user == nil || s.user.ID != id || s.user.ArchivedAt != nil {
		return nil, stores.ErrNotFound
	}
	if !s.user.UpdatedAt.Equal(expected) {
		return nil, stores.ErrConflict
	}
	s.updates++
	copy := *s.user
	copy.RegistrationStatus = input.RegistrationStatus
	copy.RMMFriendlyName = input.RMMFriendlyName
	copy.LastVerifiedAt = input.LastVerifiedAt
	copy.UpdatedAt = time.Now().UTC()
	s.user = &copy
	return &copy, nil
}

type cloudRegistrar struct {
	input          rmm.CloudUserInput
	result         rmm.CommandResult
	err            error
	calls          int
	deadline       time.Time
	lookups        int
	observation    rmm.CloudUserObservation
	lookupErr      error
	onLookup       func()
	onCreate       func()
	lookupDeadline time.Time
}

func (s *cloudRegistrar) ShowCloudUser(ctx context.Context, name string) (rmm.CloudUserObservation, error) {
	s.lookups++
	s.lookupDeadline, _ = ctx.Deadline()
	if s.onLookup != nil {
		s.onLookup()
	}
	if ctx.Err() != nil {
		return rmm.CloudUserObservation{}, ctx.Err()
	}
	return s.observation, s.lookupErr
}

func (s *cloudRegistrar) CreateCloudUser(ctx context.Context, input rmm.CloudUserInput) (rmm.CommandResult, error) {
	s.calls++
	s.input = input
	if s.onCreate != nil {
		s.onCreate()
	}
	s.deadline, _ = ctx.Deadline()
	return s.result, s.err
}

func TestCloudUserServicePersistsBeforeSubmission(t *testing.T) {
	creator := &cloudCreator{}
	registrar := &cloudRegistrar{result: rmm.CommandResult{HTTPStatus: 200,
		Diagnostics: rmm.CommandDiagnostics{MessageID: "RSP_ERROR", Message: "unknown --region"}}}
	service, err := services.NewCloudUserService(creator, registrar, services.CloudUserServiceConfig{})
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Create(context.Background(), services.CreateCloudUserInput{Name: " trial ", Provider: "ibm", Region: " us-south ", APIKey: " exact key "})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := utils.CanonicalUUID(creator.input.ID); err != nil {
		t.Fatal("service did not generate a UUID")
	}
	if creator.input.Name != "trial" || creator.input.Region != "us-south" || creator.input.APIKey != " exact key " || registrar.input.APIKey != " exact key " || registrar.calls != 1 {
		t.Fatal("normalized identity or exact credential not passed to both dependencies")
	}
	if result.CloudUser.ID != creator.input.ID || result.SubmissionStatus != "unverified" || result.RMMHTTPStatus != 200 || result.CloudUser.RegistrationStatus != models.CloudUserPending || result.CloudUser.LastVerifiedAt != nil || result.CloudUser.RMMFriendlyName != nil {
		t.Fatal("unverified submission incorrectly registered a cloud user")
	}
	if registrar.deadline.IsZero() || time.Until(registrar.deadline) > 180*time.Second {
		t.Fatal("operation has no bounded deadline")
	}
	if result.RMMDiagnostics != registrar.result.Diagnostics {
		t.Fatal("service dropped sanitized vendor diagnostics")
	}
	creator.err = stores.ErrAlreadyExists
	if _, err := service.Create(context.Background(), services.CreateCloudUserInput{Name: "trial", Provider: "ibm", Region: "us-south", APIKey: "another key"}); !errors.Is(err, stores.ErrAlreadyExists) || registrar.calls != 1 {
		t.Fatal("duplicate creation reached RMM")
	}
}

func TestCloudUserServiceValidationAndFailures(t *testing.T) {
	valid := services.CreateCloudUserInput{Name: "trial", Provider: "ibm", Region: "us-south", APIKey: "secret"}
	for _, mutate := range []func(*services.CreateCloudUserInput){
		func(i *services.CreateCloudUserInput) { i.Name = " " }, func(i *services.CreateCloudUserInput) { i.Name = strings.Repeat("x", 129) },
		func(i *services.CreateCloudUserInput) { i.Name = "name\n" + "bad" }, func(i *services.CreateCloudUserInput) { i.Provider = "softlayer" },
		func(i *services.CreateCloudUserInput) { i.Region = " " }, func(i *services.CreateCloudUserInput) { i.APIKey = " " },
	} {
		creator := &cloudCreator{}
		registrar := &cloudRegistrar{}
		service, _ := services.NewCloudUserService(creator, registrar, services.CloudUserServiceConfig{})
		input := valid
		mutate(&input)
		if _, err := service.Create(context.Background(), input); !errors.Is(err, stores.ErrInvalidInput) || creator.calls != 0 || registrar.calls != 0 {
			t.Fatal("invalid input caused an effect")
		}
	}
	for _, cause := range []error{context.DeadlineExceeded, context.Canceled, &rmm.RequestError{Reason: rmm.ErrHTTPStatus, StatusCode: 400}, &rmm.RequestError{Reason: rmm.ErrInvalidResponse, StatusCode: 200}, rmm.ErrTransport} {
		creator := &cloudCreator{}
		registrar := &cloudRegistrar{err: cause}
		service, _ := services.NewCloudUserService(creator, registrar, services.CloudUserServiceConfig{})
		_, err := service.Create(context.Background(), valid)
		var submission *services.CloudUserSubmissionError
		if !errors.As(err, &submission) || !errors.Is(err, cause) || creator.user == nil || submission.CloudUserID != creator.user.ID || registrar.calls != 1 || creator.user.RegistrationStatus != models.CloudUserPending {
			t.Fatalf("failure did not preserve pending identity or detectable cause: %v", err)
		}
	}
	creator := &cloudCreator{}
	registrar := &cloudRegistrar{}
	service, _ := services.NewCloudUserService(creator, registrar, services.CloudUserServiceConfig{})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Create(ctx, valid); !errors.Is(err, context.Canceled) || registrar.calls != 0 {
		t.Fatal("cancelled persistence reached RMM")
	}
}
