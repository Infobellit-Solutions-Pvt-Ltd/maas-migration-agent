package handlers

import (
	"net/http"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/labstack/echo/v5"
)

// CloudUserSummary excludes credentials and remote execution diagnostics.
type CloudUserSummary struct {
	ID                 string                             `json:"id"`
	Name               string                             `json:"name"`
	Provider           string                             `json:"provider"`
	Region             string                             `json:"region"`
	RegistrationStatus models.CloudUserRegistrationStatus `json:"registration_status"`
	LastVerifiedAt     *time.Time                         `json:"last_verified_at"`
	CreatedAt          time.Time                          `json:"created_at"`
}

type ListCloudUsersResponse struct {
	Items []CloudUserSummary `json:"items"`
}

type CloudUserListHandler struct {
	service *services.CloudUserListService
}

func NewCloudUserListHandler(service *services.CloudUserListService) *CloudUserListHandler {
	return &CloudUserListHandler{service: service}
}

// List reads only the appliance database and works when RMM is disabled.
func (h *CloudUserListHandler) List(c *echo.Context) error {
	c.Response().Header().Set("Cache-Control", "no-store")
	users, err := h.service.List(c.Request().Context())
	if err != nil {
		return echo.NewHTTPError(http.StatusInternalServerError, "unable to load saved cloud users")
	}
	result := ListCloudUsersResponse{Items: make([]CloudUserSummary, 0, len(users))}
	for _, user := range users {
		result.Items = append(result.Items, CloudUserSummary{ID: user.ID, Name: user.Name, Provider: user.Provider, Region: user.Region, RegistrationStatus: user.RegistrationStatus, LastVerifiedAt: user.LastVerifiedAt, CreatedAt: user.CreatedAt})
	}
	return c.JSON(http.StatusOK, result)
}
