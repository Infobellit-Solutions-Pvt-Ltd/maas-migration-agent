package rvtools

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// MaxUploadBytes matches the existing discovery file-import limit.
const MaxUploadBytes = 64 << 20

const maxSheets = 200

// ErrNotRVTools means the workbook is readable but is not an RVTools export.
var ErrNotRVTools = errors.New("workbook is not an RVTools export")

// ErrTooLarge means the upload exceeds the size limit.
var ErrTooLarge = errors.New("workbook exceeds the upload size limit")

// Detection describes whether a workbook is an RVTools export.
type Detection struct {
	Valid          bool     `json:"valid"`
	FileName       string   `json:"file_name,omitempty"`
	SHA256         string   `json:"sha256"`
	SizeBytes      int      `json:"size_bytes"`
	RVToolsVersion string   `json:"rvtools_version,omitempty"`
	Sheets         []string `json:"sheets"`
	Reason         string   `json:"reason,omitempty"`
}

func workbookSheets(data []byte) ([]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not a readable .xlsx workbook: %w", err)
	}
	if len(zr.File) > 5000 {
		return nil, fmt.Errorf("workbook has too many archive entries")
	}
	var wbFile *zip.File
	for _, f := range zr.File {
		if f.Name == "xl/workbook.xml" {
			wbFile = f
			break
		}
	}
	if wbFile == nil {
		return nil, fmt.Errorf("not a readable .xlsx workbook: missing workbook definition")
	}
	rc, err := wbFile.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var wb struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := xml.NewDecoder(io.LimitReader(rc, 8<<20)).Decode(&wb); err != nil {
		return nil, fmt.Errorf("not a readable .xlsx workbook: %w", err)
	}
	names := make([]string, 0, len(wb.Sheets))
	for _, s := range wb.Sheets {
		names = append(names, s.Name)
	}
	return names, nil
}

func hasSheet(names []string, want string) bool {
	for _, n := range names {
		if normalize(n) == normalize(want) {
			return true
		}
	}
	return false
}

// IsRVTools reports whether data is an xlsx workbook containing a vInfo sheet.
func IsRVTools(data []byte) bool {
	names, err := workbookSheets(data)
	return err == nil && hasSheet(names, "vInfo")
}

// Detect checks validity, sheet inventory, and RVTools version.
func Detect(data []byte, fileName string) Detection {
	sum := sha256.Sum256(data)
	d := Detection{FileName: fileName, SHA256: hex.EncodeToString(sum[:]), SizeBytes: len(data), Sheets: []string{}}
	if len(data) > MaxUploadBytes {
		d.Reason = ErrTooLarge.Error()
		return d
	}
	names, err := workbookSheets(data)
	if err != nil {
		d.Reason = err.Error()
		return d
	}
	d.Sheets = names
	if len(names) > maxSheets {
		d.Reason = fmt.Sprintf("workbook has %d sheets; the limit is %d", len(names), maxSheets)
		return d
	}
	if !hasSheet(names, "vInfo") {
		d.Reason = fmt.Sprintf("%v (sheets found: %s)", ErrNotRVTools, strings.Join(names, ", "))
		return d
	}
	inv, err := Parse(bytes.NewReader(data), fileName, time.Now())
	if err != nil {
		d.Reason = err.Error()
		return d
	}
	d.Valid = true
	d.RVToolsVersion = inv.Export.RVToolsVersion
	return d
}
