package rmm

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const redactedLogValue = "[REDACTED]"

// Redact whole credential-bearing lines rather than guessing shell quoting or
// the length of an unknown password. Other lines retain their diagnostic shape.
var credentialLogLine = regexp.MustCompile(`(?i)(--?(password|passwd|passphrase|api[-_]?key|access[-_]?key|secret|token|credential|p)(\s|=|:|$)|\b(password|passwd|passphrase|api[-_]?key|access[-_]?key|secret|token|authorization)\b["']?\s*[:=]|\b(authorization\s*:|bearer\s+|token\s+))`)

// Session IDs may authorize API access even when the vendor does not label them tokens.
var sessionLogLine = regexp.MustCompile(`(?i)\b(?:web[_-]?|auth[_-]?)?session[_-]?(?:id|key)\b["']?\s*[:=]`)

func redactJobLogResponse(body json.RawMessage, secrets ...string) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if !json.Valid(body) || decoder.Decode(&value) != nil {
		return nil, ErrInvalidResponse
	}
	// Discover values under sensitive keys first so echoes elsewhere are removed.
	known := append([]string(nil), secrets...)
	for _, secret := range secrets {
		if trimmed := strings.TrimSpace(secret); trimmed != "" && trimmed != secret {
			known = append(known, trimmed)
		}
	}
	var collect func(any, bool)
	collect = func(v any, sensitive bool) {
		switch item := v.(type) {
		case map[string]any:
			for key, child := range item {
				collect(child, sensitive || sensitiveLogField(key))
			}
		case []any:
			for _, child := range item {
				collect(child, sensitive)
			}
		case string:
			if sensitive && item != "" {
				known = append(known, item)
			}
		}
	}
	collect(value, false)
	sort.Slice(known, func(i, j int) bool { return len(known[i]) > len(known[j]) })
	pairs := make([]string, 0, len(known)*4)
	for _, secret := range known {
		if secret == "" {
			continue
		}
		pairs = append(pairs, secret, redactedLogValue)
		escaped, _ := json.Marshal(secret)
		pairs = append(pairs, string(escaped[1:len(escaped)-1]), redactedLogValue)
	}
	replacer := strings.NewReplacer(pairs...)
	cleanText := func(text string) string {
		if strings.Contains(text, "PRIVATE KEY-----") {
			return redactedLogValue
		}
		lines := strings.Split(text, "\n")
		for i, line := range lines {
			if credentialLogLine.MatchString(line) || sessionLogLine.MatchString(line) {
				lines[i] = redactedLogValue
			} else {
				lines[i] = replacer.Replace(line)
			}
		}
		return strings.Join(lines, "\n")
	}
	var clean func(any) any
	clean = func(v any) any {
		switch item := v.(type) {
		case map[string]any:
			result := make(map[string]any, len(item))
			for key, child := range item {
				if sensitiveLogField(key) {
					result[cleanText(key)] = redactedLogValue
				} else {
					result[cleanText(key)] = clean(child)
				}
			}
			return result
		case []any:
			for i, child := range item {
				item[i] = clean(child)
			}
			return item
		case string:
			return cleanText(item)
		default:
			return item
		}
	}
	encoded, err := json.Marshal(clean(value))
	if err != nil {
		return nil, ErrInvalidResponse
	}
	return encoded, nil
}

func sensitiveLogField(key string) bool {
	key = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, key)
	if key == "p" || key == "pwd" {
		return true
	}
	for _, marker := range []string{"password", "passwd", "passphrase", "apikey", "accesskey", "privatekey", "secret", "token", "credential", "authorization", "cookie", "sessionid", "sessionkey"} {
		if strings.Contains(key, marker) {
			return true
		}
	}
	return false
}
