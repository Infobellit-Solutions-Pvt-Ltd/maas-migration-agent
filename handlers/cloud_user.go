package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/labstack/echo/v5"
)

type CreateCloudUserRequest struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Region   string `json:"region"`
	APIKey   string `json:"api_key"`
}

type CreateCloudUserResponse struct {
	ID                 string                             `json:"id"`
	Name               string                             `json:"name"`
	Provider           string                             `json:"provider"`
	Region             string                             `json:"region"`
	RegistrationStatus models.CloudUserRegistrationStatus `json:"registration_status"`
	SubmissionStatus   string                             `json:"submission_status"`
	RMMHTTPStatus      int                                `json:"rmm_http_status"`
	RMMDiagnostics     *RMMResponseDetails                `json:"rmm_diagnostics,omitempty"`
	RMMState           string                             `json:"rmm_state,omitempty"`
	LastVerifiedAt     *time.Time                         `json:"last_verified_at"`
}

// VerifyCloudUserResponse is the reconciliation result for an existing record.
type VerifyCloudUserResponse CreateCloudUserResponse

// RMMResponseDetails exposes sanitized vendor diagnostics without treating
// vendor message codes as proof of successful cloud-user creation.
type RMMResponseDetails struct {
	MessageID   string `json:"message_id,omitempty"`
	Message     string `json:"message,omitempty"`
	ErrorCode   string `json:"error_code,omitempty"`
	SuccessCode string `json:"success_code,omitempty"`
}

type CloudUserErrorResponse struct {
	Message            string                             `json:"message"`
	CloudUserID        string                             `json:"cloud_user_id"`
	RegistrationStatus models.CloudUserRegistrationStatus `json:"registration_status"`
	RMMHTTPStatus      int                                `json:"rmm_http_status,omitempty"`
	RMMDiagnostics     *RMMResponseDetails                `json:"rmm_diagnostics,omitempty"`
}

type CloudUserHandler struct{ service *services.CloudUserService }

// NewCloudUserHandler accepts nil to expose a 503 response while RMM is disabled.
func NewCloudUserHandler(service *services.CloudUserService) *CloudUserHandler {
	return &CloudUserHandler{service: service}
}

func (h *CloudUserHandler) Create(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	if h.service == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "MMM integration is not configured")
	}
	request, err := decodeCloudUserRequest(c)
	if err != nil {
		return err
	}
	result, err := h.service.Create(c.Request().Context(), services.CreateCloudUserInput{
		Name: request.Name, Provider: request.Provider, Region: request.Region, APIKey: request.APIKey,
	})
	var submission *services.CloudUserSubmissionError
	switch {
	case errors.As(err, &submission):
		return err
	case errors.Is(err, stores.ErrInvalidInput):
		return echo.NewHTTPError(http.StatusBadRequest, "invalid cloud user fields")
	case errors.Is(err, stores.ErrAlreadyExists):
		return echo.NewHTTPError(http.StatusConflict, "cloud user name already exists")
	case err != nil:
		return echo.NewHTTPError(http.StatusInternalServerError, "internal server error")
	}
	user := result.CloudUser
	status := http.StatusAccepted
	if user.RegistrationStatus == models.CloudUserRegistered {
		status = http.StatusCreated
	}
	return c.JSON(status, CreateCloudUserResponse{
		ID: user.ID, Name: user.Name, Provider: user.Provider, Region: user.Region,
		RegistrationStatus: user.RegistrationStatus, SubmissionStatus: result.SubmissionStatus,
		RMMHTTPStatus:  result.RMMHTTPStatus,
		RMMDiagnostics: rmmResponseDetails(result.RMMDiagnostics),
		RMMState:       result.RMMState, LastVerifiedAt: user.LastVerifiedAt,
	})
}

// Verify accepts no body and performs only read-only operations against RMM.
func (h *CloudUserHandler) Verify(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	if h.service == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "MMM integration is not configured")
	}
	_, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, 0))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "verification accepts no request body")
	}
	result, err := h.service.Verify(c.Request().Context(), c.Param("id"))
	var operation *services.CloudUserSubmissionError
	switch {
	case errors.As(err, &operation):
		return err
	case errors.Is(err, stores.ErrInvalidInput):
		return echo.NewHTTPError(http.StatusBadRequest, "invalid cloud user ID")
	case errors.Is(err, stores.ErrNotFound):
		return echo.NewHTTPError(http.StatusNotFound, "cloud user not found")
	case err != nil:
		return echo.NewHTTPError(http.StatusInternalServerError, "internal server error")
	}
	status := http.StatusAccepted
	if result.CloudUser.RegistrationStatus == models.CloudUserRegistered {
		status = http.StatusOK
	}
	user := result.CloudUser
	return c.JSON(status, VerifyCloudUserResponse{ID: user.ID, Name: user.Name, Provider: user.Provider, Region: user.Region,
		RegistrationStatus: user.RegistrationStatus, SubmissionStatus: result.SubmissionStatus, RMMHTTPStatus: result.RMMHTTPStatus,
		RMMState: result.RMMState, LastVerifiedAt: user.LastVerifiedAt})
}

// CloudUserHTTPErrorHandler adds safe persistence diagnostics to submission
// errors and delegates all existing application errors to the previous handler.
func CloudUserHTTPErrorHandler(next echo.HTTPErrorHandler) echo.HTTPErrorHandler {
	return func(c *echo.Context, err error) {
		// RequestLogger may already have rendered this error before Echo calls
		// the error handler again. Never append another body after commitment.
		if response, _ := echo.UnwrapResponse(c.Response()); response != nil && response.Committed {
			return
		}
		var submission *services.CloudUserSubmissionError
		if !errors.As(err, &submission) {
			next(c, err)
			return
		}
		status := http.StatusBadGateway
		message := "MMM submission could not be verified; local record retained"
		if errors.Is(err, context.DeadlineExceeded) {
			status = http.StatusGatewayTimeout
			message = "MMM request timed out; local record retained and remote outcome is unverified"
		}
		switch {
		case errors.Is(err, stores.ErrAlreadyExists):
			status = http.StatusConflict
			message = "MMM cloud user is already associated with another local record"
		case errors.Is(err, stores.ErrConflict):
			status = http.StatusConflict
			message = "cloud user configuration changed or does not match MMM"
		case errors.Is(err, stores.ErrNotFound):
			status = http.StatusNotFound
			message = "cloud user not found or archived"
		case errors.Is(err, stores.ErrInvalidInput):
			status = http.StatusBadRequest
			message = "invalid cloud user fields"
		case submission.LocalUpdateFailed && !errors.Is(err, context.DeadlineExceeded):
			status = http.StatusInternalServerError
			message = "could not save cloud user verification; local record retained"
		}
		registration := submission.RegistrationStatus
		if registration == "" {
			registration = models.CloudUserPending
		}
		_ = c.JSON(status, CloudUserErrorResponse{Message: message, CloudUserID: submission.CloudUserID,
			RegistrationStatus: registration, RMMHTTPStatus: submission.RMMHTTPStatus,
			RMMDiagnostics: rmmResponseDetails(submission.RMMDiagnostics)})
	}
}

func rmmResponseDetails(details rmm.CommandDiagnostics) *RMMResponseDetails {
	if details == (rmm.CommandDiagnostics{}) {
		return nil
	}
	return &RMMResponseDetails{MessageID: details.MessageID, Message: details.Message,
		ErrorCode: details.ErrorCode, SuccessCode: details.SuccessCode}
}

func decodeCloudUserRequest(c *echo.Context) (*CreateCloudUserRequest, error) {
	contentType, _, err := mime.ParseMediaType(c.Request().Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		return nil, echo.NewHTTPError(http.StatusUnsupportedMediaType, "content type must be application/json")
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, 16*1024))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, echo.NewHTTPError(http.StatusRequestEntityTooLarge, "request body too large")
		}
		return nil, echo.NewHTTPError(http.StatusBadRequest, "invalid cloud user request")
	}
	var request CreateCloudUserRequest
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "invalid cloud user request")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "invalid cloud user request")
	}
	return &request, nil
}
