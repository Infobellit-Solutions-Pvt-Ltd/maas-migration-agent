package handlers

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"

	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"

	"github.com/labstack/echo/v5"
)

// ClassicInventoryHandler serves virtual and bare-metal inventory.
type ClassicInventoryHandler struct {
	service *services.ClassicInventoryService
}

// NewClassicInventoryHandler accepts nil when Classic inventory is disabled.
func NewClassicInventoryHandler(service *services.ClassicInventoryService) *ClassicInventoryHandler {
	return &ClassicInventoryHandler{service: service}
}

// ListServers requires a saved cloud_user_id and optional pagination parameters.
func (h *ClassicInventoryHandler) ListServers(c *echo.Context) error { return h.page(c, false) }

// RefreshServers explicitly fetches and replaces one saved page.
func (h *ClassicInventoryHandler) RefreshServers(c *echo.Context) error { return h.page(c, true) }

func (h *ClassicInventoryHandler) page(c *echo.Context, refresh bool) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	query, err := url.ParseQuery(c.Request().URL.RawQuery)
	if err != nil || len(query["cloud_user_id"]) != 1 {
		return echo.NewHTTPError(400, "one valid cloud_user_id is required")
	}
	id, err := utils.CanonicalUUID(query.Get("cloud_user_id"))
	if err != nil {
		return echo.NewHTTPError(400, "one valid cloud_user_id is required")
	}
	limit, err := classicIntegerParam(c, "limit", 50, 1, 100)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "limit must be an integer from 1 to 100")
	}
	offset, err := classicIntegerParam(c, "offset", 0, 0, 1_000_000_000)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "offset must be an integer from 0 to 1000000000")
	}
	if h.service == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "Classic inventory is not configured")
	}
	read := h.service.List
	if refresh {
		read = h.service.Refresh
	}
	page, err := read(c.Request().Context(), id, limit, offset)
	if err == nil {
		return c.JSON(http.StatusOK, page)
	}
	switch {
	case errors.Is(err, services.ErrClassicDisabled):
		return echo.NewHTTPError(503, "Classic inventory fetching is not configured")
	case errors.Is(err, stores.ErrConflict):
		return echo.NewHTTPError(409, "this inventory page is already being refreshed")
	case errors.Is(err, stores.ErrInvalidInput):
		return echo.NewHTTPError(400, "invalid Classic inventory request")
	case errors.Is(err, stores.ErrNotFound):
		return echo.NewHTTPError(404, "cloud user not found")
	case errors.Is(err, stores.ErrCredentialUnavailable):
		return echo.NewHTTPError(409, "saved cloud credential is unavailable or invalid")
	case errors.Is(err, stores.ErrCredentialDecryption):
		return echo.NewHTTPError(409, "saved cloud credential cannot be decrypted; an administrator must recover this cloud user's API key")
	}
	var networkError net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(c.Request().Context().Err(), context.DeadlineExceeded) ||
		(errors.As(err, &networkError) && networkError.Timeout()) {
		return echo.NewHTTPError(http.StatusGatewayTimeout, "Classic inventory request timed out")
	}
	var upstream *services.ClassicInventoryError
	if !errors.As(err, &upstream) {
		return echo.NewHTTPError(500, "unable to load or save Classic inventory")
	}
	// Upstream failures, including rejected Classic credentials, are gateway
	// errors rather than authentication errors for this API's caller.
	return echo.NewHTTPError(http.StatusBadGateway, "unable to retrieve Classic inventory")
}

func classicIntegerParam(c *echo.Context, name string, fallback, minimum, maximum int) (int, error) {
	query, err := url.ParseQuery(c.Request().URL.RawQuery)
	if err != nil {
		return 0, err
	}
	values, present := query[name]
	if !present {
		return fallback, nil
	}
	if len(values) != 1 {
		return 0, errors.New("expected exactly one value")
	}
	value, err := strconv.Atoi(values[0])
	if err != nil {
		return 0, err
	}
	if value < minimum || value > maximum {
		return 0, errors.New("value out of range")
	}
	return value, nil
}
