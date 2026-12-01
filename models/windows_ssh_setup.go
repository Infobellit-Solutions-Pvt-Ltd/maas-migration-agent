package models

import "time"

// WindowsSSHSetupInput is transient administrator input for one saved source.
type WindowsSSHSetupInput struct {
	ClassicServerReference
	CloudUserID              string `json:"cloud_user_id"`
	InventoryPageID          string `json:"inventory_page_id"`
	ExpectedAddress          string `json:"expected_address"`
	Username                 string `json:"username"`
	Password                 string `json:"password"`
	WinRMPort                int    `json:"winrm_port"`
	SSHPort                  int    `json:"ssh_port"`
	SkipIdentityVerification bool   `json:"skip_identity_verification"`
	Acknowledged             bool   `json:"installation_acknowledged"`
	InstallerSHA256          string `json:"installer_sha256"`
	Fingerprint              string `json:"fingerprint"`
}

func (WindowsSSHSetupInput) String() string   { return "Windows SSH setup input [redacted]" }
func (WindowsSSHSetupInput) GoString() string { return "Windows SSH setup input [redacted]" }

// WindowsSSHConfiguration contains public approval metadata only.
type WindowsSSHConfiguration struct {
	Configured      bool   `json:"configured"`
	InstallerSHA256 string `json:"installer_sha256,omitempty"`
	Fingerprint     string `json:"fingerprint,omitempty"`
}

// WindowsSSHSetup records deployment evidence without administrator identity or credentials.
type WindowsSSHSetup struct {
	ClassicServerReference
	ID                    string    `json:"id"`
	CloudUserID           string    `json:"cloud_user_id"`
	InventoryPageID       string    `json:"inventory_page_id"`
	Address               string    `json:"address"`
	WinRMPort             int       `json:"winrm_port"`
	SSHPort               int       `json:"ssh_port"`
	Status                string    `json:"status"`
	Code                  string    `json:"code"`
	InstallerSHA256       string    `json:"installer_sha256"`
	Fingerprint           string    `json:"fingerprint"`
	InstallerExitCode     *int      `json:"installer_exit_code"`
	RebootRequired        bool      `json:"reboot_required"`
	InstallationState     string    `json:"installation_state"`
	IdentityVerified      bool      `json:"identity_verified"`
	LoginVerified         bool      `json:"login_verified"`
	StartedAt             time.Time `json:"started_at"`
	CompletedAt           time.Time `json:"completed_at"`
	MatchesCurrentAddress bool      `json:"matches_current_address"`
}

type WindowsSSHSetups struct {
	Configuration WindowsSSHConfiguration `json:"configuration"`
	Items         []WindowsSSHSetup       `json:"items"`
}
