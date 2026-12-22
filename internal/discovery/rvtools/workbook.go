package rvtools

import (
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/xuri/excelize/v2"
)

// Limits for an untrusted workbook. An .xlsx is a zip archive; these stop a
// small upload from expanding into gigabytes.
const (
	maxUnzippedBytes   = 1 << 30   // whole workbook, uncompressed
	maxUnzippedXMLPart = 256 << 20 // one sheet's XML kept in memory
	maxRowsPerSheet    = 1_000_000
)

// workbook is an opened export and what was learned about its sheets.
type workbook struct {
	file     *excelize.File
	present  map[string]string // normalized sheet name -> actual name
	sheets   []*SheetInfo
	warnings []string
}

func openWorkbook(r io.Reader) (*workbook, error) {
	file, err := excelize.OpenReader(r, excelize.Options{
		UnzipSizeLimit:    maxUnzippedBytes,
		UnzipXMLSizeLimit: maxUnzippedXMLPart,
	})
	if err != nil {
		return nil, fmt.Errorf("not a readable .xlsx workbook: %w", err)
	}
	if n := len(file.GetSheetList()); n > maxSheets {
		_ = file.Close()
		return nil, fmt.Errorf("workbook has %d sheets; the limit is %d", n, maxSheets)
	}
	wb := &workbook{file: file, present: map[string]string{}}
	for _, name := range file.GetSheetList() {
		wb.present[normalize(name)] = name
	}
	return wb, nil
}

func (wb *workbook) Close() { _ = wb.file.Close() }

// sheet is one sheet's rows with its header resolved.
type sheet struct {
	name    string
	columns map[string]int // normalized header -> index
	rows    [][]string
	info    *SheetInfo
}

// readSheet loads a sheet by name, trying older names too. A missing sheet
// is recorded and returns an empty sheet, so callers need no checks.
func (wb *workbook) readSheet(names ...string) *sheet {
	info := &SheetInfo{Name: names[0]}
	wb.sheets = append(wb.sheets, info)
	s := &sheet{name: names[0], columns: map[string]int{}, info: info}
	var actual string
	for _, name := range names {
		if found, ok := wb.present[normalize(name)]; ok {
			actual = found
			break
		}
	}
	if actual == "" {
		return s
	}
	info.Found, info.Name, s.name = true, actual, actual

	iter, err := wb.file.Rows(actual)
	if err != nil {
		wb.warnings = append(wb.warnings, fmt.Sprintf("sheet %s could not be read: %v", actual, err))
		return s
	}
	defer func() { _ = iter.Close() }()
	header := true
	for iter.Next() {
		cells, err := iter.Columns(excelize.Options{RawCellValue: true})
		if err != nil {
			wb.warnings = append(wb.warnings, fmt.Sprintf("sheet %s: a row could not be read: %v", actual, err))
			continue
		}
		if header {
			for i, cell := range cells {
				if key := normalize(cell); key != "" {
					if _, dup := s.columns[key]; !dup {
						s.columns[key] = i
					}
				}
			}
			header = false
			continue
		}
		if isBlank(cells) {
			continue
		}
		if len(s.rows) >= maxRowsPerSheet {
			wb.warnings = append(wb.warnings, fmt.Sprintf("sheet %s has more than %d rows; the rest were not read", actual, maxRowsPerSheet))
			break
		}
		s.rows = append(s.rows, cells)
	}
	info.Rows = len(s.rows)
	return s
}

// col finds a column by any of its names (RVTools renamed some over time,
// e.g. "Provisioned MB" became "Provisioned MiB"). It returns -1 when none
// exists, and records the first name as missing if the sheet has rows.
func (s *sheet) col(names ...string) int {
	for _, name := range names {
		if i, ok := s.columns[normalize(name)]; ok {
			return i
		}
	}
	if s.info.Found && len(s.rows) > 0 {
		s.info.MissingColumns = appendUnique(s.info.MissingColumns, names[0])
	}
	return -1
}

// row is one data row; its accessors take a column index from col and
// return the zero value for a missing column or an empty cell.
type row []string

func (r row) str(i int) string {
	if i < 0 || i >= len(r) {
		return ""
	}
	return strings.TrimSpace(r[i])
}

// num reads a number. Raw cell values have no thousands separators, but a
// cell stored as text might ("8,192"), so those are tolerated.
func (r row) num(i int) float64 {
	text := r.str(i)
	if text == "" {
		return 0
	}
	if v, err := strconv.ParseFloat(text, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
		return v
	}
	cleaned := strings.NewReplacer(",", "", " ", "", "%", "").Replace(text)
	if v, err := strconv.ParseFloat(cleaned, 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
		return v
	}
	return 0
}

func (r row) int(i int) int { return int(math.Round(r.num(i))) }

// gib reads a MiB column as GB (GiB), the unit RVTools sizes are in.
func (r row) gib(i int) float64 { return round2(r.num(i) / 1024) }

func (r row) bool(i int) bool {
	switch strings.ToLower(r.str(i)) {
	case "true", "yes", "1", "on", "enabled":
		return true
	default:
		return false
	}
}

// dateLayouts are the text forms RVTools writes dates in across locales.
var dateLayouts = []string{
	"2006/01/02 15:04:05", "2006-01-02 15:04:05", "2006/01/02 15:04", "2006-01-02 15:04",
	"1/2/2006 15:04:05", "1/2/2006 15:04", "1/2/06 15:04", "01/02/2006 15:04:05",
	"02.01.2006 15:04:05", "2006/01/02", "2006-01-02", time.RFC3339,
}

// time reads a date stored either as an Excel serial number or as text.
func (r row) time(i int) *time.Time {
	text := r.str(i)
	if text == "" {
		return nil
	}
	if serial, err := strconv.ParseFloat(text, 64); err == nil {
		if serial <= 0 || serial > 2958465 { // Excel's maximum date
			return nil
		}
		t, err := excelize.ExcelDateToTime(serial, false)
		if err != nil {
			return nil
		}
		return &t
	}
	for _, layout := range dateLayouts {
		if t, err := time.Parse(layout, text); err == nil {
			return &t
		}
	}
	return nil
}

// list splits a cell holding several values ("10.0.0.1, 10.0.0.2").
func (r row) list(i int) []string {
	var out []string
	for _, part := range strings.FieldsFunc(r.str(i), func(c rune) bool { return c == ',' || c == ';' || c == '\n' }) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

// normalize compares header and sheet names ignoring case, spaces and
// punctuation ("Provisioned MiB" == "provisionedmib").
func normalize(value string) string {
	var b strings.Builder
	for _, c := range strings.ToLower(value) {
		if unicode.IsLetter(c) || unicode.IsDigit(c) || c == '#' || c == '%' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func isBlank(cells []string) bool {
	for _, cell := range cells {
		if strings.TrimSpace(cell) != "" {
			return false
		}
	}
	return true
}

func appendUnique(values []string, value string) []string {
	for _, v := range values {
		if v == value {
			return values
		}
	}
	return append(values, value)
}

func round2(value float64) float64 { return math.Round(value*100) / 100 }
