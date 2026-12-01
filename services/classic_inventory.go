package services

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
)

// ClassicCredentialStore exposes only active cloud-user credential lookup.
type ClassicCredentialStore interface {
	GetAPIKey(context.Context, string) (string, error)
}

// ClassicInventoryReader owns one request's credential-bound client.
type ClassicInventoryReader interface {
	List(context.Context, int, int) (models.ClassicInventoryPage, error)
	Close()
}

// ClassicInventoryClientFactory creates a client without making network requests.
type ClassicInventoryClientFactory func(string) (ClassicInventoryReader, error)

// SavedClassicInventory exposes metadata and pages without credential access.
type SavedClassicInventory interface {
	ActiveCloudUser(context.Context, string) error
	GetPage(context.Context, string, int, int) (models.ClassicInventoryPage, error)
	GetSnapshot(context.Context, string, string) (models.ClassicInventoryPage, error)
	Replace(context.Context, string, models.ClassicInventoryPage) (models.ClassicInventoryPage, error)
}

// ClassicInventoryService reads saved pages and fetches only missing/explicitly refreshed pages.
type ClassicInventoryService struct {
	store      ClassicCredentialStore
	factory    ClassicInventoryClientFactory
	saved      SavedClassicInventory
	mu         sync.Mutex
	refreshing map[string]bool
}

// NewClassicInventoryService accepts nil live-fetch dependencies for saved-only access.
func NewClassicInventoryService(store ClassicCredentialStore, factory ClassicInventoryClientFactory, saved SavedClassicInventory) (*ClassicInventoryService, error) {
	if saved == nil {
		return nil, errors.New("saved inventory store is required")
	}
	return &ClassicInventoryService{store: store, factory: factory, saved: saved, refreshing: make(map[string]bool)}, nil
}

// List returns a saved page, fetching from IBM only when it is absent.
func (s *ClassicInventoryService) List(ctx context.Context, id string, limit, offset int) (models.ClassicInventoryPage, error) {
	ctx, cancel := context.WithTimeout(ctx, classicLookupTimeout)
	defer cancel()
	id, err := inventoryRequest(id, limit, offset)
	if err != nil {
		return models.ClassicInventoryPage{}, err
	}
	page, err := s.saved.GetPage(ctx, id, limit, offset)
	if err == nil {
		return page, nil
	}
	if !errors.Is(err, stores.ErrNotFound) {
		return page, err
	}
	return s.fetch(ctx, id, limit, offset, false)
}

// Refresh contacts IBM and preserves the previous page unless persistence succeeds.
func (s *ClassicInventoryService) Refresh(ctx context.Context, id string, limit, offset int) (models.ClassicInventoryPage, error) {
	id, err := inventoryRequest(id, limit, offset)
	if err != nil {
		return models.ClassicInventoryPage{}, err
	}
	return s.fetch(ctx, id, limit, offset, true)
}
func inventoryRequest(id string, limit, offset int) (string, error) {
	id, err := utils.CanonicalUUID(id)
	if err != nil || limit < 1 || limit > 100 || offset < 0 || offset > 1_000_000_000 {
		return "", stores.ErrInvalidInput
	}
	return id, nil
}
func (s *ClassicInventoryService) fetch(ctx context.Context, id string, limit, offset int, force bool) (models.ClassicInventoryPage, error) {
	empty := models.ClassicInventoryPage{}
	ctx, cancel := context.WithTimeout(ctx, classicLookupTimeout)
	defer cancel()
	if err := s.saved.ActiveCloudUser(ctx, id); err != nil {
		return empty, err
	}
	keyID := fmt.Sprintf("%s:%d:%d", id, limit, offset)
	s.mu.Lock()
	if s.refreshing[keyID] {
		s.mu.Unlock()
		return empty, stores.ErrConflict
	}
	s.refreshing[keyID] = true
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.refreshing, keyID); s.mu.Unlock() }()
	// A previous caller may have filled this page before this caller acquired admission.
	if !force {
		page, err := s.saved.GetPage(ctx, id, limit, offset)
		if err == nil {
			return page, nil
		}
		if !errors.Is(err, stores.ErrNotFound) {
			return empty, err
		}
	}
	if s.store == nil || s.factory == nil {
		return empty, ErrClassicDisabled
	}
	key, err := s.store.GetAPIKey(ctx, id)
	if err != nil {
		return empty, err
	}
	client, err := s.factory(key)
	if err != nil {
		return empty, stores.ErrCredentialUnavailable
	}
	defer client.Close()
	page, err := client.List(ctx, limit, offset)
	if err != nil {
		return empty, &ClassicInventoryError{cause: err}
	}
	page.Limit = limit
	page.Offset = offset
	return s.saved.Replace(ctx, id, page)
}

// ErrClassicDisabled means live fetching lacks configured credential decryption.
var ErrClassicDisabled = errors.New("Classic inventory fetching is not configured")

// ClassicInventoryError identifies upstream failures without exposing SDK details.
type ClassicInventoryError struct{ cause error }

func (e *ClassicInventoryError) Error() string { return "classic inventory lookup failed" }
func (e *ClassicInventoryError) Unwrap() error { return e.cause }
