//go:build unix

package terraform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnvironmentOnlyCredentialsAndFixedCommands(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	script := []byte("#!/bin/sh\ncase \"$*\" in *secret-key*) exit 5;; esac\n[ \"$IC_API_KEY\" = secret-key ] || exit 6\n[ -z \"$TF_CLI_ARGS\" ] || exit 7\ncase \"$*\" in *show*) printf '{\"resource_changes\":[]}' ;; esac\n")
	for _, name := range []string{"terraform", "ibmcloud"} {
		if err := os.WriteFile(filepath.Join(bin, name), script, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("TF_CLI_ARGS", "-destroy")
	t.Setenv("IBMCLOUD_TRACE", "true")
	client, err := NewClient(Config{APIKey: "secret-key", Timeout: time.Second, MaxResponseBytes: 4096})
	if err != nil {
		t.Fatal(err)
	}
	home := client.home
	for _, step := range []func(context.Context, string) error{func(ctx context.Context, dir string) error { return client.Login(ctx, dir, "ca-tor", "Default") }, client.Init, client.Validate, client.Plan, client.Apply} {
		if err := step(t.Context(), dir); err != nil {
			t.Fatal(err)
		}
	}
	data, err := client.Show(t.Context(), dir)
	if err != nil || !strings.Contains(string(data), "resource_changes") {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(home); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("CLI session not cleaned")
	}
}
func TestOutputBoundsAndRedactedErrors(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"terraform", "ibmcloud"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nprintf SECRET_PROVIDER_ERROR\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	client, err := NewClient(Config{APIKey: "secret-key", Timeout: time.Second, MaxResponseBytes: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	if _, err := client.Show(t.Context(), dir); !errors.Is(err, ErrCommand) || strings.Contains(err.Error(), "SECRET") {
		t.Fatal("provider diagnostics exposed", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if client.Init(ctx, dir) != context.Canceled {
		t.Fatal("cancellation not propagated")
	}
	if _, err := NewClient(Config{}); !errors.Is(err, ErrCommand) {
		t.Fatal(err)
	}
}
