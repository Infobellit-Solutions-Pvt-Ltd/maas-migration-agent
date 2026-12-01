package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"github.com/abdul-manaf-2/maas-lite/middlewares"
	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/labstack/echo/v5"
)

const maxLoginBodyBytes = 16 * 1024

type AuthHandler struct {
	auth *services.AuthService
}

func NewAuthHandler(auth *services.AuthService) *AuthHandler {
	return &AuthHandler{auth: auth}
}

// RegisterAuthRoutes returns the group future wrapper endpoints must use.
func RegisterAuthRoutes(e *echo.Echo, auth *services.AuthService) *echo.Group {
	handler := NewAuthHandler(auth)
	e.POST("/auth/login", handler.Login, middlewares.LoginRateLimit())
	protected := e.Group("/api/v1", middlewares.JWT(auth))
	protected.GET("/me", handler.Me)
	return protected
}

// Login validates the HTTP request and maps the service result to LoginResponse.
// Errors are rendered by Echo's centralized HTTP error handler.
func (h *AuthHandler) Login(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	request, err := decodeLoginRequest(c)
	if err != nil {
		return err
	}
	result, err := h.auth.Authenticate(c.Request().Context(), request.Username, request.Password)
	if errors.Is(err, services.ErrInvalidCredentials) {
		return echo.NewHTTPError(http.StatusUnauthorized, "invalid credentials")
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "internal server error")
	}
	return c.JSON(http.StatusOK, LoginResponse{
		AccessToken:      result.AccessToken,
		TokenType:        result.TokenType,
		ExpiresInSeconds: result.ExpiresInSeconds,
	})
}

// Me uses the identity from JWT middleware; clients cannot choose another user.
func (h *AuthHandler) Me(c *echo.Context) error {
	identity, ok := middlewares.CurrentUser(c)
	if !ok {
		return middlewares.Unauthorized(c)
	}
	user, err := h.auth.GetUser(c.Request().Context(), identity.ID)
	if errors.Is(err, stores.ErrNotFound) {
		return middlewares.Unauthorized(c)
	}
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "internal server error")
	}
	return c.JSON(http.StatusOK, CurrentUserResponse{
		ID:        user.ID,
		Username:  user.Username,
		CreatedAt: user.CreatedAt,
	})
}

// Decode only the JSON body, with strict fields and one document. Using a
// dedicated decoder preserves these checks rather than binding other sources.
func decodeLoginRequest(c *echo.Context) (*LoginRequest, error) {
	contentType, _, err := mime.ParseMediaType(c.Request().Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		return nil, echo.NewHTTPError(http.StatusUnsupportedMediaType, "content type must be application/json")
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Response(), c.Request().Body, maxLoginBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, echo.NewHTTPError(http.StatusRequestEntityTooLarge, "request body too large")
		}
		return nil, invalidLoginRequest()
	}
	var request LoginRequest
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return nil, invalidLoginRequest()
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, invalidLoginRequest()
	}
	if !models.ValidUsername(models.NormalizeUsername(request.Username)) {
		return nil, invalidLoginRequest()
	}
	if len(request.Password) == 0 || len(request.Password) > 72 {
		return nil, invalidLoginRequest()
	}
	return &request, nil
}

func invalidLoginRequest() error {
	return echo.NewHTTPError(http.StatusBadRequest, "invalid login request")
}
