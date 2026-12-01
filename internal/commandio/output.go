// Package commandio writes private command outputs without replacing existing files.
package commandio

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Safe file errors deliberately exclude paths and underlying filesystem details.
var (
	ErrInvalidPath = errors.New("invalid or duplicate output path")
	ErrExists      = errors.New("output already exists; choose a new destination")
	ErrOutput      = errors.New("cannot save output")
	ErrCleanup     = errors.New("some newly created outputs could not be removed")
)

// File is one output owned by a command. Its data/path must not be logged.
type File struct {
	Path string
	Data []byte
}

// CheckOutputs checks every destination, including symlinks and duplicate aliases.
// No file is created. WriteNewFiles also uses exclusive creation to handle races.
func CheckOutputs(paths ...string) error {
	_, err := outputPaths(paths)
	return err
}

func outputPaths(paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, ErrInvalidPath
	}
	resolved := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			return nil, ErrInvalidPath
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, ErrInvalidPath
		}
		parent, err := filepath.EvalSymlinks(filepath.Dir(absolute))
		if err != nil {
			return nil, ErrOutput
		}
		absolute = filepath.Join(parent, filepath.Base(absolute))
		if seen[absolute] {
			return nil, ErrInvalidPath
		}
		seen[absolute] = true
		if _, err := os.Lstat(absolute); err == nil {
			return nil, ErrExists
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, ErrOutput
		}
		resolved = append(resolved, absolute)
	}
	return resolved, nil
}

type createdFile struct {
	path string
	info os.FileInfo
}

// WriteNewFiles saves new 0600 files. On failure it removes outputs it created.
// The operation is not an atomic transaction across multiple files. Directories
// must already exist and should be private to the operator.
func WriteNewFiles(files []File) (resultErr error) {
	paths := make([]string, 0, len(files))
	for _, file := range files {
		paths = append(paths, file.Path)
	}
	paths, err := outputPaths(paths)
	if err != nil {
		return err
	}
	created := []createdFile{}
	defer func() {
		if resultErr == nil {
			return
		}
		for _, file := range created {
			current, err := os.Lstat(file.path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			// Avoid removing a replacement file owned by another writer.
			if err != nil || !os.SameFile(current, file.info) || os.Remove(file.path) != nil {
				resultErr = errors.Join(resultErr, ErrCleanup)
			}
		}
	}()
	for i, path := range paths {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			return ErrExists
		}
		if err != nil {
			return ErrOutput
		}
		info, err := file.Stat()
		if err != nil {
			_ = file.Close()
			if os.Remove(path) != nil {
				return errors.Join(ErrOutput, ErrCleanup)
			}
			return ErrOutput
		}
		created = append(created, createdFile{path: path, info: info})
		err = writeFile(file, files[i].Data)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			return ErrOutput
		}
	}
	return nil
}

func writeFile(file *os.File, data []byte) error {
	if err := file.Chmod(0600); err != nil {
		return ErrOutput
	}
	if _, err := file.Write(data); err != nil {
		return ErrOutput
	}
	if err := file.Sync(); err != nil {
		return ErrOutput
	}
	return nil
}
