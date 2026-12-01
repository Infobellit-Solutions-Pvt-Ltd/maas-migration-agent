package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/abdul-manaf-2/maas-lite/middlewares"
	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/labstack/echo/v5"
)

type MigrationWorkflowHandler struct {
	service *services.MigrationWorkflowService
}

func NewMigrationWorkflowHandler(service *services.MigrationWorkflowService) *MigrationWorkflowHandler {
	return &MigrationWorkflowHandler{service: service}
}
func (h *MigrationWorkflowHandler) Register(group *echo.Group) {
	group.POST("/migrations", h.Create)
	group.GET("/migrations", h.List)
	group.GET("/migrations/:id", h.Get)
	group.GET("/migrations/:id/output", h.Output)
	group.POST("/migrations/:id/refresh", h.Refresh)
	group.GET("/migration-targets/:name", h.Target)
	group.GET("/dashboard", h.Summary)
}
func migrationHTTPError(err error) error {
	switch {
	case errors.Is(err, stores.ErrInvalidInput):
		return echo.NewHTTPError(400, "invalid migration configuration or request")
	case errors.Is(err, stores.ErrNotFound):
		return echo.NewHTTPError(404, "migration or saved cloud user not found")
	case errors.Is(err, stores.ErrAlreadyExists), errors.Is(err, stores.ErrConflict), errors.Is(err, services.ErrMigrationAccess):
		return echo.NewHTTPError(409, "source checks, key access, target configuration, or resource claims are unavailable or changed")
	case errors.Is(err, services.ErrMigrationDisabled):
		return echo.NewHTTPError(503, "MMM migration integration or SSH key is not configured")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return echo.NewHTTPError(504, "migration preparation or lookup did not finish; check existing migration records before submitting again")
	case errors.Is(err, services.ErrMigrationUpstream):
		return echo.NewHTTPError(502, "MMM target lookup is unavailable")
	default:
		return echo.NewHTTPError(500, "unable to load or save migration data; check migration records before submitting again")
	}
}
func (h *MigrationWorkflowHandler) Create(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	media, _, err := mime.ParseMediaType(c.Request().Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return echo.NewHTTPError(415, "migration requires application/json")
	}
	keys := c.Request().Header.Values("Idempotency-Key")
	if len(keys) != 1 {
		return echo.NewHTTPError(400, "one Idempotency-Key header is required")
	}
	body := http.MaxBytesReader(c.Response(), c.Request().Body, 16*1024)
	defer body.Close()
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	var input models.StartMigration
	err = decoder.Decode(&input)
	if err == nil {
		var extra any
		if next := decoder.Decode(&extra); next != io.EOF {
			if next == nil {
				err = stores.ErrInvalidInput
			} else {
				err = next
			}
		}
	}
	var size *http.MaxBytesError
	if errors.As(err, &size) {
		return echo.NewHTTPError(413, "migration request is too large")
	}
	if err != nil {
		return echo.NewHTTPError(400, "invalid migration request")
	}
	user, ok := middlewares.CurrentUser(c)
	if !ok {
		return middlewares.Unauthorized(c)
	}
	result, err := h.service.Create(c.Request().Context(), user.ID, keys[0], input)
	if err != nil {
		return migrationHTTPError(err)
	}
	return c.JSON(202, result)
}
func (h *MigrationWorkflowHandler) Get(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	item, err := h.service.Get(c.Request().Context(), c.Param("id"))
	if err != nil {
		return migrationHTTPError(err)
	}
	return c.JSON(200, item)
}
func (h *MigrationWorkflowHandler) Refresh(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	body := http.MaxBytesReader(c.Response(), c.Request().Body, 0)
	defer body.Close()
	if _, err := io.ReadAll(body); err != nil {
		return echo.NewHTTPError(400, "refresh accepts no request body")
	}
	item, err := h.service.Refresh(c.Request().Context(), c.Param("id"))
	if err != nil {
		return migrationHTTPError(err)
	}
	return c.JSON(202, item)
}
func (h *MigrationWorkflowHandler) Target(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	item, err := h.service.Target(c.Request().Context(), c.Param("name"))
	if err != nil {
		return migrationHTTPError(err)
	}
	return c.JSON(200, item)
}
func migrationQuery(c *echo.Context) (string, int, int, error) {
	q := c.QueryParams()
	for key, values := range q {
		if len(values) != 1 || (key != "cloud_user_id" && key != "limit" && key != "offset") {
			return "", 0, 0, stores.ErrInvalidInput
		}
	}
	limit, offset := 50, 0
	if text, ok := q["limit"]; ok {
		value, err := strconv.Atoi(text[0])
		if err != nil || value < 1 || value > 100 {
			return "", 0, 0, stores.ErrInvalidInput
		}
		limit = value
	}
	if text, ok := q["offset"]; ok {
		value, err := strconv.Atoi(text[0])
		if err != nil || value < 0 || value > 1000000000 {
			return "", 0, 0, stores.ErrInvalidInput
		}
		offset = value
	}
	return q.Get("cloud_user_id"), limit, offset, nil
}
func (h *MigrationWorkflowHandler) List(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	cloud, limit, offset, err := migrationQuery(c)
	if err != nil {
		return migrationHTTPError(err)
	}
	items, err := h.service.List(c.Request().Context(), cloud, limit, offset)
	if err != nil {
		return migrationHTTPError(err)
	}
	return c.JSON(200, struct {
		Items []models.MigrationDetail `json:"items"`
	}{items})
}
func (h *MigrationWorkflowHandler) Summary(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	q := c.QueryParams()
	if len(q) != 1 || len(q["cloud_user_id"]) != 1 {
		return echo.NewHTTPError(400, "one cloud_user_id is required")
	}
	result, err := h.service.Summary(c.Request().Context(), q.Get("cloud_user_id"))
	if err != nil {
		return migrationHTTPError(err)
	}
	return c.JSON(200, result)
}

func (h *MigrationWorkflowHandler) Output(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	if len(c.QueryParams()) != 0 {
		return echo.NewHTTPError(400, "job output accepts no query parameters")
	}
	item, err := h.service.Output(c.Request().Context(), c.Param("id"))
	if err != nil {
		switch {
		case errors.Is(err, services.ErrMigrationUpstream):
			return echo.NewHTTPError(502, "MMM job output is unavailable")
		case errors.Is(err, stores.ErrConflict):
			return echo.NewHTTPError(409, "MMM job ID is not confirmed; output is unavailable")
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			return echo.NewHTTPError(504, "MMM job output request timed out")
		}
		return migrationHTTPError(err)
	}
	return c.JSON(200, item)
}
