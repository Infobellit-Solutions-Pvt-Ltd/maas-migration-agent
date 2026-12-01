package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
)

// CloudUserInventoryStore exposes only metadata reads to the inventory service.
type CloudUserInventoryStore interface {
	Get(context.Context, string) (*models.CloudUser, error)
}

// CloudUserInventoryReader performs a read-only RMM inventory lookup.
type CloudUserInventoryReader interface {
	ShowCloudUserInventory(context.Context, string) (rmm.CloudUserInventory, error)
}

// CloudUserInventoryService retrieves dropdown options without changing registration.
type CloudUserInventoryService struct {
	store            CloudUserInventoryStore
	reader           CloudUserInventoryReader
	operationTimeout time.Duration
}

func NewCloudUserInventoryService(store CloudUserInventoryStore, reader CloudUserInventoryReader, config CloudUserServiceConfig) (*CloudUserInventoryService, error) {
	if store == nil || reader == nil || config.OperationTimeout < 0 {
		return nil, errors.New("invalid cloud user inventory service configuration")
	}
	if config.OperationTimeout == 0 {
		config.OperationTimeout = 180 * time.Second
	}
	return &CloudUserInventoryService{store: store, reader: reader, operationTimeout: config.OperationTimeout}, nil
}

// CloudUserProvisioningOptions contains only the selected user's public inventory.
type CloudUserProvisioningOptions struct {
	CloudUserID    string                   `json:"cloud_user_id"`
	Name           string                   `json:"name"`
	Provider       string                   `json:"provider"`
	ResourceGroups []string                 `json:"resource_groups"`
	Regions        []rmm.ProvisioningRegion `json:"regions"`
}

// ProvisioningOptions validates the local identity before looking up remote resources.
func (s *CloudUserInventoryService) ProvisioningOptions(ctx context.Context, id string) (*CloudUserProvisioningOptions, error) {
	id, err := utils.CanonicalUUID(id)
	if err != nil {
		return nil, fmt.Errorf("invalid cloud user ID: %w", stores.ErrInvalidInput)
	}
	ctx, cancel := context.WithTimeout(ctx, s.operationTimeout)
	defer cancel()
	user, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("load cloud user metadata: %w", err)
	}
	if user.ArchivedAt != nil {
		return nil, stores.ErrNotFound
	}
	if user.Provider != "ibm" {
		return nil, stores.ErrConflict
	}
	inventory, err := s.reader.ShowCloudUserInventory(ctx, user.Name)
	observed := inventory.Observation
	if observed.Found && (observed.Name != user.Name || observed.Provider != rmm.CloudUserProviderIBMGen2 || observed.Region != user.Region || observed.State != rmm.CloudUserStateReady) {
		return nil, stores.ErrConflict
	}
	if err != nil {
		return nil, &CloudUserInventoryError{Cause: err}
	}
	if !observed.Found {
		return nil, stores.ErrConflict
	}
	return &CloudUserProvisioningOptions{CloudUserID: user.ID, Name: user.Name, Provider: user.Provider, ResourceGroups: inventory.ResourceGroups, Regions: inventory.Regions}, nil
}

// CloudUserInventoryError distinguishes upstream failures from local database errors.
// Its message never contains vendor response bodies or credentials.
type CloudUserInventoryError struct{ Cause error }

func (e *CloudUserInventoryError) Error() string { return "MMM inventory lookup failed" }
func (e *CloudUserInventoryError) Unwrap() error { return e.Cause }
