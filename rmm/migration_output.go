package rmm

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/abdul-manaf-2/maas-lite/models"
)

const maxMigrationOutputEntries = 500

var logMessageID = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,95}$`)

// FetchMigrationOutput reads the existing job's sanitized event output only.
// It does not submit commands, infer completion, or modify migration state.
func (c *Client) FetchMigrationOutput(ctx context.Context, jobID uint64, source string) (models.MigrationOutput, error) {
	log, err := c.FetchJobLog(ctx, jobID)
	if err != nil {
		return models.MigrationOutput{}, err
	}
	return migrationOutput(log, source)
}

func migrationOutput(log *JobLogResponse, source string) (models.MigrationOutput, error) {
	out := models.MigrationOutput{JobID: log.JobID, FetchedAt: time.Now().UTC(), Items: []models.MigrationOutputEntry{}}
	body, err := log.RedactedBody()
	if err != nil {
		return out, err
	}
	var envelope struct {
		MessageID string `json:"msgid"`
		Payload   struct {
			Events []migrationLogEvent `json:"uilog"`
		} `json:"payload"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.MessageID != "RSP_LOG_REPORT" || len(envelope.Payload.Events) > 10000 {
		return out, ErrInvalidResponse
	}
	events := envelope.Payload.Events
	sort.SliceStable(events, func(i, j int) bool { return events[i].Sequence < events[j].Sequence })
	var previous *migrationLogEvent
	for i := range events {
		event := &events[i]
		if event.Header.JobID != log.JobID {
			continue
		}
		if event.Sequence <= 0 || !logMessageID.MatchString(event.Header.MessageID) {
			return out, ErrInvalidResponse
		}
		if previous != nil && previous.Sequence == event.Sequence {
			if previous.Header != event.Header || previous.Timestamp != event.Timestamp || string(previous.Payload) != string(event.Payload) {
				return out, ErrInvalidResponse
			}
			continue
		}
		previous = event
		entry := models.MigrationOutputEntry{Sequence: event.Sequence, RecordedAt: logEventTime(event.Timestamp), Code: event.Header.MessageID, Level: "info"}
		switch event.Header.Status {
		case "STATUS_ERROR":
			entry.Level = "error"
		case "STATUS_OK":
			entry.Level = "success"
		case "STATUS_INFO":
			entry.Level = "info"
		default:
			entry.Level = "unknown"
		}
		switch event.Header.MessageID {
		case "CMD_SYNC_HOST":
			entry.Message = "Direct-sync command submitted (command arguments omitted)"
		case "RSP_CMD_ACCEPTED":
			entry.Message = "MMM accepted the command"
		case "RSP_SYNC_CHECKPOINT":
			_, entry.Message = checkpointActivity(event.Payload, source)
		case "NTC_COPY_PROGRESS":
			entry.Message = "Data transfer progress reported"
		}
		if text := readableEventMessage(*event); text != "" && event.Header.MessageID != "CMD_SYNC_HOST" && event.Header.MessageID != "RSP_CMD_ACCEPTED" {
			entry.Message = text
		}
		if entry.Message == "" {
			entry.Message = "MMM event received; no supported readable message"
			entry.Encoded = true
		}
		out.Items = append(out.Items, entry)
	}
	if len(out.Items) > maxMigrationOutputEntries {
		out.OmittedEntries = len(out.Items) - maxMigrationOutputEntries
		out.Items = out.Items[out.OmittedEntries:]
	}
	return out, nil
}

// Read only explicit message fields, or plain text. Never expose unknown objects,
// command snapshots, or compact payloads that may contain undiscovered secrets.
func readableLogMessage(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) != nil {
		var fields struct {
			Message string `json:"message"`
			Error   string `json:"error"`
			Reason  string `json:"reason"`
		}
		if json.Unmarshal(raw, &fields) != nil {
			return ""
		}
		text = fields.Message
		if text == "" {
			text = fields.Error
		}
		if text == "" {
			text = fields.Reason
		}
	}
	text = strings.TrimSpace(text)
	if text == redactedLogValue {
		return "Sensitive log content redacted"
	}
	if text == "" || strings.HasPrefix(text, "010") || strings.ContainsAny(text[:1], "{[<") {
		return ""
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "host sync") || strings.Contains(lower, "auth user") {
		return "Command details omitted"
	}
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, text)
	if len([]rune(text)) > 1024 {
		text = string([]rune(text)[:1024]) + "…"
	}
	return text
}

// readableEventMessage decodes only the captured RSP_SYNC_ERROR string layout.
// Other compact layouts stay unsupported; this is not a general vendor decoder.
func readableEventMessage(event migrationLogEvent) string {
	if event.Header.MessageID == "RSP_SYNC_ERROR" {
		var compact string
		if json.Unmarshal(event.Payload, &compact) == nil {
			if message, ok := strings.CutPrefix(compact, "010 022>"); ok {
				raw, err := json.Marshal(message)
				if err != nil {
					return ""
				}
				return readableLogMessage(raw)
			}
		}
	}
	return readableLogMessage(event.Payload)
}
