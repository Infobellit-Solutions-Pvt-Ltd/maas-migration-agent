package commandio

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestReadJSONDataBindsExactBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.json")
	data := []byte(" { \"value\": 1 }\n")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Value int `json:"value"`
	}
	raw, err := ReadJSONData(path, 100, &result)
	if err != nil || !bytes.Equal(raw, data) || result.Value != 1 {
		t.Fatal("validated bytes changed", err)
	}
	raw, err = ReadJSONData(path, 1, &result)
	if !errors.Is(err, ErrInput) || raw != nil {
		t.Fatal("failed read returned content", err)
	}
	if err := os.WriteFile(path, []byte(`{"secret":"do-not-return"}`), 0600); err != nil {
		t.Fatal(err)
	}
	raw, err = ReadJSONData(path, 100, &result)
	if !errors.Is(err, ErrInput) || raw != nil {
		t.Fatal("malformed read returned content", err)
	}
}
func TestNewDirectoryChecks(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := CheckNewDirectory("new"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("existing", 0700); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(CheckNewDirectory("existing"), ErrExists) {
		t.Fatal("existing directory accepted")
	}
	if err := os.Symlink("existing", "alias"); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
	} else {
		for _, path := range []string{"alias/new", "missing/new"} {
			if CheckNewDirectory(path) == nil {
				t.Fatal("unsafe parent", path)
			}
		}
	}
	for _, path := range []string{"../new", "/tmp/new", "NUL", "dir/COM1", "dir\\new", "dir.", "dir:other"} {
		if ValidDirectory(path) || !errors.Is(CheckNewDirectory(path), ErrInvalidPath) {
			t.Fatal("unsafe syntax", path)
		}
	}
}
