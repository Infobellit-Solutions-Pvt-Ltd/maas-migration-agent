package handlers

import (
	"net/http"

	"github.com/labstack/echo/v5"
)

type HealthResponse struct {
	Status string `json:"status"`
}

// HealthCheck is a public liveness probe. It confirms the HTTP server can respond
// without calling PostgreSQL or RackWare; downstream outages should not trigger
// application restart loops.
func HealthCheck(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	return c.JSON(http.StatusOK, HealthResponse{Status: "ok"})
}
