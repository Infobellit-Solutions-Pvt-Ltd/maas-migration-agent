package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
	"github.com/abdul-manaf-2/maas-lite/stores"
	"github.com/abdul-manaf-2/maas-lite/utils"
)

type checkFunc func(context.Context, utils.ConnectionTarget) (bool, error)

func (f checkFunc) Check(ctx context.Context, t utils.ConnectionTarget) (bool, error) {
	return f(ctx, t)
}
func precheckInput(count int) models.RunClassicPrechecks {
	targets := make([]models.ClassicPrecheckTarget, count)
	for i := range targets {
		targets[i] = models.ClassicPrecheckTarget{ClassicServerReference: models.ClassicServerReference{ServerType: "virtual", ServerID: i + 1}, ExpectedAddress: fmt.Sprintf("203.0.113.%d", i+1), OS: "linux", Username: "root", Password: " exact secret "}
	}
	return models.RunClassicPrechecks{CloudUserID: classicTestID, InventoryPageID: classicTestID, Targets: targets}
}
func savedPrecheck(count int) *savedInventoryFake {
	page := models.ClassicInventoryPage{InventoryPageID: classicTestID, Servers: []models.ClassicServer{}}
	for _, target := range precheckInput(count).Targets {
		id := target.ServerID
		ip := target.ExpectedAddress
		private := "10.0.0.1"
		page.Servers = append(page.Servers, models.ClassicServer{ID: &id, Type: "virtual", PublicIP: &ip, PrivateIP: &private})
	}
	return &savedInventoryFake{page: &page}
}
func TestPrecheckValidation(t *testing.T) {
	for _, edit := range []func(*models.RunClassicPrechecks){
		func(i *models.RunClassicPrechecks) { i.CloudUserID = "bad" }, func(i *models.RunClassicPrechecks) { i.InventoryPageID = "" }, func(i *models.RunClassicPrechecks) { i.Targets = nil }, func(i *models.RunClassicPrechecks) { i.Targets = append(i.Targets, i.Targets[0]) }, func(i *models.RunClassicPrechecks) { i.Targets[0].ServerID = 0 }, func(i *models.RunClassicPrechecks) { i.Targets[0].ServerType = "other" }, func(i *models.RunClassicPrechecks) { i.Targets[0].ExpectedAddress = "127.0.0.1" }, func(i *models.RunClassicPrechecks) { i.Targets[0].OS = "auto" }, func(i *models.RunClassicPrechecks) { i.Targets[0].Username = " " }, func(i *models.RunClassicPrechecks) { i.Targets[0].Password = "" }, func(i *models.RunClassicPrechecks) { i.Targets[0].Port = 65536 }, func(i *models.RunClassicPrechecks) { i.Targets[0].Port = -1 }, func(i *models.RunClassicPrechecks) { i.Targets[0].WinRMTransport = "http" }, func(i *models.RunClassicPrechecks) { i.Targets[0].OS = "windows"; i.Targets[0].WinRMTransport = "http" },
	} {
		input := precheckInput(1)
		edit(&input)
		if !errors.Is(ValidateClassicPrechecks(&input), stores.ErrInvalidInput) {
			t.Fatal("invalid input accepted")
		}
	}
	if input := precheckInput(21); ValidateClassicPrechecks(&input) == nil {
		t.Fatal("oversized batch")
	}
	for _, protocol := range []string{"ssh", "https", "http"} {
		input := precheckInput(1)
		want := 22
		if protocol != "ssh" {
			input.Targets[0].OS = "windows"
			input.Targets[0].WinRMTransport = protocol
			want = 5986
			if protocol == "http" {
				input.AllowInsecureWinRMHTTP = true
				want = 5985
			}
		}
		if err := ValidateClassicPrechecks(&input); err != nil || input.Targets[0].Port != want || input.Targets[0].Password != " exact secret " {
			t.Fatal("invalid defaults", err)
		}
	}
}
func TestPrechecksUseSavedInventoryWithoutCloudCredentials(t *testing.T) {
	// The constructor accepts no credential store or IBM client; remote resolution is impossible.
	service, _ := NewClassicPrecheckService(savedPrecheck(2), checkFunc(func(ctx context.Context, target utils.ConnectionTarget) (bool, error) {
		if target.Password != " exact secret " || target.Port != 2222 {
			t.Error("login input changed")
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 15*time.Second {
			t.Error("missing probe deadline")
		}
		if target.Address == "203.0.113.2" {
			return false, errors.New("secret raw response")
		}
		return true, nil
	}), &precheckHistoryFake{}, nil)
	input := precheckInput(2)
	input.Targets[0].Port = 2222
	input.Targets[1].Port = 2222
	result, err := service.Run(t.Context(), input)
	if err != nil || len(result.Items) != 2 || result.Items[0].Status != "passed" || result.Items[1].Status != "failed" || strings.Contains(result.Items[1].Message, "secret") {
		t.Fatal("mixed results", err)
	}
	if result.Items[0].Port != 2222 || input.Targets[0].Password != " exact secret " {
		t.Fatal("custom port or input changed")
	}
}

func TestWindowsTCPOnlyPrechecks(t *testing.T) {
	for _, failed := range []bool{false, true} {
		input := precheckInput(1)
		input.Targets[0].OS = "windows"
		input.Targets[0].ConnectionOnly = true
		input.Targets[0].Port = 3389
		// Accidentally supplied credentials must not be passed to the probe.
		history := &precheckHistoryFake{}
		calls := 0
		service, err := NewClassicPrecheckService(savedPrecheck(1), checkFunc(func(ctx context.Context, target utils.ConnectionTarget) (bool, error) {
			calls++
			if !target.TCPOnly || target.Port != 3389 || target.Username != "" || target.Password != "" {
				t.Error("TCP check received credentials or incorrect options")
			}
			if failed {
				return false, &utils.ConnectionError{Code: "connection_failed"}
			}
			return false, nil // TCP success does not verify identity.
		}), history, nil)
		if err != nil {
			t.Fatal(err)
		}
		response, err := service.Run(t.Context(), input)
		if err != nil || calls != 1 || len(response.Items) != 1 {
			t.Fatalf("Windows TCP run failed: %v", err)
		}
		result := response.Items[0]
		if result.Protocol != "tcp" || result.IdentityVerified || (result.Status == "failed") != failed || result.SSHKeySetup.Status != "not_applicable" {
			t.Fatal("TCP evidence implied authenticated or SSH access")
		}
		if !failed && !strings.Contains(result.Message, "Login and server identity were not checked") {
			t.Fatal("TCP success message claimed login verification")
		}
	}
	for _, edit := range []func(*models.ClassicPrecheckTarget){
		func(t *models.ClassicPrecheckTarget) { t.OS = "linux" },
		func(t *models.ClassicPrecheckTarget) { t.Port = 0 },
		func(t *models.ClassicPrecheckTarget) { t.WinRMTransport = "https" },
	} {
		input := precheckInput(1)
		input.Targets[0].OS, input.Targets[0].ConnectionOnly, input.Targets[0].Port = "windows", true, 5986
		edit(&input.Targets[0])
		if !errors.Is(ValidateClassicPrechecks(&input), stores.ErrInvalidInput) {
			t.Fatal("invalid TCP-only target accepted")
		}
	}
}
func TestPrecheckChangedOrUnavailableTargetsNeverReceiveCredentials(t *testing.T) {
	for _, mode := range []string{"changed", "missing", "blocked", "wrong type", "stale page"} {
		saved := savedPrecheck(2)
		switch mode {
		case "changed":
			ip := "203.0.113.99"
			saved.page.Servers[1].PublicIP = &ip
		case "missing":
			saved.page.Servers = saved.page.Servers[:1]
		case "blocked":
			ip := "169.254.169.254"
			saved.page.Servers[1].PublicIP = &ip
		case "wrong type":
			saved.page.Servers[1].Type = "bare_metal"
		case "stale page":
			saved.page.InventoryPageID = "00000000-0000-4000-8000-000000000002"
		}
		service, _ := NewClassicPrecheckService(saved, checkFunc(func(context.Context, utils.ConnectionTarget) (bool, error) {
			t.Fatal("invalid batch sent credentials")
			return false, nil
		}), &precheckHistoryFake{}, nil)
		if _, err := service.Run(t.Context(), precheckInput(2)); !errors.Is(err, stores.ErrConflict) {
			t.Fatal(mode, err)
		}
	}
}
func TestPrecheckPrivateFallbackAndNoPublicRetry(t *testing.T) {
	input := precheckInput(1)
	input.Targets[0].ExpectedAddress = "10.0.0.1"
	saved := savedPrecheck(1)
	saved.page.Servers[0].PublicIP = nil
	calls := 0
	service, _ := NewClassicPrecheckService(saved, checkFunc(func(_ context.Context, target utils.ConnectionTarget) (bool, error) {
		calls++
		if target.Address != "10.0.0.1" {
			t.Error("wrong private address")
		}
		return false, errors.New("failed")
	}), &precheckHistoryFake{}, nil)
	result, err := service.Run(t.Context(), input)
	if err != nil || calls != 1 || result.Items[0].Status != "failed" {
		t.Fatal("fallback", err)
	}
}
func TestPrecheckConcurrencyAdmissionAndCancellation(t *testing.T) {
	var running, peak atomic.Int32
	started := make(chan struct{}, 20)
	service, _ := NewClassicPrecheckService(savedPrecheck(20), checkFunc(func(ctx context.Context, _ utils.ConnectionTarget) (bool, error) {
		n := running.Add(1)
		defer running.Add(-1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		started <- struct{}{}
		<-ctx.Done()
		return false, ctx.Err()
	}), &precheckHistoryFake{}, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := service.Run(ctx, precheckInput(20)); done <- err }()
	for range 4 {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("workers not started")
		}
	}
	if _, err := service.Run(t.Context(), precheckInput(1)); !errors.Is(err, ErrPrecheckBusy) {
		t.Fatal("second batch admitted")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("workers not joined")
	}
	if peak.Load() != 4 || running.Load() != 0 {
		t.Fatal("worker limit")
	}
}
func TestPrecheckSavedReadErrorsAndDeadlines(t *testing.T) {
	if _, err := NewClassicPrecheckService(nil, nil, &precheckHistoryFake{}, nil); err == nil {
		t.Fatal("nil dependencies")
	}
	for _, cause := range []error{stores.ErrNotFound, context.Canceled, context.DeadlineExceeded, errors.New("db failure")} {
		saved := savedPrecheck(1)
		saved.err = cause
		service, _ := NewClassicPrecheckService(saved, checkFunc(func(context.Context, utils.ConnectionTarget) (bool, error) {
			t.Fatal("DB error sent credentials")
			return false, nil
		}), &precheckHistoryFake{}, nil)
		if _, err := service.Run(t.Context(), precheckInput(1)); !errors.Is(err, cause) {
			t.Fatal("error lost", err)
		}
	}
}

type precheckHistoryFake struct {
	err  error
	runs []models.SavedClassicPrecheckRun
}

func (f *precheckHistoryFake) Save(ctx context.Context, r models.SavedClassicPrecheckRun) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if f.err != nil {
		return f.err
	}
	f.runs = append(f.runs, r)
	return nil
}
func (f *precheckHistoryFake) Read(ctx context.Context, _ string, _ []models.ClassicServerReference) (models.SavedClassicPrechecks, error) {
	out := models.SavedClassicPrechecks{Items: []models.SavedClassicPrecheckResult{}}
	if len(f.runs) > 0 {
		run := f.runs[len(f.runs)-1]
		run.Items = append([]models.SavedClassicPrecheckResult{}, run.Items...)
		out.LatestRun = &run
		out.Items = append(out.Items, run.Items...)
	}
	return out, f.err
}

func TestPrecheckPersistenceAndReadBack(t *testing.T) {
	saved := savedPrecheck(1)
	history := &precheckHistoryFake{}
	service, _ := NewClassicPrecheckService(saved, checkFunc(func(context.Context, utils.ConnectionTarget) (bool, error) { return true, nil }), history, nil)
	response, err := service.Run(t.Context(), precheckInput(1))
	if err != nil || response.RunID == "" || response.StartedAt.IsZero() || response.CompletedAt.Before(response.StartedAt) || len(history.runs) != 1 {
		t.Fatal("run not persisted", err)
	}
	result, err := service.Saved(t.Context(), classicTestID, classicTestID)
	if err != nil || result.LatestRun == nil || result.LatestRun.RunID != response.RunID || !result.Items[0].MatchesCurrentAddress {
		t.Fatal("saved restoration", err)
	}
	history.err = errors.New("private secret db failure")
	if _, err := service.Run(t.Context(), precheckInput(1)); !errors.Is(err, ErrPrecheckResultsNotSaved) || strings.Contains(err.Error(), "secret") {
		t.Fatal("persistence failure unsafe", err)
	}
}
func TestCancelledPrecheckDoesNotSaveHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	history := &precheckHistoryFake{}
	service, _ := NewClassicPrecheckService(savedPrecheck(1), checkFunc(func(context.Context, utils.ConnectionTarget) (bool, error) { cancel(); return false, context.Canceled }), history, nil)
	if _, err := service.Run(ctx, precheckInput(1)); !errors.Is(err, context.Canceled) || len(history.runs) != 0 {
		t.Fatal("cancelled run published", err)
	}
}

type keyInstallerFunc func(context.Context, utils.ConnectionTarget) (utils.SSHKeySetupResult, error)

func (f keyInstallerFunc) InstallAndVerify(ctx context.Context, target utils.ConnectionTarget) (utils.SSHKeySetupResult, error) {
	return f(ctx, target)
}
func TestStage2LinuxGatingAndTransientInput(t *testing.T) {
	input := precheckInput(3)
	input.Targets[0].Port = 2222
	input.Targets[2].OS = "windows"
	var stage1Done atomic.Int32
	var calls atomic.Int32
	checker := checkFunc(func(_ context.Context, target utils.ConnectionTarget) (bool, error) {
		stage1Done.Add(1)
		if target.Address == "203.0.113.2" {
			return false, errors.New("failed")
		}
		return true, nil
	})
	installer := keyInstallerFunc(func(ctx context.Context, target utils.ConnectionTarget) (utils.SSHKeySetupResult, error) {
		calls.Add(1)
		if stage1Done.Load() != 3 || target.OS != "linux" || target.Password != " exact secret " || target.Port != 2222 || target.Address != "203.0.113.1" {
			t.Error("stage order, gating or input changed")
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 30*time.Second {
			t.Error("Stage 2 deadline missing")
		}
		return utils.SSHKeySetupResult{Fingerprint: "SHA256:" + strings.Repeat("A", 43), InstallationState: "present", IdentityVerified: true}, nil
	})
	history := &precheckHistoryFake{}
	service, _ := NewClassicPrecheckService(savedPrecheck(3), checker, history, installer)
	result, err := service.Run(t.Context(), input)
	if err != nil || calls.Load() != 1 || result.Items[0].SSHKeySetup.Status != "passed" || !result.Items[0].SSHKeySetup.LoginVerified || result.Items[1].SSHKeySetup.Code != "source_connection_failed" || result.Items[2].SSHKeySetup.Status != "not_applicable" || history.runs[0].Items[0].SSHKeySetup == nil {
		t.Fatal("Stage 2 results wrong", err)
	}
}
func TestStage2UnconfiguredAndFailureEvidence(t *testing.T) {
	service, _ := NewClassicPrecheckService(savedPrecheck(1), checkFunc(func(context.Context, utils.ConnectionTarget) (bool, error) { return true, nil }), &precheckHistoryFake{}, nil)
	result, err := service.Run(t.Context(), precheckInput(1))
	if err != nil || result.Items[0].Status != "passed" || result.Items[0].SSHKeySetup.Code != "key_not_configured" {
		t.Fatal("disabled Stage 2 changed Stage 1", err)
	}
	service.installer = keyInstallerFunc(func(context.Context, utils.ConnectionTarget) (utils.SSHKeySetupResult, error) {
		return utils.SSHKeySetupResult{InstallationState: "unverified"}, errors.New("private secret output")
	})
	result, err = service.Run(t.Context(), precheckInput(1))
	if err != nil || result.Items[0].SSHKeySetup.Status != "failed" || result.Items[0].SSHKeySetup.InstallationState != "unverified" || result.Items[0].SSHKeySetup.LoginVerified {
		t.Fatal("uncertain installation hidden", err)
	}
}

func TestPrecheckPrivateAddressUsedByBothStagesAndRestoration(t *testing.T) {
	saved := savedPrecheck(1)
	input := precheckInput(1)
	input.Targets[0].ExpectedAddress = "10.0.0.1"
	input.Targets[0].Port = 2222
	assertTarget := func(target utils.ConnectionTarget) {
		if target.Address != "10.0.0.1" || target.Port != 2222 || target.Password != " exact secret " {
			t.Error("selected address, port or credentials changed")
		}
	}
	var calls atomic.Int32
	service, _ := NewClassicPrecheckService(saved, checkFunc(func(_ context.Context, target utils.ConnectionTarget) (bool, error) {
		assertTarget(target)
		calls.Add(1)
		return true, nil
	}), &precheckHistoryFake{}, keyInstallerFunc(func(_ context.Context, target utils.ConnectionTarget) (utils.SSHKeySetupResult, error) {
		assertTarget(target)
		calls.Add(1)
		return utils.SSHKeySetupResult{InstallationState: "present"}, nil
	}))
	if _, err := service.Run(t.Context(), input); err != nil || calls.Load() != 2 {
		t.Fatal("private connection failed", err)
	}
	result, err := service.Saved(t.Context(), classicTestID, classicTestID)
	if err != nil || len(result.Items) != 1 || !result.Items[0].MatchesCurrentAddress {
		t.Fatal("private history should match", err)
	}
	changed := "10.0.0.2"
	saved.page.Servers[0].PrivateIP = &changed
	result, err = service.Saved(t.Context(), classicTestID, classicTestID)
	if err != nil || result.Items[0].MatchesCurrentAddress || !result.LatestRun.OutdatedTargets {
		t.Fatal("changed private address was not flagged", err)
	}
}

func TestMatchesInventoryAddress(t *testing.T) {
	public, private := "203.0.113.1", "2001:db8::1"
	server := models.ClassicServer{PublicIP: &public, PrivateIP: &private}
	for _, tc := range []struct {
		address string
		want    bool
	}{
		{public, true}, {private, true}, {"2001:db8:0:0::1", true},
		{"203.0.113.2", false}, {"10.0.0.1", false}, {"127.0.0.1", false}, {"", false},
	} {
		if matchesInventoryAddress(server, tc.address) != tc.want {
			t.Errorf("unexpected match for %q", tc.address)
		}
	}
	server.PublicIP = nil
	if !matchesInventoryAddress(server, private) || matchesInventoryAddress(server, public) {
		t.Fatal("private-only address validation failed")
	}
}
