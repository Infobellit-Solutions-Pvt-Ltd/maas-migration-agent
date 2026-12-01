package rmm

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
)

type migrationLogEvent struct {
	Header struct {
		JobID     uint64 `json:"jobid"`
		MessageID string `json:"msgid"`
		Status    string `json:"status"`
	} `json:"msghdr"`
	Sequence  int64           `json:"seqnum"`
	Timestamp int64           `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}

type checkpointSignature struct{ prefix, id, activity string }

// These signatures are confirmed by paired REST and readable CLI captures.
// This is deliberately not a general decoder for the vendor's compact format.
var capturedCheckpoints = []checkpointSignature{
	{"010000022", "SYNC_CHECKPOINT_EXAMINING_HOST", "Examining host"},
	{"010001022", "SYNC_CHECKPOINT_HOST_EXAMINED", "Host examination completed"},
	{"010%022", "SYNC_CHECKPOINT_AUTOPROVISIONING_TARGET", "Autoprovisioning target"},
	{"010&022", "SYNC_CHECKPOINT_AUTOPROVISION_ORDER_PLACED", "Provisioning order placed"},
	{"010'022", "SYNC_CHECKPOINT_AUTOPROVISION_TRACKING_ORDER", "Tracking provisioning order"},
	{"010(022", "SYNC_CHECKPOINT_TARGET_CREATED", "Target created"},
	{"010*022", "SYNC_CHECKPOINT_PROVISIONING_COMPLETE", "Target provisioning completed"},
	{"010037022", "SYNC_CHECKPOINT_CHECKING_TARGET_OS", "Checking target OS"},
	{"010002022", "SYNC_CHECKPOINT_DEPLOYING_MICROKERNEL", "Deploying MMM microkernel"},
	{"010003022", "SYNC_CHECKPOINT_MICROKERNEL_DEPLOYED", "MMM microkernel deployed"},
	{"010004022", "SYNC_CHECKPOINT_BOOTING_MICROKERNEL", "Booting MMM microkernel"},
}

func logEventTime(microseconds int64) *time.Time {
	if microseconds <= 0 || microseconds > 253402300799999999 {
		return nil
	}
	stamp := time.UnixMicro(microseconds).UTC()
	return &stamp
}
func checkpointActivity(raw json.RawMessage, source string) (string, string) {
	var compact string
	if json.Unmarshal(raw, &compact) == nil {
		if !strings.Contains(compact, source) {
			return "", ""
		}
		for _, signature := range capturedCheckpoints {
			if strings.HasPrefix(compact, signature.prefix) {
				return signature.id, signature.activity
			}
		}
		return "", ""
	}
	// Structured checkpoint IDs may be supplied by future JSON-capable appliances.
	var checkpoint struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &checkpoint) != nil {
		return "", ""
	}
	for _, signature := range capturedCheckpoints {
		if checkpoint.ID == signature.id {
			return signature.id, signature.activity
		}
	}
	return "", ""
}

type copyProgress struct {
	Progress *float64 `json:"progress"`
	Host     struct {
		Hostname string `json:"hostname"`
	} `json:"host"`
}

func readCopyProgress(raw json.RawMessage) (*float64, string, error) {
	if len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' {
		return nil, "", nil
	}
	var payload struct {
		copyProgress
		Notice *copyProgress `json:"NoticeCopyProgress"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, "", ErrInvalidResponse
	}
	record := payload.copyProgress
	if payload.Notice != nil {
		if record.Progress != nil {
			return nil, "", ErrInvalidResponse
		}
		record = *payload.Notice
	}
	if record.Progress == nil {
		return nil, "", nil
	}
	value := *record.Progress
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 100 {
		return nil, "", ErrInvalidResponse
	}
	subject := record.Host.Hostname
	if subject != "" && !safeMigrationText(subject, 255) {
		return nil, "", ErrInvalidResponse
	}
	return record.Progress, subject, nil
}

func mergeMigrationLog(body []byte, jobID uint64, source string, observation models.MigrationObservation) (models.MigrationObservation, error) {
	var envelope struct {
		MessageID string `json:"msgid"`
		Payload   struct {
			Events []migrationLogEvent `json:"uilog"`
		} `json:"payload"`
	}
	if json.Unmarshal(body, &envelope) != nil || envelope.MessageID != "RSP_LOG_REPORT" || len(envelope.Payload.Events) > 10000 {
		return observation, ErrInvalidResponse
	}
	events := envelope.Payload.Events
	sort.SliceStable(events, func(i, j int) bool { return events[i].Sequence < events[j].Sequence })
	lastTerminal := models.MigrationUnknown
	terminalMessage := ""
	hasInfo := false
	var previous *migrationLogEvent
	for index := range events {
		event := &events[index]
		if event.Header.JobID != jobID {
			continue
		}
		if event.Sequence <= 0 {
			return observation, ErrInvalidResponse
		}
		if previous != nil && previous.Sequence == event.Sequence {
			if previous.Header != event.Header || previous.Timestamp != event.Timestamp || !bytes.Equal(previous.Payload, event.Payload) {
				return observation, ErrInvalidResponse
			}
			continue
		}
		previous = event
		if event.Header.Status == "STATUS_INFO" {
			hasInfo = true
		}
		stamp := logEventTime(event.Timestamp)
		switch event.Header.MessageID {
		case "RSP_SYNC_CHECKPOINT":
			id, activity := checkpointActivity(event.Payload, source)
			if message := readableLogMessage(event.Payload); message != "" {
				activity = message
			}
			if activity == "" {
				observation.CheckpointNotice = "MMM reported an unrecognized checkpoint; last recognized activity is retained"
			} else {
				observation.Activity = activity
				observation.Checkpoint = id
				observation.ActivityAt = stamp
				observation.CheckpointNotice = ""
			}
		case "NTC_COPY_PROGRESS":
			value, subject, err := readCopyProgress(event.Payload)
			if err != nil {
				return observation, err
			}
			observation.Activity = "Transferring data"
			observation.ActivityAt = stamp
			if value != nil {
				observation.TransferProgressPercent = value
				observation.TransferProgressAt = stamp
				observation.ProgressSubject = subject
			}
		}
		switch event.Header.Status {
		case "STATUS_ERROR":
			lastTerminal = models.MigrationFailed
			if message := readableEventMessage(*event); message != "" {
				terminalMessage = message
			}
		case "STATUS_OK":
			lastTerminal = models.MigrationSucceeded
			terminalMessage = ""
		}
	}
	if lastTerminal != models.MigrationUnknown {
		if (observation.Status == models.MigrationSucceeded || observation.Status == models.MigrationFailed) && observation.Status != lastTerminal {
			observation.Status = models.MigrationUnknown
			observation.Error = "MMM returned conflicting completion evidence; operator reconciliation is required"
			hasInfo = false
		} else {
			observation.Status = lastTerminal
			if lastTerminal == models.MigrationFailed {
				observation.Error = "MMM reported migration failure; inspect its job log for the cause"
				if terminalMessage != "" {
					observation.Error = terminalMessage
				}
			}
		}
	}
	if observation.Status == models.MigrationUnknown && hasInfo {
		observation.Status = models.MigrationRunning
	}
	return observation, nil
}
