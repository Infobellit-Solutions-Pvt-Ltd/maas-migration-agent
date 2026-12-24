package commandio

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestPrivateOutputs(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	if err := WriteNewFiles([]File{{a, []byte("a")}, {b, []byte("b")}}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{a, b} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Fatal("not private")
		}
	}
	if err := WriteNewFiles([]File{{a, []byte("replace")}}); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	data, err := os.ReadFile(a)
	if err != nil || string(data) != "a" {
		t.Fatal("original changed")
	}
}
func TestPreflight(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(dir, alias); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable on Windows: %v", err)
		}
		t.Fatal(err)
	}
	for _, paths := range [][]string{nil, {""}, {a, a}, {a, filepath.Join(alias, "a")}} {
		if err := CheckOutputs(paths...); !errors.Is(err, ErrInvalidPath) {
			t.Fatal(err)
		}
	}
	broken := filepath.Join(dir, "broken")
	if err := os.Symlink(filepath.Join(dir, "missing"), broken); err != nil {
		t.Fatal(err)
	}
	if err := CheckOutputs(broken); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	if err := CheckOutputs(filepath.Join(dir, "absent", "out")); !errors.Is(err, ErrOutput) {
		t.Fatal(err)
	}
	if err := WriteNewFiles([]File{{a, nil}, {broken, nil}}); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	if _, err := os.Stat(a); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrote before preflight")
	}
}
func TestFailedPairRemovesFirstFile(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses read-only proc filesystem")
	}
	a := filepath.Join(t.TempDir(), "first")
	b := filepath.Join("/proc", strconv.Itoa(os.Getpid()), "maas-output-test")
	if err := CheckOutputs(a, b); err != nil {
		t.Fatal(err)
	}
	if err := WriteNewFiles([]File{{a, []byte("first")}, {b, []byte("second")}}); !errors.Is(err, ErrOutput) {
		t.Fatal(err)
	}
	if _, err := os.Stat(a); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed pair left first file")
	}
}
