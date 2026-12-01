package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/labstack/echo/v5"
)

type WindowsSSHSetupHandler struct {
	service *services.WindowsSSHSetupService
}

func NewWindowsSSHSetupHandler(service *services.WindowsSSHSetupService) *WindowsSSHSetupHandler {
	return &WindowsSSHSetupHandler{service: service}
}
func (h *WindowsSSHSetupHandler) Register(group *echo.Group) {
	group.GET("/classic/windows-ssh-setups", h.List)
	group.POST("/classic/windows-ssh-setups", h.Run)
}

func (h *WindowsSSHSetupHandler) Run(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	if h.service == nil {
		return windowsSSHError(services.ErrWindowsSSHDisabled)
	}
	media, _, err := mime.ParseMediaType(c.Request().Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return echo.NewHTTPError(415, "Windows SSH setup requires JSON")
	}
	body := http.MaxBytesReader(c.Response(), c.Request().Body, 16*1024)
	defer body.Close()
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	var input models.WindowsSSHSetupInput
	err = decoder.Decode(&input)
	if err == nil {
		var extra any
		if e := decoder.Decode(&extra); e != io.EOF {
			if e == nil {
				err = errors.New("extra JSON")
			} else {
				err = e
			}
		}
	}
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		return echo.NewHTTPError(413, "Windows SSH setup request is too large")
	}
	if err != nil {
		return echo.NewHTTPError(400, "invalid Windows SSH setup request")
	}
	result, err := h.service.Run(c.Request().Context(), input)
	if err != nil {
		return windowsSSHError(err)
	}
	return c.JSON(200, result)
}

func (h *WindowsSSHSetupHandler) List(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	if h.service == nil {
		return windowsSSHError(services.ErrWindowsSSHDisabled)
	}
	q, err := url.ParseQuery(c.Request().URL.RawQuery)
	if err != nil || len(q["cloud_user_id"]) != 1 || len(q["inventory_page_id"]) != 1 {
		return echo.NewHTTPError(400, "one cloud user and inventory page are required")
	}
	result, err := h.service.List(c.Request().Context(), q.Get("cloud_user_id"), q.Get("inventory_page_id"))
	if err != nil {
		return windowsSSHError(err)
	}
	return c.JSON(200, result)
}

func windowsSSHError(err error) error {
	switch {
	case errors.Is(err, services.ErrWindowsSSHDisabled):
		return echo.NewHTTPError(503, "Windows SSH setup is not configured; contact your administrator")
	case errors.Is(err, services.ErrWindowsSSHBusy):
		return echo.NewHTTPError(429, "another Windows SSH setup is running; do not repeat an uncertain installation")
	case errors.Is(err, stores.ErrInvalidInput):
		return echo.NewHTTPError(400, "invalid selection, acknowledgement, ports, or local administrator credentials; quotes, line breaks, and trailing password backslashes are unsupported")
	case errors.Is(err, stores.ErrNotFound):
		return echo.NewHTTPError(404, "cloud user not found")
	case errors.Is(err, stores.ErrConflict):
		return echo.NewHTTPError(409, "saved inventory or installer approval changed; reload and review before setup")
	case errors.Is(err, services.ErrWindowsSSHNotSaved):
		return echo.NewHTTPError(500, "Windows SSH checks completed but results could not be saved; installation may have completed; do not automatically retry")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return echo.NewHTTPError(504, "Windows SSH setup was interrupted; installation may have completed; inspect existing access before retrying")
	default:
		return echo.NewHTTPError(500, "unable to load or save Windows SSH setup results")
	}
}
