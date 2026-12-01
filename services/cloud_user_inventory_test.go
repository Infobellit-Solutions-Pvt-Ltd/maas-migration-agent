package services_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/rmm"
	"github.com/abdul-manaf-2/maas-lite/services"
	"github.com/abdul-manaf-2/maas-lite/stores"
)

type inventoryReader struct {
	result   rmm.CloudUserInventory
	err      error
	calls    int
	deadline time.Time
	wait     bool
}

func (r *inventoryReader) ShowCloudUserInventory(ctx context.Context, name string) (rmm.CloudUserInventory, error) {
	r.calls++
	r.deadline, _ = ctx.Deadline()
	if r.wait {
		<-ctx.Done()
		return rmm.CloudUserInventory{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return rmm.CloudUserInventory{}, err
	}
	return r.result, r.err
}

func TestCloudUserProvisioningOptions(t *testing.T) {
	for _, kind := range []string{"ready", "invalid ID", "missing local", "archived", "local provider", "missing remote", "name mismatch", "provider mismatch", "region mismatch", "not ready", "malformed upstream", "database error"} {
		t.Run(kind, func(t *testing.T) {
			store := &cloudCreator{user: &models.CloudUser{ID: verificationID, Name: "trial", Provider: "ibm", Region: "us-south", UpdatedAt: time.Now().UTC(), HasAPIKey: true}}
			reader := &inventoryReader{result: rmm.CloudUserInventory{Observation: readyObservation(), ResourceGroups: []string{"group"}, Regions: []rmm.ProvisioningRegion{{Name: "us-south"}, {Name: "ca-tor"}}}}
			id := verificationID
			var want error
			switch kind {
			case "invalid ID":
				id = "invalid"
				want = stores.ErrInvalidInput
			case "missing local":
				store.user = nil
				want = stores.ErrNotFound
			case "archived":
				now := time.Now()
				store.user.ArchivedAt = &now
				want = stores.ErrNotFound
			case "local provider":
				store.user.Provider = "other"
				want = stores.ErrConflict
			case "missing remote":
				reader.result.Observation.Found = false
				want = stores.ErrConflict
			case "name mismatch":
				reader.result.Observation.Name = "different"
				want = stores.ErrConflict
			case "provider mismatch":
				reader.result.Observation.Provider = "different"
				want = stores.ErrConflict
			case "region mismatch":
				reader.result.Observation.Region = "ca-tor"
				want = stores.ErrConflict
			case "not ready":
				reader.result.Observation.State = "LOADING"
				want = stores.ErrConflict
			case "malformed upstream":
				reader.err = rmm.ErrInvalidResponse
				want = rmm.ErrInvalidResponse
			case "database error":
				store.err = errors.New("database unavailable")
				want = store.err
			}
			var before *models.CloudUser
			if store.user != nil {
				copied := *store.user
				before = &copied
			}
			service, err := services.NewCloudUserInventoryService(store, reader, services.CloudUserServiceConfig{OperationTimeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			result, err := service.ProvisioningOptions(context.Background(), id)
			if !errors.Is(err, want) {
				t.Fatalf("ProvisioningOptions(%s) error=%v, want %v", kind, err, want)
			}
			if store.calls != 0 || store.updates != 0 || !reflect.DeepEqual(before, store.user) {
				t.Fatal("inventory changed persisted configuration")
			}
			if want == nil && (result.CloudUserID != id || result.Name != "trial" || result.Provider != "ibm" || len(result.Regions) != 2 || len(result.ResourceGroups) != 1) {
				t.Fatalf("incorrect inventory result: %+v", result)
			}
			if reader.calls > 0 && (reader.deadline.IsZero() || time.Until(reader.deadline) > time.Second) {
				t.Fatal("lookup lacks configured operation deadline")
			}
			if kind == "invalid ID" || kind == "missing local" || kind == "archived" || kind == "local provider" || kind == "database error" {
				if reader.calls != 0 {
					t.Fatal("invalid local configuration reached RMM")
				}
			}
		})
	}
}

func TestCloudUserInventoryServiceContext(t *testing.T) {
	store := &cloudCreator{user: &models.CloudUser{ID: verificationID, Name: "trial", Provider: "ibm"}}
	reader := &inventoryReader{wait: true}
	service, _ := services.NewCloudUserInventoryService(store, reader, services.CloudUserServiceConfig{OperationTimeout: time.Millisecond})
	if _, err := service.ProvisioningOptions(context.Background(), verificationID); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("operation timeout error=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.ProvisioningOptions(ctx, verificationID); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error=%v", err)
	}
	if reader.calls != 1 {
		t.Fatal("cancelled request reached remote lookup")
	}
	if _, err := services.NewCloudUserInventoryService(store, reader, services.CloudUserServiceConfig{OperationTimeout: -time.Second}); err == nil {
		t.Fatal("accepted negative timeout")
	}
}
