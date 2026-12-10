// Package landingzonecli shares local approval and input collection between commands.
package landingzonecli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

// Safe interaction errors contain neither paths nor submitted values.
var (
	ErrDesign = errors.New("saved design is unavailable, incomplete or changed")
	ErrInput  = errors.New("landing-zone input collection incomplete")
	ErrOutput = errors.New("cannot save landing-zone request")
)

type preview struct {
	path, hash string
	result     targetdesign.Result
	refs       map[string]landingzone.DesignReference
	diagrams   map[string]string
}

func hash(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func isHash(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(value) == 64 && len(decoded) == 32
}

func loadPreview(ctx context.Context, path string, maxBytes int) (preview, error) {
	var p preview
	if err := ctx.Err(); err != nil {
		return p, err
	}
	if maxBytes <= 0 {
		return p, ErrInput
	}
	data, err := commandio.ReadJSONData(path, maxBytes, &p.result)
	if err != nil {
		return p, ErrDesign
	}
	if p.result.Status != "PASS" || len(p.result.Options) != 2 || !isHash(p.result.InputHash) || p.result.PolicyVersion == "" {
		return p, ErrDesign
	}
	p.path, p.hash = path, hash(data)
	p.refs = map[string]landingzone.DesignReference{}
	p.diagrams = map[string]string{}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return p, ErrDesign
	}
	defer func() { _ = root.Close() }()
	remaining := maxBytes - len(data)
	for i, option := range p.result.Options {
		// shortcut: landing-zone capture still keys slots option1/option2 by index; upgrade when capture selects by design option id
		id := "option" + strconv.Itoa(i+1)
		if option.ID == "" || !isHash(option.DiagramHash) {
			return p, ErrDesign
		}
		filename := "diagram-" + id + ".svg"
		file, err := root.OpenFile(filename, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return p, ErrDesign
		}
		info, statErr := file.Stat()
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > int64(remaining) {
			_ = file.Close()
			return p, ErrDesign
		}
		contents, readErr := io.ReadAll(io.LimitReader(file, int64(remaining)+1))
		closeErr := file.Close()
		if readErr != nil || closeErr != nil || len(contents) > remaining || hash(contents) != option.DiagramHash || !bytes.Contains(contents, []byte("<svg")) {
			return p, ErrDesign
		}
		remaining -= len(contents)
		p.refs[id] = landingzone.DesignReference{DesignSHA256: p.hash, InputSHA256: p.result.InputHash, PolicyVersion: p.result.PolicyVersion, OptionID: id, DiagramSHA256: option.DiagramHash}
		p.diagrams[id] = filepath.Join(filepath.Dir(path), filename)
	}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	return p, nil
}
func (p preview) unchanged(ctx context.Context, maxBytes int) error {
	now, err := loadPreview(ctx, p.path, maxBytes)
	if err != nil {
		return err
	}
	if now.hash != p.hash || now.refs["option1"] != p.refs["option1"] || now.refs["option2"] != p.refs["option2"] {
		return ErrDesign
	}
	return nil
}
