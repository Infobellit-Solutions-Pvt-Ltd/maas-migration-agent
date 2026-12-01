package commandio

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadJSON(t *testing.T) {
	for _, tt := range []struct {
		name, content string
		limit         int
		valid         bool
	}{
		{"valid", `{"name":"ok"}`, 13, true},
		{"whitespace", `{"name":"ok"} `, 14, true},
		{"unknown", `{"secret":"never-print"}`, 100, false},
		{"malformed", `{`, 100, false},
		{"trailing", `{"name":"ok"} {}`, 100, false},
		{"oversized", `{"name":"ok"}`, 12, false},
		{"invalid bound", `{}`, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "input.json")
			if err := os.WriteFile(path, []byte(tt.content), 0600); err != nil {
				t.Fatal(err)
			}
			var value struct {
				Name string `json:"name"`
			}
			err := ReadJSON(path, tt.limit, &value)
			if tt.valid && (err != nil || value.Name != "ok") {
				t.Fatal(err)
			}
			if !tt.valid && !errors.Is(err, ErrInput) {
				t.Fatalf("expected sanitized input error: %v", err)
			}
		})
	}
	if err := ReadJSON(t.TempDir(), 100, new(any)); !errors.Is(err, ErrInput) {
		t.Fatal("directory accepted")
	}
	if err := ReadJSON(filepath.Join(t.TempDir(), "absent"), 100, new(any)); !errors.Is(err, ErrInput) {
		t.Fatal("missing input accepted")
	}
}
