package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/labstack/echo/v5"
)

type ClassicPrecheckHandler struct {
	service *services.ClassicPrecheckService
}

func NewClassicPrecheckHandler(service *services.ClassicPrecheckService) *ClassicPrecheckHandler {
	return &ClassicPrecheckHandler{service: service}
}

// Run accepts transient credentials and renders only sanitized connection evidence.
func (h *ClassicPrecheckHandler) Run(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	media, _, err := mime.ParseMediaType(c.Request().Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return echo.NewHTTPError(400, "precheck requires a JSON request")
	}
	body := http.MaxBytesReader(c.Response(), c.Request().Body, 128*1024)
	defer func() { _ = body.Close() }()
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	var input models.RunClassicPrechecks
	err = decoder.Decode(&input)
	if err == nil {
		var extra any
		if next := decoder.Decode(&extra); next != io.EOF {
			if next == nil {
				err = errors.New("extra input")
			} else {
				err = next
			}
		}
	}
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		return echo.NewHTTPError(413, "precheck request is too large")
	}
	if err != nil || services.ValidateClassicPrechecks(&input) != nil {
		return echo.NewHTTPError(400, "invalid precheck configuration or selection")
	}
	if h.service == nil {
		return echo.NewHTTPError(503, "precheck credentials are not configured")
	}
	result, err := h.service.Run(c.Request().Context(), input)
	if err == nil {
		return c.JSON(200, result)
	}
	var network net.Error
	switch {
	case errors.Is(err, services.ErrPrecheckResultsNotSaved):
		return &precheckPersistenceError{}
	case errors.Is(err, services.ErrPrecheckBusy):
		c.Response().Header().Set("Retry-After", "5")
		return echo.NewHTTPError(429, "another precheck batch is running; try again later")
	case errors.Is(err, stores.ErrInvalidInput):
		return echo.NewHTTPError(400, "invalid precheck configuration or selection")
	case errors.Is(err, stores.ErrNotFound):
		return echo.NewHTTPError(404, "cloud user not found")
	case errors.Is(err, stores.ErrConflict):
		return echo.NewHTTPError(409, "selected inventory is unavailable or changed; reload inventory and select servers again")
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return &precheckTimeoutError{Stage: "batch", Message: "precheck batch did not complete before its deadline"}
	case errors.Is(err, context.Canceled):
		return echo.NewHTTPError(504, "precheck batch was interrupted")
	default:
		return echo.NewHTTPError(500, "unable to load saved precheck inventory")
	}
}

// precheckTimeoutError keeps logs and JSON sanitized while exposing a stable
// stage code to the frontend through Echo's centralized error handler.
type precheckTimeoutError struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
}

func (e *precheckTimeoutError) Error() string   { return e.Message }
func (e *precheckTimeoutError) StatusCode() int { return http.StatusGatewayTimeout }
func (e *precheckTimeoutError) MarshalJSON() ([]byte, error) {
	type response precheckTimeoutError
	return json.Marshal((*response)(e))
}

// Saved reads result history only; no credentials or connection probes are used.
func (h *ClassicPrecheckHandler) Saved(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	query, err := url.ParseQuery(c.Request().URL.RawQuery)
	if err != nil || len(query["cloud_user_id"]) != 1 || len(query["inventory_page_id"]) != 1 {
		return echo.NewHTTPError(400, "one cloud_user_id and inventory_page_id are required")
	}
	if h.service == nil {
		return echo.NewHTTPError(503, "saved prechecks are not configured")
	}
	result, err := h.service.Saved(c.Request().Context(), query.Get("cloud_user_id"), query.Get("inventory_page_id"))
	if err == nil {
		return c.JSON(200, result)
	}
	switch {
	case errors.Is(err, stores.ErrInvalidInput):
		return echo.NewHTTPError(400, "invalid saved precheck request")
	case errors.Is(err, stores.ErrNotFound):
		return echo.NewHTTPError(404, "cloud user not found")
	case errors.Is(err, stores.ErrConflict):
		return echo.NewHTTPError(409, "inventory page changed; reload saved inventory")
	default:
		return echo.NewHTTPError(500, "unable to load saved precheck results")
	}
}

type precheckPersistenceError struct{}

func (*precheckPersistenceError) Error() string {
	return "checks completed but results could not be saved; SSH key installation may have completed; do not automatically rerun"
}
func (*precheckPersistenceError) StatusCode() int { return http.StatusInternalServerError }
func (e *precheckPersistenceError) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{Code: "precheck_results_not_saved", Message: e.Error()})
}
