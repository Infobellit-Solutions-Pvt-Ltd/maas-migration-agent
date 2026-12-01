package rmm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJobLogRedactionPreservesStructureAndLargeNumbers(t *testing.T) {
	body := json.RawMessage(`{"job":18446744073709551615,"nested":[{"Authorization":"unknown-token","private_key":"PRIVATE SECRET"}],"args":{"-p":"short-flag-secret"},"echo":"unknown-token PRIVATE SECRET configured-pass", "lines":"Safe line\nhost sync -p 'unknown password'\nStill safe","embedded":"{\"password\":\"hidden\"}"}`)
	clean, err := redactJobLogResponse(body, " configured-pass ")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"unknown-token", "PRIVATE SECRET", "configured-pass", "unknown password", "hidden", "short-flag-secret"} {
		if strings.Contains(string(clean), secret) {
			t.Fatal("credential exposed")
		}
	}
	for _, keep := range []string{"18446744073709551615", "Safe line", "Still safe", "nested"} {
		if !strings.Contains(string(clean), keep) {
			t.Fatal("nonsecret diagnostic content lost")
		}
	}
}

func TestNormalizeJobLogResponses(t *testing.T) {
	for _, body := range []string{`{"msgid":"LOG"}`, `"{\"msgid\":\"LOG\"}"`, `["line"]`, `"plain log line"`} {
		value, err := normalizeJobLogResponse([]byte(body))
		if err != nil || !json.Valid(value) {
			t.Fatal("valid JSON response rejected", err)
		}
	}
	for _, body := range []string{"", "not JSON", `{"broken":`, `{} {}`} {
		if _, err := normalizeJobLogResponse([]byte(body)); err == nil {
			t.Fatal("invalid response accepted")
		}
	}
	var missing *JobLogResponse
	if _, err := missing.RedactedBody(); err == nil {
		t.Fatal("nil response accepted")
	}
}

func TestJobLogRedactsSessionIdentifiersAndTheirEchoes(t *testing.T) {
	for _, field := range []string{"web_session_id", "session_id", "webSessionID", "auth_session_id", "session_key"} {
		t.Run(field, func(t *testing.T) {
			secret := "synthetic-session-value-12345"
			original, _ := json.Marshal(map[string]any{"jobid": 26931, "payload": map[string]any{"uilog": []any{map[string]any{"msghdr": map[string]any{field: secret, "session_duration": 900}, "echo": "repeated " + secret, "message": "Readable checkpoint"}}}})
			before := append([]byte(nil), original...)
			clean, err := redactJobLogResponse(original)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(clean), secret) {
				t.Fatal("session identifier escaped diagnostic redaction")
			}
			if !strings.Contains(string(clean), "Readable checkpoint") || !strings.Contains(string(clean), `"session_duration":900`) || !strings.Contains(string(clean), `"jobid":26931`) {
				t.Fatal("nonsecret diagnostic fields lost")
			}
			if string(original) != string(before) {
				t.Fatal("original vendor response mutated")
			}
		})
	}
	body := json.RawMessage(`{"message":"before\nweb_session_id=synthetic-raw-session\nafter","embedded":"{\"web_session_id\":\"synthetic-embedded-session\"}"}`)
	clean, err := redactJobLogResponse(body)
	if err != nil || strings.Contains(string(clean), "synthetic-raw-session") || strings.Contains(string(clean), "synthetic-embedded-session") {
		t.Fatal("session-bearing text was exposed", err)
	}
	if !strings.Contains(string(clean), "before") || !strings.Contains(string(clean), "after") {
		t.Fatal("unrelated log lines lost")
	}
}
