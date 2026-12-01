package rmm

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/abdul-manaf-2/maas-lite/models"
)

func migrationLogFixture(t *testing.T, events ...migrationLogEvent) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jobid": 999, "msgid": "RSP_LOG_REPORT", "payload": map[string]any{"uilog": events}})
	if err != nil {
		t.Fatal(err)
	}
	return body
}
func logFixtureEvent(t *testing.T, sequence int64, job uint64, message, status string, payload any) migrationLogEvent {
	t.Helper()
	var event migrationLogEvent
	event.Sequence = sequence
	event.Timestamp = 1793146241774869
	event.Header.JobID = job
	event.Header.MessageID = message
	event.Header.Status = status
	var err error
	event.Payload, err = json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return event
}
func TestMigrationLogConfirmedActivityAndTerminalFailure(t *testing.T) {
	first := logFixtureEvent(t, 1, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", "010000022-source")
	tracking := logFixtureEvent(t, 2, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", "010'022-source")
	unrelated := logFixtureEvent(t, 3, 999, "RSP_SYNC_CHECKPOINT", "STATUS_ERROR", "secret body")
	got, err := mergeMigrationLog(migrationLogFixture(t, tracking, unrelated, first, tracking), 42, "source", models.MigrationObservation{Status: models.MigrationUnknown})
	if err != nil || got.Activity != "Tracking provisioning order" || got.Status != models.MigrationRunning || got.TransferProgressPercent != nil || got.ActivityAt == nil {
		t.Fatalf("unexpected activity: %+v, %v", got, err)
	}
	failure := logFixtureEvent(t, 4, 42, "RSP_SYNC_SUMMARY", "STATUS_ERROR", map[string]any{"password": "not-for-output"})
	got, err = mergeMigrationLog(migrationLogFixture(t, first, tracking, failure), 42, "source", models.MigrationObservation{Status: models.MigrationUnknown})
	if err != nil || got.Status != models.MigrationFailed || got.Error == "" {
		t.Fatalf("failure: %+v, %v", got, err)
	}
	encoded, _ := json.Marshal(got)
	if strings.Contains(string(encoded), "not-for-output") {
		t.Fatal("vendor secrets entered observation")
	}
}
func TestMigrationLogCopyProgressIsNotCompletion(t *testing.T) {
	for _, value := range []float64{0, 4, 100} {
		for _, wrapped := range []bool{false, true} {
			payload := any(map[string]any{"progress": value, "host": map[string]string{"hostname": "source"}, "apikey": "ignored"})
			if wrapped {
				payload = map[string]any{"NoticeCopyProgress": payload}
			}
			got, err := mergeMigrationLog(migrationLogFixture(t, logFixtureEvent(t, 1, 42, "NTC_COPY_PROGRESS", "STATUS_INFO", payload)), 42, "source", models.MigrationObservation{Status: models.MigrationUnknown})
			if err != nil || got.TransferProgressPercent == nil || *got.TransferProgressPercent != value || got.Status != models.MigrationRunning || got.ProgressSubject != "source" {
				t.Fatalf("value %v wrapped %v: %+v %v", value, wrapped, got, err)
			}
		}
	}
}
func TestMigrationLogRejectsInvalidEvidence(t *testing.T) {
	for _, payload := range []any{map[string]any{"progress": -1}, map[string]any{"progress": 101}, map[string]any{"progress": "50"}, map[string]any{"progress": 4, "NoticeCopyProgress": map[string]int{"progress": 5}}} {
		_, err := mergeMigrationLog(migrationLogFixture(t, logFixtureEvent(t, 1, 42, "NTC_COPY_PROGRESS", "STATUS_INFO", payload)), 42, "source", models.MigrationObservation{})
		if !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("accepted invalid progress: %v", err)
		}
	}
	first := logFixtureEvent(t, 1, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", "010000022-source")
	conflict := logFixtureEvent(t, 1, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", "010'022-source")
	if _, err := mergeMigrationLog(migrationLogFixture(t, first, conflict), 42, "source", models.MigrationObservation{}); !errors.Is(err, ErrInvalidResponse) {
		t.Fatalf("accepted conflicting sequence: %v", err)
	}
	unknown := logFixtureEvent(t, 2, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", "010unknown-source")
	got, err := mergeMigrationLog(migrationLogFixture(t, first, unknown), 42, "source", models.MigrationObservation{})
	if err != nil || got.Checkpoint != "SYNC_CHECKPOINT_EXAMINING_HOST" || got.Activity != "Examining host" || got.CheckpointNotice == "" {
		t.Fatalf("unknown checkpoint: %+v %v", got, err)
	}
}

func TestMigrationLogAdvancesToReadableRsyncAndShowsFailure(t *testing.T) {
	body := migrationLogFixture(t,
		logFixtureEvent(t, 1, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", "010'022-source"),
		logFixtureEvent(t, 2, 42, "RSP_SYNC_CHECKPOINT", "STATUS_INFO", map[string]string{"message": "rsync: copying source data"}),
	)
	got, err := mergeMigrationLog(body, 42, "source", models.MigrationObservation{Status: models.MigrationUnknown})
	if err != nil || got.Activity != "rsync: copying source data" || got.Checkpoint != "" {
		t.Fatalf("stale provisioning activity: %+v %v", got, err)
	}
	body = migrationLogFixture(t, logFixtureEvent(t, 3, 42, "RSP_SYNC_SUMMARY", "STATUS_ERROR", map[string]string{"error": "Failed to communicate with provisioned virtual server instance"}))
	got, err = mergeMigrationLog(body, 42, "source", got)
	if err != nil || got.Status != models.MigrationFailed || got.Error != "Failed to communicate with provisioned virtual server instance" {
		t.Fatalf("failure output: %+v %v", got, err)
	}
}
