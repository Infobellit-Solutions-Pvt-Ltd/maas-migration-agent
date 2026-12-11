// Package inventoryfile converts uploaded Cognos Excel/TSV or discovery JSON into inventory-import.v1.
package inventoryfile

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

// ErrUnsupported means the file type or workbook layout is not supported.
var ErrUnsupported = errors.New("unsupported inventory file")

// ErrInvalid means the file parsed but lacked required inventory facts.
var ErrInvalid = errors.New("invalid inventory file")

// Parse detects format from name/content and returns inventory-import.v1.
// accountIDOverride, when > 0, forces AccountID and stamps resources (required when Overview has no numeric id).
func Parse(filename string, data []byte, accountIDOverride int64) (stageagent.InventoryImport, error) {
	if len(data) == 0 {
		return stageagent.InventoryImport{}, fmt.Errorf("%w: empty file", ErrInvalid)
	}
	name := strings.ToLower(filepath.Base(filename))
	trimmed := bytes.TrimSpace(data)

	switch {
	case strings.HasSuffix(name, ".json") || bytes.HasPrefix(trimmed, []byte("{")) || bytes.HasPrefix(trimmed, []byte("[")):
		return parseJSON(data, accountIDOverride)
	case strings.HasSuffix(name, ".xlsx") || isZIP(data):
		return parseXLSX(data, accountIDOverride)
	case strings.HasSuffix(name, ".csv") || strings.HasSuffix(name, ".tsv") || isUTF16(data):
		return parseCognosTSV(data, accountIDOverride)
	default:
		// Try JSON, then UTF-16 TSV, then xlsx.
		if imp, err := parseJSON(data, accountIDOverride); err == nil {
			return imp, nil
		}
		if isUTF16(data) || bytes.Contains(data, []byte{'\t'}) {
			return parseCognosTSV(data, accountIDOverride)
		}
		if isZIP(data) {
			return parseXLSX(data, accountIDOverride)
		}
		return stageagent.InventoryImport{}, fmt.Errorf("%w: %s", ErrUnsupported, filename)
	}
}

func isZIP(data []byte) bool {
	return len(data) >= 4 && data[0] == 'P' && data[1] == 'K'
}

func isUTF16(data []byte) bool {
	return len(data) >= 2 && ((data[0] == 0xff && data[1] == 0xfe) || (data[0] == 0xfe && data[1] == 0xff))
}

func decodeUTF16(data []byte) (string, error) {
	if len(data) < 2 {
		return "", ErrInvalid
	}
	be := false
	if data[0] == 0xfe && data[1] == 0xff {
		be = true
		data = data[2:]
	} else if data[0] == 0xff && data[1] == 0xfe {
		data = data[2:]
	}
	if len(data)%2 != 0 {
		data = data[:len(data)-1]
	}
	u16 := make([]uint16, 0, len(data)/2)
	for i := 0; i+1 < len(data); i += 2 {
		if be {
			u16 = append(u16, uint16(data[i])<<8|uint16(data[i+1]))
		} else {
			u16 = append(u16, uint16(data[i+1])<<8|uint16(data[i]))
		}
	}
	return string(utf16.Decode(u16)), nil
}

func stampAccount(imp *stageagent.InventoryImport, accountID int64) {
	if accountID <= 0 {
		return
	}
	imp.AccountID = accountID
	for i := range imp.Inventory.Resources {
		if imp.Inventory.Resources[i].Kind != "managed_service" {
			imp.Inventory.Resources[i].AccountID = accountID
		}
	}
}

func defaultExportedAt() string {
	return time.Now().UTC().Format(time.RFC3339)
}
