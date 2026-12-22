package starwind

import (
	"context"
	"strings"
	"testing"
)

func TestModeSelection(t *testing.T) {
	t.Setenv("MAAS_STARWIND_MODE", "")
	t.Setenv("MAAS_VCENTER_HOST", "")
	t.Setenv("MAAS_VCENTER_PASSWORD", "")
	t.Setenv("MAAS_HYPERV_HOST", "")
	t.Setenv("MAAS_HYPERV_PASSWORD", "")

	if eng := NewEngine(Config{}); eng.Mode() != ModeMock {
		t.Fatalf("expected mock without credentials, got %s", eng.Mode())
	}

	t.Setenv("MAAS_VCENTER_HOST", "vc.lab")
	t.Setenv("MAAS_VCENTER_PASSWORD", "secret")
	t.Setenv("MAAS_HYPERV_HOST", "hv.lab")
	t.Setenv("MAAS_HYPERV_PASSWORD", "secret")
	if eng := NewEngine(Config{}); eng.Mode() != ModeLive {
		t.Fatalf("expected live when credentials exist, got %s", eng.Mode())
	}

	t.Setenv("MAAS_STARWIND_MODE", "mock")
	if eng := NewEngine(Config{}); eng.Mode() != ModeMock {
		t.Fatalf("expected explicit mock override, got %s", eng.Mode())
	}
}

func TestLiveFailsClosedWithoutFallback(t *testing.T) {
	t.Setenv("MAAS_STARWIND_MODE", "live")
	t.Setenv("MAAS_VCENTER_HOST", "")
	t.Setenv("MAAS_VCENTER_PASSWORD", "")
	t.Setenv("MAAS_HYPERV_HOST", "")
	t.Setenv("MAAS_HYPERV_PASSWORD", "")

	eng := NewEngine(Config{Mode: ModeLive})
	_, err := eng.Migrate(context.Background(), MigrateRequest{
		SourceVMID: "vm-esxi-01",
		SecretHandles: SecretHandles{
			VCenter: "secret://vcenter/lab",
			HyperV:  "secret://hyperv/lab",
		},
	})
	if err == nil || !strings.Contains(err.Error(), "live_mode_unavailable") {
		t.Fatalf("expected fail-closed live error, got %v", err)
	}
}

func TestRejectRawSecretInHandles(t *testing.T) {
	eng := NewEngine(Config{Mode: ModeMock})
	_, err := eng.Precheck(context.Background(), MigrateRequest{
		SourceVMID:    "vm-esxi-01",
		SecretHandles: SecretHandles{VCenter: "plaintext-password"},
	})
	if err == nil {
		t.Fatal("expected raw secret handle to be rejected")
	}
}

func TestMockPrecheckMigrateAndFailNext(t *testing.T) {
	eng := NewEngine(Config{Mode: ModeMock})
	req := MigrateRequest{
		SourceVMID: "vm-esxi-01", VMName: "vm-esxi-01-hv", HyperVHostRef: "lab-hyperv-01",
		Disks: []string{"Hard disk 1", "Hard disk 2"},
		SecretHandles: SecretHandles{
			VCenter: "secret://vcenter/lab",
			HyperV:  "secret://hyperv/lab-hyperv-01",
		},
	}
	pre, err := eng.Precheck(context.Background(), req)
	if err != nil || pre.Status != StatusSucceeded || pre.Mode != ModeMock {
		t.Fatalf("unexpected precheck: %+v err=%v", pre, err)
	}

	eng.FailNext("vm-esxi-01")
	failed, err := eng.Migrate(context.Background(), req)
	if err != nil || failed.Status != StatusFailed {
		t.Fatalf("expected injected failure, got %+v err=%v", failed, err)
	}

	ok, err := eng.Migrate(context.Background(), req)
	if err != nil || ok.Status != StatusSucceeded || ok.TargetHyperVVMID == "" || len(ok.ConvertedDisks) != 2 {
		t.Fatalf("expected mock migrate success, got %+v err=%v", ok, err)
	}
}
