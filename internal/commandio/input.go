package commandio

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
)

// ErrInput deliberately excludes input paths, content and decoder diagnostics.
var ErrInput = errors.New("input must be bounded strict JSON in a regular file")

// ReadJSON rejects unknown fields and trailing values; maxBytes must be positive.
func ReadJSON(path string, maxBytes int, destination any) error {
	_, err := ReadJSONData(path, maxBytes, destination)
	return err
}

// ReadJSONData returns the exact validated bytes so callers can bind artifact hashes.
// On failure it returns no data and never exposes parser diagnostics.
func ReadJSONData(path string, maxBytes int, destination any) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, ErrInput
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(maxBytes) {
		return nil, ErrInput
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, ErrInput
	}
	defer func() { _ = file.Close() }()
	// Recheck the opened descriptor in case the path changed between Stat and Open.
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(maxBytes) {
		return nil, ErrInput
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(maxBytes)))
	if err != nil {
		return nil, ErrInput
	}
	var overflow [1]byte
	n, err := file.Read(overflow[:])
	if n != 0 || !errors.Is(err, io.EOF) {
		return nil, ErrInput
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if decoder.Decode(destination) != nil {
		return nil, ErrInput
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, ErrInput
	}
	return data, nil
}
