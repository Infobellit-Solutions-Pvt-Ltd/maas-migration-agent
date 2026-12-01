package services

import (
	"context"
	"errors"
	"fmt"

	"github.com/abdul-manaf-2/maas-lite/models"
)

// CloudUserListStore deliberately has no credential or RMM operations.
type CloudUserListStore interface {
	ListActive(context.Context) ([]models.CloudUser, error)
}

// CloudUserListService reads persisted registration metadata, not remote readiness.
type CloudUserListService struct{ store CloudUserListStore }

func NewCloudUserListService(store CloudUserListStore) (*CloudUserListService, error) {
	if store == nil {
		return nil, errors.New("cloud user metadata store is required")
	}
	return &CloudUserListService{store: store}, nil
}

func (s *CloudUserListService) List(ctx context.Context) ([]models.CloudUser, error) {
	users, err := s.store.ListActive(ctx)
	if err != nil {
		return nil, fmt.Errorf("list cloud user metadata: %w", err)
	}
	return users, nil
}
