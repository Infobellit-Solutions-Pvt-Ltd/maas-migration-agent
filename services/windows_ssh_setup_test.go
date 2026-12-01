package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/stores"
)

type windowsTestDeployer struct {
	calls int
	run   func(context.Context, models.WindowsSSHSetupInput) (models.WindowsSSHSetup, error)
}

func (*windowsTestDeployer) Configuration() models.WindowsSSHConfiguration {
	return models.WindowsSSHConfiguration{Configured: true, InstallerSHA256: strings.Repeat("a", 64), Fingerprint: "SHA256:" + strings.Repeat("A", 43)}
}
func (d *windowsTestDeployer) Deploy(ctx context.Context, in models.WindowsSSHSetupInput) (models.WindowsSSHSetup, error) {
	d.calls++
	return d.run(ctx, in)
}

type windowsTestHistory struct {
	items []models.WindowsSSHSetup
	fail  bool
}

func (h *windowsTestHistory) Append(_ context.Context, r models.WindowsSSHSetup) error {
	if h.fail {
		return errors.New("private database failure")
	}
	h.items = append(h.items, r)
	return nil
}
func (h *windowsTestHistory) List(context.Context, string, []models.ClassicServerReference) ([]models.WindowsSSHSetup, error) {
	return h.items, nil
}
func windowsInput() models.WindowsSSHSetupInput {
	ref := precheckInput(1)
	return models.WindowsSSHSetupInput{ClassicServerReference: ref.Targets[0].ClassicServerReference, CloudUserID: ref.CloudUserID, InventoryPageID: ref.InventoryPageID, ExpectedAddress: ref.Targets[0].ExpectedAddress, Username: "Administrator", Password: " exact private #$ ", Acknowledged: true, InstallerSHA256: strings.Repeat("a", 64), Fingerprint: "SHA256:" + strings.Repeat("A", 43)}
}
func windowsTestSuccess(ctx context.Context, in models.WindowsSSHSetupInput) (models.WindowsSSHSetup, error) {
	return models.WindowsSSHSetup{Status: "passed", Code: "ssh_verified", InstallationState: "present", LoginVerified: true, InstallerSHA256: in.InstallerSHA256, Fingerprint: in.Fingerprint}, nil
}

func TestWindowsSSHServiceOwnershipPersistenceAndRestoration(t *testing.T) {
	d := &windowsTestDeployer{run: func(ctx context.Context, in models.WindowsSSHSetupInput) (models.WindowsSSHSetup, error) {
		if in.Password != " exact private #$ " || in.SSHPort != 2222 || in.WinRMPort != 5986 {
			t.Error("credentials or defaults modified")
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 10*time.Minute {
			t.Error("deployment deadline missing")
		}
		return windowsTestSuccess(ctx, in)
	}}
	h := &windowsTestHistory{}
	s := NewWindowsSSHSetupService(savedPrecheck(1), h, d)
	input := windowsInput()
	r, err := s.Run(t.Context(), input)
	if err != nil || d.calls != 1 || len(h.items) != 1 || r.ID == "" || !r.MatchesCurrentAddress {
		t.Fatalf("Run failed: %v", err)
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private") || strings.Contains(string(data), "username") || strings.Contains(string(data), "password") {
		t.Fatal("secret entered evidence")
	}
	disabled := NewWindowsSSHSetupService(savedPrecheck(1), h, nil)
	saved, err := disabled.List(t.Context(), input.CloudUserID, input.InventoryPageID)
	if err != nil || len(saved.Items) != 1 || saved.Configuration.Configured || !saved.Items[0].MatchesCurrentAddress {
		t.Fatalf("saved-only restoration failed: %v", err)
	}
	h.items[0].Address = "10.99.99.99"
	saved, err = disabled.List(t.Context(), input.CloudUserID, input.InventoryPageID)
	if err != nil || saved.Items[0].MatchesCurrentAddress {
		t.Fatal("changed address accepted")
	}
	for _, edit := range []func(*models.WindowsSSHSetupInput){
		func(i *models.WindowsSSHSetupInput) { i.ExpectedAddress = "10.99.99.99" }, func(i *models.WindowsSSHSetupInput) { i.InventoryPageID = "00000000-0000-4000-8000-000000000099" }, func(i *models.WindowsSSHSetupInput) { i.Fingerprint = "stale" }, func(i *models.WindowsSSHSetupInput) { i.ServerID = 999 },
	} {
		in := input
		edit(&in)
		if _, err := s.Run(t.Context(), in); !errors.Is(err, stores.ErrConflict) || d.calls != 1 {
			t.Fatal("stale selection reached deployer", err)
		}
	}
	h.fail = true
	if _, err := s.Run(t.Context(), input); !errors.Is(err, ErrWindowsSSHNotSaved) {
		t.Fatal("persistence failure was not distinct", err)
	}
}

func TestWindowsSSHServiceInputAndConcurrency(t *testing.T) {
	for _, edit := range []func(*models.WindowsSSHSetupInput){func(i *models.WindowsSSHSetupInput) { i.Acknowledged = false }, func(i *models.WindowsSSHSetupInput) { i.Password = "quoted\"password" }, func(i *models.WindowsSSHSetupInput) { i.Username = "domain@user" }, func(i *models.WindowsSSHSetupInput) { i.ExpectedAddress = "127.0.0.1" }, func(i *models.WindowsSSHSetupInput) { i.SSHPort = 65536 }, func(i *models.WindowsSSHSetupInput) { i.WinRMPort = -1 }} {
		in := windowsInput()
		edit(&in)
		if !errors.Is(ValidateWindowsSSHSetup(&in), stores.ErrInvalidInput) {
			t.Fatal("invalid setup accepted")
		}
	}
	started := make(chan struct{})
	d := &windowsTestDeployer{run: func(ctx context.Context, in models.WindowsSSHSetupInput) (models.WindowsSSHSetup, error) {
		close(started)
		<-ctx.Done()
		return models.WindowsSSHSetup{}, ctx.Err()
	}}
	h := &windowsTestHistory{}
	s := NewWindowsSSHSetupService(savedPrecheck(1), h, d)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	wg.Add(1)
	var firstErr error
	go func() { defer wg.Done(); _, firstErr = s.Run(ctx, windowsInput()) }()
	<-started
	if _, err := s.Run(t.Context(), windowsInput()); !errors.Is(err, ErrWindowsSSHBusy) {
		t.Fatal("concurrent deployment accepted")
	}
	cancel()
	wg.Wait()
	if !errors.Is(firstErr, context.Canceled) || len(h.items) != 0 {
		t.Fatal("interrupted run saved as completed")
	}
}
