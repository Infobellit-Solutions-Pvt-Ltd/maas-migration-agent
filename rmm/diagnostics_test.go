package rmm

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCommandDiagnosticsAllowlistAndRedaction(t *testing.T) {
	password, token, apiKey := "session", "test-session-token", "api-\"key\\with-newline\n"
	encodedKey, _ := json.Marshal(apiKey)
	body, err := json.Marshal(map[string]any{
		"msgid": "RSP_ERROR",
		"payload": map[string]any{"error": "INVALID_ARGUMENT", "success": "NOT_CREATED",
			"msg":    "unknown argument --region; " + password + "; " + token + "; " + apiKey + "; " + string(encodedKey),
			"apikey": apiKey, "credentials": "never-forward-this-field"},
		"args": map[string]string{"--apikey": apiKey},
	})
	if err != nil {
		t.Fatal(err)
	}
	details := commandDiagnostics(body, "", password, token, apiKey)
	if details.MessageID != "RSP_ERROR" || details.ErrorCode != "INVALID_ARGUMENT" || details.SuccessCode != "NOT_CREATED" || !strings.Contains(details.Message, "unknown argument --region") {
		t.Fatal("diagnostics lost the vendor message/code")
	}
	for _, secret := range []string{password, token, apiKey, string(encodedKey), "never-forward-this-field"} {
		for _, field := range []string{details.Message, details.MessageID, details.ErrorCode, details.SuccessCode} {
			if strings.Contains(field, secret) {
				t.Fatal("diagnostics exposed a secret or a non-allowlisted field")
			}
		}
	}
	if strings.Contains(details.Message, "test-[REDACTED]-token") {
		t.Fatal("short-secret replacement exposed part of an overlapping token")
	}
}

func TestCommandDiagnosticsUnknownFieldsAndBounds(t *testing.T) {
	for _, body := range []string{"", "not-json", `[]`, `{"payload":{"credentials":"private"}}`, `{"payload":["private"]}`} {
		if got := commandDiagnostics([]byte(body)); got != (CommandDiagnostics{}) {
			t.Fatal("unexpected diagnostics from an unsupported response shape")
		}
	}
	body, _ := json.Marshal(map[string]string{"message": strings.Repeat("界", 3000), "error_code": "BAD_COMMAND"})
	details := commandDiagnostics(body)
	if !utf8.ValidString(details.Message) || len(details.Message) > 2051 || !strings.HasSuffix(details.Message, "…") || details.ErrorCode != "BAD_COMMAND" {
		t.Fatal("diagnostic fallback or UTF-8 length bound failed")
	}
}
