package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/stores"
)

const classicTestID = "00000000-0000-4000-8000-000000000001"

type classicCredentialFunc func(context.Context, string) (string, error)

func (f classicCredentialFunc) GetAPIKey(ctx context.Context, id string) (string, error) {
	return f(ctx, id)
}

type classicReaderFunc func(context.Context, int, int) (models.ClassicInventoryPage, error)

func (f classicReaderFunc) List(ctx context.Context, l, o int) (models.ClassicInventoryPage, error) {
	return f(ctx, l, o)
}
func (f classicReaderFunc) Close() {}

func TestClassicDatabaseKeyAndDeadline(t *testing.T) {
	for _, shorter := range []bool{false, true} {
		parent := t.Context()
		cancel := func() {}
		if shorter {
			parent, cancel = context.WithTimeout(parent, time.Second)
		}
		var dbDeadline time.Time
		service, err := NewClassicInventoryService(classicCredentialFunc(func(ctx context.Context, id string) (string, error) {
			if id != classicTestID {
				t.Fatal("wrong cloud user")
			}
			var ok bool
			dbDeadline, ok = ctx.Deadline()
			if !ok {
				t.Fatal("credential lookup lacks deadline")
			}
			return " exact key ", nil
		}), func(key string) (ClassicInventoryReader, error) {
			if key != " exact key " {
				t.Fatal("key modified")
			}
			return classicReaderFunc(func(ctx context.Context, l, o int) (models.ClassicInventoryPage, error) {
				deadline, ok := ctx.Deadline()
				upper := classicLookupTimeout
				if !shorter && time.Until(deadline) < classicLookupTimeout-time.Second {
					t.Error("IBM operation budget was cut short")
				}
				if shorter {
					upper = time.Second
				}
				if !ok || !deadline.Equal(dbDeadline) || time.Until(deadline) > upper {
					t.Fatal("operation deadline not shared")
				}
				return models.ClassicInventoryPage{Limit: l, Offset: o}, nil
			}), nil
		}, newSavedInventoryFake())
		if err != nil {
			t.Fatal(err)
		}
		_, err = service.List(parent, classicTestID, 50, 0)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
	}
}
func TestClassicCredentialFailures(t *testing.T) {
	for _, expected := range []error{stores.ErrNotFound, stores.ErrCredentialUnavailable, stores.ErrCredentialDecryption, context.Canceled, context.DeadlineExceeded, errors.New("database failure")} {
		service, err := NewClassicInventoryService(classicCredentialFunc(func(context.Context, string) (string, error) { return "", expected }), func(string) (ClassicInventoryReader, error) {
			t.Fatal("credential failure reached IBM")
			return nil, nil
		}, newSavedInventoryFake())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.List(t.Context(), classicTestID, 50, 0); !errors.Is(err, expected) {
			t.Fatalf("error lost: %v", err)
		}
	}
}
func TestClassicInvalidInputs(t *testing.T) {
	if _, err := NewClassicInventoryService(nil, nil, nil); err == nil {
		t.Fatal("nil dependencies accepted")
	}
	service, err := NewClassicInventoryService(classicCredentialFunc(func(context.Context, string) (string, error) {
		t.Fatal("invalid input reached database")
		return "", nil
	}), func(string) (ClassicInventoryReader, error) { return nil, nil }, newSavedInventoryFake())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]int{{0, 0}, {101, 0}, {50, -1}, {50, 1_000_000_001}} {
		if _, err := service.List(t.Context(), classicTestID, p[0], p[1]); !errors.Is(err, stores.ErrInvalidInput) {
			t.Fatal("invalid pagination accepted")
		}
	}
	if _, err := service.List(t.Context(), "bad", 50, 0); !errors.Is(err, stores.ErrInvalidInput) {
		t.Fatal("invalid UUID accepted")
	}
}

type classicClosingReader struct {
	closed *bool
	err    error
}

func (r classicClosingReader) Close() { *r.closed = true }
func (r classicClosingReader) List(context.Context, int, int) (models.ClassicInventoryPage, error) {
	return models.ClassicInventoryPage{}, r.err
}
func TestClassicClientLifetimeAndSafeErrors(t *testing.T) {
	for _, upstream := range []error{nil, errors.New("secret body"), context.Canceled, context.DeadlineExceeded} {
		closed := false
		service, _ := NewClassicInventoryService(classicCredentialFunc(func(context.Context, string) (string, error) { return "key", nil }), func(string) (ClassicInventoryReader, error) {
			return classicClosingReader{closed: &closed, err: upstream}, nil
		}, newSavedInventoryFake())
		_, err := service.List(t.Context(), classicTestID, 50, 0)
		if !closed || !errors.Is(err, upstream) {
			t.Fatal("client not closed or error identity lost")
		}
		if upstream != nil && err.Error() != "classic inventory lookup failed" {
			t.Fatal("upstream body exposed")
		}
	}
	service, _ := NewClassicInventoryService(classicCredentialFunc(func(context.Context, string) (string, error) { return "invalid", nil }), func(string) (ClassicInventoryReader, error) { return nil, errors.New("secret invalid") }, newSavedInventoryFake())
	if _, err := service.List(t.Context(), classicTestID, 50, 0); !errors.Is(err, stores.ErrCredentialUnavailable) {
		t.Fatal("invalid stored key mapping")
	}
}

// savedInventoryFake models persistence only; network/credential seams stay separate.
type savedInventoryFake struct {
	page *models.ClassicInventoryPage
	err  error
}

func newSavedInventoryFake() *savedInventoryFake { return &savedInventoryFake{} }
func (f *savedInventoryFake) ActiveCloudUser(ctx context.Context, _ string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return f.err
}
func (f *savedInventoryFake) GetPage(ctx context.Context, _ string, _, _ int) (models.ClassicInventoryPage, error) {
	if ctx.Err() != nil {
		return models.ClassicInventoryPage{}, ctx.Err()
	}
	if f.err != nil {
		return models.ClassicInventoryPage{}, f.err
	}
	if f.page == nil {
		return models.ClassicInventoryPage{}, stores.ErrNotFound
	}
	return *f.page, nil
}
func (f *savedInventoryFake) GetSnapshot(ctx context.Context, id, pageID string) (models.ClassicInventoryPage, error) {
	p, e := f.GetPage(ctx, id, 50, 0)
	if e == nil && p.InventoryPageID != pageID {
		return p, stores.ErrNotFound
	}
	return p, e
}
func (f *savedInventoryFake) Replace(_ context.Context, _ string, p models.ClassicInventoryPage) (models.ClassicInventoryPage, error) {
	if f.err != nil {
		return p, f.err
	}
	p.InventoryPageID = classicTestID
	p.FetchedAt = time.Now()
	f.page = &p
	return p, nil
}

func TestClassicSavedReadsNeverLoadCredentials(t *testing.T) {
	saved := newSavedInventoryFake()
	saved.page = &models.ClassicInventoryPage{InventoryPageID: classicTestID, Limit: 50, Servers: []models.ClassicServer{}}
	service, err := NewClassicInventoryService(classicCredentialFunc(func(context.Context, string) (string, error) {
		t.Fatal("saved read decrypted credentials")
		return "", nil
	}), func(string) (ClassicInventoryReader, error) { t.Fatal("saved read called IBM"); return nil, nil }, saved)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.List(t.Context(), classicTestID, 50, 0); err != nil {
		t.Fatal(err)
	}
	disabled, _ := NewClassicInventoryService(nil, nil, saved)
	if _, err := disabled.List(t.Context(), classicTestID, 50, 0); err != nil {
		t.Fatal("saved read needs encryption", err)
	}
	if _, err := disabled.Refresh(t.Context(), classicTestID, 50, 0); !errors.Is(err, ErrClassicDisabled) {
		t.Fatal("disabled live fetch accepted", err)
	}
}
func TestClassicRefreshFailurePreservesSavedPage(t *testing.T) {
	saved := newSavedInventoryFake()
	original := models.ClassicInventoryPage{InventoryPageID: classicTestID, Limit: 50, Servers: []models.ClassicServer{}}
	saved.page = &original
	service, _ := NewClassicInventoryService(classicCredentialFunc(func(context.Context, string) (string, error) { return "key", nil }), func(string) (ClassicInventoryReader, error) {
		return classicReaderFunc(func(context.Context, int, int) (models.ClassicInventoryPage, error) {
			return models.ClassicInventoryPage{}, errors.New("IBM failed")
		}), nil
	}, saved)
	if _, err := service.Refresh(t.Context(), classicTestID, 50, 0); err == nil {
		t.Fatal("refresh failure hidden")
	}
	if saved.page.InventoryPageID != original.InventoryPageID {
		t.Fatal("failed fetch replaced saved page")
	}
}
func TestClassicRefreshAdmission(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	// No saved page: the overlapping call is rejected before touching the fake's page.
	saved := newSavedInventoryFake()
	service, _ := NewClassicInventoryService(classicCredentialFunc(func(context.Context, string) (string, error) { return "key", nil }), func(string) (ClassicInventoryReader, error) {
		return classicReaderFunc(func(ctx context.Context, l, o int) (models.ClassicInventoryPage, error) {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return models.ClassicInventoryPage{}, ctx.Err()
			}
			return models.ClassicInventoryPage{Limit: l, Offset: o}, nil
		}), nil
	}, saved)
	done := make(chan error, 1)
	go func() { _, err := service.Refresh(t.Context(), classicTestID, 50, 0); done <- err }()
	<-started
	if _, err := service.Refresh(t.Context(), classicTestID, 50, 0); !errors.Is(err, stores.ErrConflict) {
		t.Error("overlapping refresh admitted", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := service.List(t.Context(), classicTestID, 50, 0); err != nil {
		t.Fatal("successful fetch not saved", err)
	}
}
