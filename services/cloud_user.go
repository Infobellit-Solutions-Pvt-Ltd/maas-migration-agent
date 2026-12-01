package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
)

type CloudUserPersistence interface {
	Create(context.Context, models.CreateCloudUser) (*models.CloudUser, error)
	Get(context.Context, string) (*models.CloudUser, error)
	UpdateRegistrationIfUnchanged(context.Context, string, time.Time, models.UpdateCloudUserRegistration) (*models.CloudUser, error)
}

type CloudUserRegistrar interface {
	CreateCloudUser(context.Context, rmm.CloudUserInput) (rmm.CommandResult, error)
	ShowCloudUser(context.Context, string) (rmm.CloudUserObservation, error)
}

type CloudUserServiceConfig struct{ OperationTimeout time.Duration }

type CloudUserService struct {
	store            CloudUserPersistence
	registrar        CloudUserRegistrar
	operationTimeout time.Duration
}

func NewCloudUserService(store CloudUserPersistence, registrar CloudUserRegistrar, config CloudUserServiceConfig) (*CloudUserService, error) {
	if store == nil || registrar == nil || config.OperationTimeout < 0 {
		return nil, errors.New("invalid cloud user service configuration")
	}
	if config.OperationTimeout == 0 {
		config.OperationTimeout = 180 * time.Second
	}
	return &CloudUserService{store: store, registrar: registrar, operationTimeout: config.OperationTimeout}, nil
}

type CreateCloudUserInput struct {
	Name     string
	Provider string
	Region   string
	APIKey   string `json:"-"`
}

type CloudUserSubmission struct {
	CloudUser        *models.CloudUser
	SubmissionStatus string
	RMMHTTPStatus    int
	RMMDiagnostics   rmm.CommandDiagnostics
	RMMState         string
}

// CloudUserSubmissionError retains the local identity and current registration.
// It never instructs a caller to delete a record or replay remote creation.
type CloudUserSubmissionError struct {
	CloudUserID        string
	RegistrationStatus models.CloudUserRegistrationStatus
	RMMHTTPStatus      int
	RMMDiagnostics     rmm.CommandDiagnostics
	LocalUpdateFailed  bool
	Cause              error
}

func (e *CloudUserSubmissionError) Error() string { return "MMM submission is not verified" }
func (e *CloudUserSubmissionError) Unwrap() error { return e.Cause }

func (s *CloudUserService) Create(ctx context.Context, input CreateCloudUserInput) (*CloudUserSubmission, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.Region = strings.TrimSpace(input.Region)
	validName := input.Name != "" && utf8.RuneCountInString(input.Name) <= 128 && !strings.ContainsFunc(input.Name, unicode.IsControl)
	validRegion := input.Region != "" && !strings.ContainsFunc(input.Region, unicode.IsControl)
	if input.Provider != "ibm" || !validName || !validRegion || strings.TrimSpace(input.APIKey) == "" {
		return nil, fmt.Errorf("create cloud user: invalid fields: %w", stores.ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(ctx, s.operationTimeout)
	defer cancel()
	id, err := utils.NewUUID()
	if err != nil {
		return nil, errors.New("failed to generate cloud user identifier")
	}
	user, err := s.store.Create(ctx, models.CreateCloudUser{ID: id, Name: input.Name, Region: input.Region, APIKey: input.APIKey})
	if err != nil {
		return nil, fmt.Errorf("create cloud user: %w", err)
	}
	created, err := s.registrar.CreateCloudUser(ctx, rmm.CloudUserInput{Name: user.Name, Region: user.Region, APIKey: input.APIKey})
	if err != nil {
		failure := cloudOperationError(user, created.HTTPStatus, err)
		failure.RMMDiagnostics = created.Diagnostics
		// A per-request timeout can leave budget for one read-only reconciliation.
		// Never repeat the creation command or detach from the caller's context.
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			verified, verifyErr := s.verifyUser(ctx, user)
			if verifyErr == nil && verified.CloudUser.RegistrationStatus == models.CloudUserRegistered {
				verified.RMMDiagnostics = created.Diagnostics
				return verified, nil
			}
		}
		return nil, failure
	}
	verified, err := s.verifyUser(ctx, user)
	if err != nil {
		return nil, err
	}
	verified.RMMHTTPStatus = created.HTTPStatus
	verified.RMMDiagnostics = created.Diagnostics
	return verified, nil
}

// Verify reconciles a previously created local record without ever creating a
// remote cloud user, including records left pending after an uncertain timeout.
func (s *CloudUserService) Verify(ctx context.Context, id string) (*CloudUserSubmission, error) {
	id, err := utils.CanonicalUUID(id)
	if err != nil {
		return nil, fmt.Errorf("invalid cloud user ID: %w", stores.ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(ctx, s.operationTimeout)
	defer cancel()
	user, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if user.ArchivedAt != nil {
		return nil, stores.ErrNotFound
	}
	return s.verifyUser(ctx, user)
}

func (s *CloudUserService) verifyUser(ctx context.Context, user *models.CloudUser) (*CloudUserSubmission, error) {
	observation, err := s.registrar.ShowCloudUser(ctx, user.Name)
	if err != nil {
		return nil, cloudOperationError(user, observation.HTTPStatus, err)
	}
	if observation.Found && (observation.Name != user.Name || observation.Provider != rmm.CloudUserProviderIBMGen2 || observation.Region != user.Region) {
		return nil, cloudOperationError(user, observation.HTTPStatus, stores.ErrConflict)
	}
	input := models.UpdateCloudUserRegistration{RegistrationStatus: models.CloudUserPending}
	if observation.Found {
		input.RMMFriendlyName = &observation.Name
		if observation.State == rmm.CloudUserStateReady {
			now := time.Now().UTC()
			input.RegistrationStatus = models.CloudUserRegistered
			input.LastVerifiedAt = &now
		}
	}
	updated, err := s.store.UpdateRegistrationIfUnchanged(ctx, user.ID, user.UpdatedAt, input)
	if err != nil {
		failure := cloudOperationError(user, observation.HTTPStatus, err)
		failure.LocalUpdateFailed = true
		return nil, failure
	}
	submissionStatus := "unverified"
	if updated.RegistrationStatus == models.CloudUserRegistered {
		submissionStatus = "verified"
	}
	return &CloudUserSubmission{CloudUser: updated, SubmissionStatus: submissionStatus, RMMHTTPStatus: observation.HTTPStatus, RMMState: observation.State}, nil
}

func cloudOperationError(user *models.CloudUser, status int, cause error) *CloudUserSubmissionError {
	var requestErr *rmm.RequestError
	if errors.As(cause, &requestErr) {
		status = requestErr.StatusCode
	}
	return &CloudUserSubmissionError{CloudUserID: user.ID, RegistrationStatus: user.RegistrationStatus, RMMHTTPStatus: status, Cause: cause}
}
