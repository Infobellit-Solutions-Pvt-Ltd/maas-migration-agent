// Package starwind wraps the validated VMware-to-Hyper-V StarWind V2V
// controller (starwind-v2v-migrate.sh) behind a non-interactive Tool Gateway engine.
package starwind

import (
	"errors"
	"os"
	"strings"
)

// SecretHandles holds secret handle names only (never raw secret values).
type SecretHandles struct {
	VCenter string `json:"vcenter,omitempty"`
	HyperV  string `json:"hyperv,omitempty"`
	Guest   string `json:"guest,omitempty"`
}

// ResolvedSecrets stays strictly inside the integration layer.
type ResolvedSecrets struct {
	VCenterHost string
	VCenterUser string
	VCenterPass string
	HyperVHost  string
	HyperVUser  string
	HyperVPass  string
	GuestUser   string
	GuestPass   string
}

// ValidateHandles ensures handles use secret:// refs and contain no raw secrets.
func ValidateHandles(h SecretHandles) error {
	for _, pair := range [][2]string{
		{"vcenter", h.VCenter},
		{"hyperv", h.HyperV},
		{"guest", h.Guest},
	} {
		v := strings.TrimSpace(pair[1])
		if v == "" {
			continue
		}
		if !strings.HasPrefix(v, "secret://") {
			return errors.New("secret handle must use secret:// prefix: " + pair[0])
		}
		if strings.ContainsAny(v, " \t\r\n") {
			return errors.New("invalid secret handle: " + pair[0])
		}
	}
	return nil
}

// HasLiveCredentials reports whether vCenter and Hyper-V credentials are present in the runtime secret boundary.
func HasLiveCredentials() bool {
	return strings.TrimSpace(os.Getenv("MAAS_VCENTER_HOST")) != "" &&
		strings.TrimSpace(os.Getenv("MAAS_VCENTER_PASSWORD")) != "" &&
		strings.TrimSpace(os.Getenv("MAAS_HYPERV_HOST")) != "" &&
		strings.TrimSpace(os.Getenv("MAAS_HYPERV_PASSWORD")) != ""
}

// ResolveSecrets reads credentials from the runtime secret boundary for live execution.
// It fails closed if required live credentials are missing.
func ResolveSecrets(h SecretHandles) (ResolvedSecrets, error) {
	if err := ValidateHandles(h); err != nil {
		return ResolvedSecrets{}, err
	}
	s := ResolvedSecrets{
		VCenterHost: strings.TrimSpace(os.Getenv("MAAS_VCENTER_HOST")),
		VCenterUser: strings.TrimSpace(os.Getenv("MAAS_VCENTER_USER")),
		VCenterPass: os.Getenv("MAAS_VCENTER_PASSWORD"),
		HyperVHost:  strings.TrimSpace(os.Getenv("MAAS_HYPERV_HOST")),
		HyperVUser:  strings.TrimSpace(os.Getenv("MAAS_HYPERV_USER")),
		HyperVPass:  os.Getenv("MAAS_HYPERV_PASSWORD"),
		GuestUser:   strings.TrimSpace(os.Getenv("MAAS_HYPERV_GUEST_USER")),
		GuestPass:   os.Getenv("MAAS_HYPERV_GUEST_PASSWORD"),
	}
	if s.VCenterHost == "" || s.VCenterPass == "" || s.HyperVHost == "" || s.HyperVPass == "" {
		return ResolvedSecrets{}, errors.New("live_mode_unavailable: vCenter and Hyper-V credentials are required")
	}
	return s, nil
}
