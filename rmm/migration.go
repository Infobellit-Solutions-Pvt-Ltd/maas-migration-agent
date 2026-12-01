package rmm

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/abdul-manaf-2/maas-lite/models"
)

var migrationName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// HostMetadata contains only fields required to identify a registered MMM host.
type HostMetadata struct {
	Name    string   `json:"name"`
	Address string   `json:"address"`
	OS      string   `json:"os"`
	State   string   `json:"state"`
	SSHPort int      `json:"ssh_port"`
	Waves   []string `json:"-"`
}

type DirectSyncRequest struct {
	Source        string
	SourceName    string
	Username      string
	Port          int
	TargetName    string
	TargetAddress string
	CloudName     string
	Region        string
	VPC           string
	SecurityGroup string
	JobName       string
}

type directSyncCommand struct {
	Command  string            `json:"cmd"`
	Name     string            `json:"name"`
	Args     map[string]string `json:"args"`
	Switches []string          `json:"switch,omitempty"`
}

// BuildDirectSyncCommand returns credential-free command evidence for storage.
func BuildDirectSyncCommand(input DirectSyncRequest) (json.RawMessage, error) {
	if input.Source == "" || !migrationName.MatchString(input.SourceName) || !migrationName.MatchString(input.TargetName) || !migrationName.MatchString(input.JobName) || strings.TrimSpace(input.Username) == "" || input.Port < 1 || input.Port > 65535 {
		return nil, ErrInvalidRequest
	}
	request := directSyncCommand{Command: "host sync", Name: input.Source, Args: map[string]string{"--os": "linux", "--ssh-port": strconv.Itoa(input.Port), "--user": input.Username, "--friendlyname": input.SourceName, "--target-friendlyname": input.TargetName, "--jobname": input.JobName}}
	if input.CloudName != "" {
		if input.Region == "" || input.VPC == "" {
			return nil, ErrInvalidRequest
		}
		request.Switches = []string{"--autoprovision"}
		request.Args["--clouduser"] = input.CloudName
		request.Args["--datacenter"] = input.Region
		request.Args["--vpc-name"] = input.VPC
		request.Args["--permit-resources-creation"] = "no"
		if input.SecurityGroup != "" {
			request.Args["--security-group"] = input.SecurityGroup
		}
	} else {
		if input.TargetAddress == "" {
			return nil, ErrInvalidRequest
		}
		request.Args["--target"] = input.TargetAddress
	}
	return json.Marshal(request)
}

type Submission struct {
	JobID      uint64
	HTTPStatus int
	Accepted   bool
	Rejected   bool
}

// SubmitDirectSync authenticates before the single non-replayed mutating request.
func (c *Client) SubmitDirectSync(ctx context.Context, input DirectSyncRequest) (Submission, error) {
	request, err := BuildDirectSyncCommand(input)
	if err != nil {
		return Submission{Rejected: true}, err
	}
	token, err := c.sessionToken(ctx)
	if err != nil {
		return Submission{Rejected: true}, err
	} // No sync request has been sent.
	var command directSyncCommand
	if json.Unmarshal(request, &command) != nil {
		return Submission{Rejected: true}, ErrInvalidRequest
	}
	body, status, err := c.postJSON(ctx, command, token, maxResponseBytes, normalizeObject)
	result := Submission{HTTPStatus: status}
	if status == http.StatusUnauthorized {
		c.invalidateToken(token)
	}
	if err != nil {
		result.Rejected = status == 400 || status == 401 || status == 403 || status == 422
		return result, err
	}
	var response struct {
		MessageID string `json:"msgid"`
		JobID     uint64 `json:"jobid"`
		Header    struct {
			MessageID string `json:"msgid"`
			JobID     uint64 `json:"jobid"`
		} `json:"msghdr"`
	}
	if json.Unmarshal(body, &response) != nil {
		return result, ErrInvalidResponse
	}
	if response.MessageID == "RSP_CMD_ACCEPTED" && response.JobID > 0 && response.Header.MessageID == "RSP_CMD_ACCEPTED" && response.Header.JobID > 0 && response.JobID != response.Header.JobID {
		return result, ErrInvalidResponse
	}
	if response.MessageID == "RSP_CMD_ACCEPTED" && response.JobID > 0 {
		result.Accepted = true
		result.JobID = response.JobID
	}
	if response.Header.MessageID == "RSP_CMD_ACCEPTED" && response.Header.JobID > 0 {
		result.Accepted = true
		result.JobID = response.Header.JobID
	}
	if !result.Accepted {
		return result, ErrInvalidResponse
	}
	return result, nil
}

func (c *Client) migrationLookup(ctx context.Context, input any) ([]byte, error) {
	for attempt := 0; attempt < 2; attempt++ {
		token, err := c.sessionToken(ctx)
		if err != nil {
			return nil, err
		}
		body, status, err := c.postJSON(ctx, input, token, maxLookupResponseBytes, normalizeObject)
		if status == 401 {
			c.invalidateToken(token)
			if attempt == 0 {
				continue
			}
		}
		return body, err
	}
	return nil, ErrAuthentication
}

// ShowHost reads the captured host-show contract without credentials or disk inventory.
func (c *Client) ShowHost(ctx context.Context, name string) (HostMetadata, error) {
	if !migrationName.MatchString(name) {
		return HostMetadata{}, ErrInvalidRequest
	}
	body, err := c.migrationLookup(ctx, struct {
		Command string `json:"cmd"`
		Name    string `json:"name"`
	}{"host show", name})
	if err != nil {
		return HostMetadata{}, err
	}
	return parseHostMetadata(body, name)
}
func parseHostMetadata(body []byte, name string) (HostMetadata, error) {
	var e struct {
		MessageID string `json:"msgid"`
		Payload   struct {
			Host struct {
				Name    string   `json:"friendlyname"`
				Address string   `json:"original_ip"`
				OS      string   `json:"os_type"`
				State   string   `json:"state"`
				Port    int      `json:"ssh_port"`
				Waves   []string `json:"wave"`
			} `json:"flex_info"`
		} `json:"payload"`
	}
	if json.Unmarshal(body, &e) != nil || e.MessageID != "RSP_HOST_INFO" || e.Payload.Host.Name != name || e.Payload.Host.Address == "" {
		return HostMetadata{}, ErrInvalidResponse
	}
	h := e.Payload.Host
	return HostMetadata{Name: h.Name, Address: h.Address, OS: h.OS, State: h.State, SSHPort: h.Port, Waves: h.Waves}, nil
}

type wavePhase struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Status  string `json:"status"`
	Started int64  `json:"started"`
	Ended   int64  `json:"ended"`
}

// ParseWaveMigration accepts only exact job matches; command-envelope IDs are ignored.
func ParseWaveMigration(body []byte, jobID uint64) (models.MigrationObservation, bool, error) {
	out := models.MigrationObservation{Status: models.MigrationUnknown, Phases: []models.MigrationPhase{}}
	var e struct {
		MessageID string `json:"msgid"`
		Payload   struct {
			Items []struct {
				JobID       uint64      `json:"jobid"`
				Status      string      `json:"status"`
				Phases      []wavePhase `json:"phase_record"`
				Checkpoints []struct {
					Checkpoint struct {
						ID string `json:"id"`
					} `json:"checkpoint"`
				} `json:"checkpoint_record"`
			} `json:"item"`
		} `json:"payload"`
	}
	if json.Unmarshal(body, &e) != nil || e.MessageID != "RSP_SHOW_WAVE_DETAIL" {
		return out, false, ErrInvalidResponse
	}
	found := false
	for _, item := range e.Payload.Items {
		if item.JobID != jobID {
			continue
		}
		if found {
			return out, false, ErrInvalidResponse
		}
		found = true
		if len(item.Phases) > 5000 || len(item.Checkpoints) > 5000 {
			return out, false, ErrInvalidResponse
		}
		if item.Status == "WAVE_ITEM_COMPLETE" {
			out.Status = models.MigrationSucceeded
		}
		for _, phase := range item.Phases {
			if !safeMigrationText(phase.ID, 128) || !safeMigrationText(phase.Subject, 255) || !safeMigrationText(phase.Status, 100) || phase.Started < 0 || phase.Ended < 0 || (phase.Ended > 0 && (phase.Started == 0 || phase.Ended < phase.Started)) {
				return out, false, ErrInvalidResponse
			}
			p := models.MigrationPhase{ID: phase.ID, Subject: phase.Subject, Status: phase.Status}
			if phase.Started > 0 {
				stamp := time.Unix(phase.Started, 0).UTC()
				p.StartedAt = &stamp
			}
			if phase.Ended > 0 {
				stamp := time.Unix(phase.Ended, 0).UTC()
				p.EndedAt = &stamp
				seconds := phase.Ended - phase.Started
				p.DurationSeconds = &seconds
			}
			out.Phases = append(out.Phases, p)
		}
		if len(item.Checkpoints) > 0 {
			id := item.Checkpoints[len(item.Checkpoints)-1].Checkpoint.ID
			if safeMigrationText(id, 255) {
				out.Checkpoint = id
			}
		}
	}
	return out, found, nil
}
func safeMigrationText(s string, max int) bool {
	return s != "" && len(s) <= max && !strings.ContainsAny(s, "\x00\r\n")
}

// ObserveMigration reads existing metadata only. No wave is created or modified.
func (c *Client) ObserveMigration(ctx context.Context, sourceName string, jobID uint64) (models.MigrationObservation, error) {
	observation := models.MigrationObservation{Status: models.MigrationUnknown, Phases: []models.MigrationPhase{}}
	host, err := c.ShowHost(ctx, sourceName)
	if err != nil {
		return observation, err
	}
	// Membership is data, not authorization for mutations. All calls remain read-only.
	for i, wave := range host.Waves {
		if i >= 20 {
			break
		}
		if !migrationName.MatchString(wave) {
			continue
		}
		body, err := c.migrationLookup(ctx, struct {
			Command string   `json:"cmd"`
			Name    string   `json:"name"`
			Switch  []string `json:"switch"`
		}{"wave show", wave, []string{"--verbose"}})
		if err != nil {
			return observation, err
		}
		parsed, found, err := ParseWaveMigration(body, jobID)
		if err != nil {
			return observation, err
		}
		if found {
			observation = parsed
			break
		}
	}
	// Fetch log events for this job only; never use the lookup envelope's jobid.
	log, err := c.FetchJobLog(ctx, jobID)
	if err != nil {
		if len(observation.Phases) > 0 {
			now := time.Now().UTC()
			observation.ObservedAt = &now
			observation.Error = "Some MMM log details are unavailable"
			return observation, nil
		}
		return observation, err
	}
	safeBody, err := log.RedactedBody()
	if err != nil {
		return observation, err
	}
	observation, err = mergeMigrationLog(safeBody, jobID, sourceName, observation)
	if err != nil {
		return observation, err
	}

	now := time.Now().UTC()
	observation.ObservedAt = &now
	return observation, nil
}

// IsMigrationName validates names used in structured MMM commands.
func IsMigrationName(name string) bool { return migrationName.MatchString(name) }
