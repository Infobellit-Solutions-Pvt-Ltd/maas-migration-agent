package handlers

import (
	"context"
	"errors"
	"net/http"

	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/labstack/echo/v5"
)

// CloudUserInventoryHandler exposes read-only provisioning metadata.
type CloudUserInventoryHandler struct {
	service *services.CloudUserInventoryService
}

// NewCloudUserInventoryHandler accepts nil when RMM integration is disabled.
func NewCloudUserInventoryHandler(service *services.CloudUserInventoryService) *CloudUserInventoryHandler {
	return &CloudUserInventoryHandler{service: service}
}

func (h *CloudUserInventoryHandler) ProvisioningOptions(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	if h.service == nil {
		return echo.NewHTTPError(http.StatusServiceUnavailable, "MMM integration is not configured")
	}
	options, err := h.service.ProvisioningOptions(c.Request().Context(), c.Param("id"))
	var upstream *services.CloudUserInventoryError
	switch {
	case errors.Is(err, stores.ErrInvalidInput):
		return echo.NewHTTPError(http.StatusBadRequest, "invalid cloud user ID")
	case errors.Is(err, stores.ErrNotFound):
		return echo.NewHTTPError(http.StatusNotFound, "cloud user not found")
	case errors.Is(err, stores.ErrConflict):
		return echo.NewHTTPError(http.StatusConflict, "cloud user is missing, not ready, or does not match MMM")
	case errors.Is(err, context.DeadlineExceeded):
		return echo.NewHTTPError(http.StatusGatewayTimeout, "cloud user provisioning lookup timed out")
	case errors.As(err, &upstream):
		return echo.NewHTTPError(http.StatusBadGateway, "MMM provisioning options are unavailable")
	case err != nil:
		return echo.NewHTTPError(http.StatusInternalServerError, "internal server error")
	}
	return c.JSON(http.StatusOK, options)
}
