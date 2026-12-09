package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRunRejectsNonLoopbackAndMissingDatabase(t *testing.T) {
	if loopback("0.0.0.0:8090") || loopback("10.0.0.5:8090") || !loopback("127.0.0.1:8090") {
		t.Fatal("loopback check is wrong")
	}
	var stderr bytes.Buffer
	if code := run(context.Background(), []string{"-addr", "0.0.0.0:8090"}, &bytes.Buffer{}, &stderr, func(string) string { return "postgres://example" }); code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	stderr.Reset()
	if code := run(context.Background(), nil, &bytes.Buffer{}, &stderr, func(string) string { return "" }); code != 2 {
		t.Fatalf("missing database exit = %d, want 2", code)
	}
	stderr.Reset()
	if code := run(context.Background(), nil, &bytes.Buffer{}, &stderr, func(key string) string {
		if key == "MAAS_DATABASE_URL" {
			return "postgres://example"
		}
		return ""
	}); code != 2 {
		t.Fatalf("missing jwt secret exit = %d, want 2", code)
	}
}

func TestLoadDotEnvFillsUnsetKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte("# local\nMAAS_DATABASE_URL=postgres://from-file\nKEEP=from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAAS_DATABASE_URL", "")
	t.Setenv("KEEP", "from-process")
	loadDotEnv(path)
	if got := os.Getenv("MAAS_DATABASE_URL"); got != "postgres://from-file" {
		t.Fatalf("database url = %q", got)
	}
	if got := os.Getenv("KEEP"); got != "from-process" {
		t.Fatalf("process env was overwritten: %q", got)
	}
	loadDotEnv(filepath.Join(dir, "missing.env"))
}
