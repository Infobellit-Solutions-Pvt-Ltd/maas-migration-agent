package rmm

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"
)

// CommandDiagnostics contains only selected vendor message fields. It never
// contains the raw response, credentials, arguments, or an authentication token.
// These fields are diagnostic evidence, not a verified command-result contract.
type CommandDiagnostics struct {
	MessageID   string
	Message     string
	ErrorCode   string
	SuccessCode string
}

func commandDiagnostics(body []byte, secrets ...string) CommandDiagnostics {
	var response map[string]json.RawMessage
	if json.Unmarshal(body, &response) != nil {
		return CommandDiagnostics{}
	}
	var payload map[string]json.RawMessage
	_ = json.Unmarshal(response["payload"], &payload)
	readText := func(fields map[string]json.RawMessage, names ...string) string {
		for _, name := range names {
			var value string
			if json.Unmarshal(fields[name], &value) == nil && value != "" {
				return value
			}
		}
		return ""
	}
	details := CommandDiagnostics{
		MessageID:   readText(response, "msgid"),
		Message:     readText(payload, "msg", "message", "error_message", "detail"),
		ErrorCode:   readText(payload, "error", "error_code", "errorcode"),
		SuccessCode: readText(payload, "success"),
	}
	if details.Message == "" {
		details.Message = readText(response, "message", "msg", "error_message", "detail")
	}
	if details.ErrorCode == "" {
		details.ErrorCode = readText(response, "error", "error_code", "errorcode")
	}
	// Replace longest secrets first so overlapping credentials cannot cause a
	// shorter replacement to expose the remainder of a longer credential.
	sort.Slice(secrets, func(i, j int) bool { return len(secrets[i]) > len(secrets[j]) })
	pairs := make([]string, 0, 2*len(secrets))
	for _, secret := range secrets {
		if secret != "" {
			pairs = append(pairs, secret, "[REDACTED]")
			// Also cover a vendor message embedding JSON-escaped credentials.
			encoded, _ := json.Marshal(secret)
			pairs = append(pairs, string(encoded[1:len(encoded)-1]), "[REDACTED]")
		}
	}
	replacer := strings.NewReplacer(pairs...)
	clean := func(value string) string {
		value = replacer.Replace(value)
		if len(value) > 2048 {
			value = value[:2048]
			for !utf8.ValidString(value) {
				value = value[:len(value)-1]
			}
			value += "…"
		}
		return value
	}
	details.MessageID = clean(details.MessageID)
	details.Message = clean(details.Message)
	details.ErrorCode = clean(details.ErrorCode)
	details.SuccessCode = clean(details.SuccessCode)
	return details
}
