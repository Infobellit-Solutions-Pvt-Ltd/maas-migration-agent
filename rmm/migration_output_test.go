package rmm

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/abdul-manaf-2/maas-lite/models"
)

func TestMigrationOutputKeepsExactJobAndSanitizesMessages(t *testing.T) {
	body := migrationLogFixture(t,
		logFixtureEvent(t, 4, 42, "RSP_SYNC_SUMMARY", "STATUS_ERROR", map[string]string{"error": "Failed to communicate with provisioned virtual server instance", "api_key": "opaque-value-999"}),
		logFixtureEvent(t, 1, 42, "CMD_SYNC_HOST", "STATUS_INFO", "host sync --password source-secret"),
		logFixtureEvent(t, 2, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", "010'022-source"),
		logFixtureEvent(t, 3, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", map[string]string{"message": "rsync: copying files; echo opaque-value-999", "web_session_id": "session-secret"}),
		logFixtureEvent(t, 5, 99, "RSP_SYNC_SUMMARY", "STATUS_ERROR", "unrelated job output"),
		logFixtureEvent(t, 6, 42, "RSP_CMD_ACCEPTED", "STATUS_INFO", "Accepted command host sync --user username-only"),
	)
	result, err := migrationOutput(&JobLogResponse{JobID: 42, Body: body, secrets: []string{"source-secret"}}, "source")
	if err != nil || len(result.Items) != 5 || result.JobID != 42 {
		t.Fatalf("output: %+v %v", result, err)
	}
	if result.Items[1].Message != "Tracking provisioning order" || !strings.Contains(result.Items[2].Message, "rsync") || result.Items[3].Level != "error" || result.Items[3].RecordedAt == nil {
		t.Fatalf("missing readable output: %+v", result.Items)
	}
	encoded, _ := json.Marshal(result)
	for _, secret := range []string{"opaque-value-999", "session-secret", "source-secret", "unrelated job output", "--password", "web_session_id", "username-only"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("output exposed %s", secret)
		}
	}
}
func TestMigrationOutputBoundsUnknownPayloadsAndDuplicates(t *testing.T) {
	events := []migrationLogEvent{}
	for i := 1; i <= 502; i++ {
		events = append(events, logFixtureEvent(t, int64(i), 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", fmt.Sprintf("010unsupported-secret-%d", i)))
	}
	events = append(events, events[len(events)-1])
	result, err := migrationOutput(&JobLogResponse{JobID: 42, Body: migrationLogFixture(t, events...)}, "source")
	if err != nil || len(result.Items) != 500 || result.OmittedEntries != 2 || result.Items[0].Sequence != 3 || !result.Items[0].Encoded {
		t.Fatalf("bounds: %+v %v", result, err)
	}
	encoded, _ := json.Marshal(result)
	if strings.Contains(string(encoded), "unsupported-secret") {
		t.Fatal("unknown compact payload exposed")
	}
	for _, body := range []string{`[]`, `{"msgid":"OTHER"}`, `{"msgid":"RSP_LOG_REPORT","payload":{"uilog":"wrong"}}`} {
		if _, err = migrationOutput(&JobLogResponse{JobID: 42, Body: []byte(body)}, "source"); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("accepted malformed envelope: %v", err)
		}
	}
	bad := logFixtureEvent(t, 1, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", map[string]string{"message": "hello"})
	different := bad
	different.Payload = json.RawMessage(`"different"`)
	if _, err = migrationOutput(&JobLogResponse{JobID: 42, Body: migrationLogFixture(t, bad, different)}, "source"); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("conflicting sequence accepted: %v", err)
	}
}

func TestCapturedCompactSyncErrorAppearsInOutputAndStatus(t *testing.T) {
	const reason = "Failed to communicate with provisioned virtual server instance"
	failure := logFixtureEvent(t, 13752, 26931, "RSP_SYNC_ERROR", "STATUS_ERROR", "010 022>"+reason)
	failure.Timestamp = 1793147210623309
	summary := logFixtureEvent(t, 13753, 26931, "RSP_SYNC_SUMMARY", "STATUS_ERROR", map[string]int{"done": 0, "remaining": 0})
	body := migrationLogFixture(t, failure, summary)
	output, err := migrationOutput(&JobLogResponse{JobID: 26931, Body: body}, "source")
	if err != nil || len(output.Items) != 2 || output.Items[0].Message != reason || output.Items[0].Encoded || output.Items[0].Level != "error" || output.Items[0].RecordedAt.UnixMicro() != failure.Timestamp {
		t.Fatalf("captured error: %+v %v", output, err)
	}
	observed, err := mergeMigrationLog(body, 26931, "source", models.MigrationObservation{Status: models.MigrationUnknown})
	if err != nil || observed.Status != models.MigrationFailed || observed.Error != reason || observed.TransferProgressPercent != nil {
		t.Fatalf("failure observation: %+v %v", observed, err)
	}
}
func TestCompactSyncErrorDecoderIsScopedAndRedacted(t *testing.T) {
	for _, tc := range []struct{ message, payload, want string }{
		{"RSP_SYNC_ERROR", "010 022>Different target failure", "Different target failure"},
		{"RSP_SYNC_ERROR", "010 022>", ""},
		{"RSP_SYNC_ERROR", "010X022>Unsupported layout", ""},
		{"RSP_SYNC_CHECKPOINT", "010 022>Wrong event type", ""},
		{"RSP_SYNC_ERROR", "Plain error remains supported", "Plain error remains supported"},
	} {
		event := logFixtureEvent(t, 1, 42, tc.message, "STATUS_ERROR", tc.payload)
		if got := readableEventMessage(event); got != tc.want {
			t.Errorf("%q %q => %q; want %q", tc.message, tc.payload, got, tc.want)
		}
	}
	event := logFixtureEvent(t, 1, 42, "RSP_SYNC_ERROR", "STATUS_ERROR", "010 022>Target failed: opaque-value-555")
	body := migrationLogFixture(t, event)
	output, err := migrationOutput(&JobLogResponse{JobID: 42, Body: body, secrets: []string{"opaque-value-555"}}, "source")
	if err != nil || len(output.Items) != 1 || !strings.Contains(output.Items[0].Message, "[REDACTED]") || output.Items[0].Encoded {
		t.Fatalf("redacted compact error: %+v %v", output, err)
	}
	encoded, _ := json.Marshal(output)
	if strings.Contains(string(encoded), "opaque-value-555") {
		t.Fatal("decoded error exposed secret")
	}
	// Unrelated nested job errors must not enter either output or migration state.
	output, err = migrationOutput(&JobLogResponse{JobID: 99, Body: body}, "source")
	if err != nil || len(output.Items) != 0 {
		t.Fatalf("unrelated job leaked: %+v %v", output, err)
	}
}
