package models

import "time"

// StartMigration contains only resource references and nonsecret configuration.
type StartMigration struct {
	TargetCloudUserID string `json:"target_cloud_user_id,omitempty"`
	CloudUserID       string `json:"cloud_user_id"`
	InventoryPageID   string `json:"inventory_page_id"`
	PrecheckRunID     string `json:"precheck_run_id"`
	ClassicServerReference
	SourceUsername       string              `json:"source_username"`
	ExpectedAddress      string              `json:"expected_address"`
	SourcePort           int                 `json:"source_port"`
	TargetMode           MigrationTargetMode `json:"target_mode"`
	TargetName           string              `json:"target_name"`
	TargetRegion         string              `json:"region,omitempty"`
	VPC                  string              `json:"vpc,omitempty"`
	SecurityGroup        string              `json:"security_group,omitempty"`
	AcknowledgeOverwrite bool                `json:"acknowledge_overwrite"`
}

// MigrationPhase is an allowlisted remote phase occurrence, not an inferred step.
type MigrationPhase struct {
	ID              string     `json:"id"`
	Subject         string     `json:"subject"`
	Status          string     `json:"status"`
	StartedAt       *time.Time `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at"`
	DurationSeconds *int64     `json:"duration_seconds"`
}

type MigrationObservation struct {
	CLIProgress             *MigrationCLIProgress `json:"cli_progress,omitempty"`
	CheckpointNotice        string                `json:"checkpoint_notice,omitempty"`
	Activity                string                `json:"activity,omitempty"`
	ActivityAt              *time.Time            `json:"activity_at,omitempty"`
	TransferProgressPercent *float64              `json:"transfer_progress_percent,omitempty"`
	TransferProgressAt      *time.Time            `json:"transfer_progress_at,omitempty"`
	ProgressSubject         string                `json:"progress_subject,omitempty"`
	Status                  MigrationStatus       `json:"status"`
	Phases                  []MigrationPhase      `json:"phases"`
	Checkpoint              string                `json:"checkpoint,omitempty"`
	ObservedAt              *time.Time            `json:"observed_at"`
	Error                   string                `json:"error,omitempty"`
}

// MigrationCLIProgress is sanitized read-only evidence, never a completion decision.
type MigrationCLIProgress struct {
	Availability string                    `json:"availability"`
	Code         string                    `json:"code,omitempty"`
	ReadAt       *time.Time                `json:"read_at"`
	Activity     string                    `json:"activity,omitempty"`
	Stages       []MigrationLogStage       `json:"stages"`
	Volumes      []MigrationVolumeProgress `json:"volumes"`
}

// MigrationLogStage records a log occurrence. CLI output supplies no stage times.
type MigrationLogStage struct {
	Occurrence int    `json:"occurrence"`
	ID         string `json:"id"`
	Subject    string `json:"subject"`
	Status     string `json:"status"`
}

// MigrationVolumeProgress separates volume percentages from file percentages.
type MigrationVolumeProgress struct {
	Volume          string   `json:"volume"`
	Percent         *float64 `json:"percent"`
	LastFilePercent *float64 `json:"last_file_percent"`
	Synced          bool     `json:"synced"`
}

// MigrationDetail is the HTTP projection. It excludes lease and command internals.
type MigrationDetail struct {
	ID                       string               `json:"id"`
	CloudUserID              string               `json:"cloud_user_id"`
	SourceName               string               `json:"source_name"`
	SourceFriendlyName       string               `json:"source_friendly_name"`
	SourceAddress            string               `json:"source_address"`
	SourcePort               int                  `json:"source_port"`
	SourceUsername           string               `json:"source_username"`
	SourceFingerprint        string               `json:"source_fingerprint"`
	SourceIdentityVerified   bool                 `json:"source_identity_verified"`
	SkipIdentityVerification bool                 `json:"skip_identity_verification"`
	TargetMode               MigrationTargetMode  `json:"target_mode"`
	TargetName               string               `json:"target_name"`
	Region                   string               `json:"region"`
	VPC                      string               `json:"vpc"`
	SecurityGroup            string               `json:"security_group"`
	Status                   MigrationStatus      `json:"status"`
	JobID                    *string              `json:"job_id"`
	CreatedAt                time.Time            `json:"created_at"`
	StartedAt                *time.Time           `json:"started_at"`
	FinishedAt               *time.Time           `json:"finished_at"`
	Observation              MigrationObservation `json:"observation"`
	AttemptID                string               `json:"-"`
	RequestHash              string               `json:"-"`
	CloudName                string               `json:"cloud_user_name"`
	TargetAddress            string               `json:"target_address,omitempty"`
}

type MigrationSourceEvidence struct {
	IdentityVerified bool
	Name             string
	Address          string
	Port             int
	Fingerprint      string
	IdentityBypassed bool
}

type PrepareMigration struct {
	Input              StartMigration
	Source             MigrationSourceEvidence
	SourceFriendlyName string
	TargetAddress      string
	TargetPort         int
	Actor              string
	RequestKey         string
	RequestHash        string
	CloudName          string
}

type DashboardSummary struct {
	SavedServers int               `json:"saved_servers"`
	Migrations   int               `json:"migrations"`
	Queued       int               `json:"queued"`
	Running      int               `json:"running"`
	Completed    int               `json:"completed"`
	Failed       int               `json:"failed"`
	Unverified   int               `json:"unverified"`
	Recent       []MigrationDetail `json:"recent"`
}

// MigrationOutput contains bounded, redacted entries from one confirmed MMM job.
type MigrationOutput struct {
	JobID          uint64                 `json:"job_id"`
	FetchedAt      time.Time              `json:"fetched_at"`
	OmittedEntries int                    `json:"omitted_entries"`
	Items          []MigrationOutputEntry `json:"items"`
}

// MigrationOutputEntry deliberately excludes raw vendor payloads and commands.
type MigrationOutputEntry struct {
	Sequence   int64      `json:"sequence"`
	RecordedAt *time.Time `json:"recorded_at"`
	Code       string     `json:"code"`
	Level      string     `json:"level"`
	Message    string     `json:"message"`
	Encoded    bool       `json:"encoded"`
}
