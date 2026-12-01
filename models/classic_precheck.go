package models

import "time"

// ClassicServerReference identifies one resource in a cloud user's Classic account.
type ClassicServerReference struct {
	ServerType string `json:"server_type"`
	ServerID   int    `json:"server_id"`
}

// ClassicPrecheckTarget carries transient login input, never a persisted model.
type ClassicPrecheckTarget struct {
	ClassicServerReference
	ExpectedAddress string `json:"expected_address"`
	OS              string `json:"os"`
	Username        string `json:"username"`
	Password        string `json:"password"`
	Port            int    `json:"port,omitempty"`
	WinRMTransport  string `json:"winrm_transport,omitempty"`
	ConnectionOnly  bool   `json:"connection_only,omitempty"`
}

// RunClassicPrechecks contains no caller-controlled network destination or command.
type RunClassicPrechecks struct {
	InventoryPageID          string                  `json:"inventory_page_id"`
	CloudUserID              string                  `json:"cloud_user_id"`
	Targets                  []ClassicPrecheckTarget `json:"targets"`
	SkipIdentityVerification bool                    `json:"skip_identity_verification"`
	AllowInsecureWinRMHTTP   bool                    `json:"allow_insecure_winrm_http"`
}

// ClassicPrecheckResult contains only sanitized connection evidence.
type ClassicPrecheckResult struct {
	ClassicServerReference
	Address          string              `json:"address"`
	Protocol         string              `json:"protocol"`
	Port             int                 `json:"port"`
	Status           string              `json:"status"`
	CheckedAt        time.Time           `json:"checked_at"`
	DurationMS       int64               `json:"duration_ms"`
	Code             string              `json:"code"`
	Message          string              `json:"message"`
	IdentityVerified bool                `json:"identity_verified"`
	SSHKeySetup      *ClassicSSHKeySetup `json:"ssh_key_setup,omitempty"`
}

type ClassicPrecheckResponse struct {
	RunID       string                  `json:"run_id"`
	StartedAt   time.Time               `json:"started_at"`
	CompletedAt time.Time               `json:"completed_at"`
	Items       []ClassicPrecheckResult `json:"items"`
}

// SavedClassicPrecheckResult contains historical evidence, never login credentials.
type SavedClassicPrecheckResult struct {
	RunID string `json:"run_id,omitempty"`
	ClassicPrecheckResult
	ServerName            string `json:"server_name"`
	MatchesCurrentAddress bool   `json:"matches_current_address"`
}

// SavedClassicPrecheckRun is an immutable completed batch; its page may have been replaced.
type SavedClassicPrecheckRun struct {
	RunID            string                       `json:"run_id"`
	CloudUserID      string                       `json:"cloud_user_id"`
	InventoryPageID  string                       `json:"inventory_page_id"`
	StartedAt        time.Time                    `json:"started_at"`
	CompletedAt      time.Time                    `json:"completed_at"`
	IdentityBypassed bool                         `json:"identity_bypassed"`
	OutdatedTargets  bool                         `json:"outdated_targets"`
	Items            []SavedClassicPrecheckResult `json:"items"`
}

// SavedClassicPrechecks contains the last cloud-user batch and last results for the requested page.
type SavedClassicPrechecks struct {
	LatestRun *SavedClassicPrecheckRun     `json:"latest_run"`
	Items     []SavedClassicPrecheckResult `json:"items"`
}

// ClassicSSHKeySetup records only Stage 2 evidence, never private keys or credentials.
type ClassicSSHKeySetup struct {
	Status            string    `json:"status"`
	Code              string    `json:"code"`
	Fingerprint       *string   `json:"fingerprint"`
	InstallationState string    `json:"installation_state"`
	IdentityVerified  bool      `json:"identity_verified"`
	LoginVerified     bool      `json:"login_verified"`
	CheckedAt         time.Time `json:"checked_at"`
	DurationMS        int64     `json:"duration_ms"`
}
