package services_test

import (
	"context"
	"errors"
	"testing"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/services"
)

type metadataListStore struct{ err error }

func (s metadataListStore) ListActive(ctx context.Context) ([]models.CloudUser, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return []models.CloudUser{}, s.err
}
func TestCloudUserListServiceErrors(t *testing.T) {
	if _, err := services.NewCloudUserListService(nil); err == nil {
		t.Fatal("nil list store accepted")
	}
	cause := errors.New("database failure")
	service, _ := services.NewCloudUserListService(metadataListStore{err: cause})
	if _, err := service.List(context.Background()); !errors.Is(err, cause) {
		t.Fatalf("store error lost: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.List(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
}
