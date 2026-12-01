package commandio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ValidDirectory accepts portable workspace-relative directory components.
func ValidDirectory(path string) bool {
	if !filepath.IsLocal(path) || path == "." || filepath.Clean(path) != path || strings.ContainsAny(path, "\\:") {
		return false
	}
	for _, part := range strings.Split(path, "/") {
		upper := strings.ToUpper(part)
		if upper == "CON" || upper == "PRN" || upper == "AUX" || upper == "NUL" {
			return false
		}
		if len(upper) == 4 && (strings.HasPrefix(upper, "COM") || strings.HasPrefix(upper, "LPT")) && upper[3] >= '1' && upper[3] <= '9' {
			return false
		}
		if part == "" {
			return false
		}
		for _, c := range part {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return false
			}
		}
	}
	return true
}

// CheckNewDirectory rejects existing destinations and symlinked/missing parents.
// Callers still use exclusive Mkdir to handle a competing creator.
func CheckNewDirectory(path string) error {
	if !ValidDirectory(path) {
		return ErrInvalidPath
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return ErrExists
		}
		return ErrOutput
	}
	parent, err := filepath.Abs(filepath.Dir(path))
	if err != nil {
		return ErrOutput
	}
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || resolved != parent {
		return ErrOutput
	}
	return nil
}
