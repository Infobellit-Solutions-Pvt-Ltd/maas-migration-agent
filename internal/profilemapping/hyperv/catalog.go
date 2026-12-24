// Package hyperv assesses VMware VMs for Hyper-V and maps each VM to a
// deterministic Hyper-V guest configuration profile.
package hyperv

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping/catalogs"
)

var catalogFS = catalogs.HyperV

const (
	PolicyVersion = "vmware-to-hyperv-v1"

	IntentPreserveFirmware = "preserve_firmware"
	IntentConvertToGen2    = "convert_to_gen2"

	CheckPASS = "PASS"
	CheckWARN = "WARN"
	CheckFAIL = "FAIL"

	Ready             = "READY"
	ReadyWithWarnings = "READY_WITH_WARNINGS"
	NotReady          = "NOT_READY"

	SeverityBlocker = "blocker"
	SeverityWarning = "warning"
)

var (
	ErrCatalog      = errors.New("hyper-v catalog unavailable")
	ErrInvalidInput = errors.New("invalid hyper-v mapping input")
)

type profileMeta struct {
	SchemaVersion  string `yaml:"schema_version"`
	CatalogVersion string `yaml:"catalog_version"`
}

type Limits struct {
	MaxVCPU           int     `yaml:"max_vcpu" json:"max_vcpu"`
	MaxMemoryGB       int     `yaml:"max_memory_gb" json:"max_memory_gb"`
	MaxVHDXGB         float64 `yaml:"max_vhdx_gb" json:"max_vhdx_gb"`
	MaxGen1BootGB     float64 `yaml:"max_gen1_boot_gb" json:"max_gen1_boot_gb"`
	MaxGen1IDEDisks   int     `yaml:"max_gen1_ide_disks" json:"max_gen1_ide_disks"`
	MaxSCSIDisks      int     `yaml:"max_scsi_disks" json:"max_scsi_disks"`
	MaxNICs           int     `yaml:"max_nics" json:"max_nics"`
	MaxGen1LegacyNICs int     `yaml:"max_gen1_legacy_nics" json:"max_gen1_legacy_nics"`
}

type Profile struct {
	ID                  string `yaml:"id" json:"id"`
	Generation          int    `yaml:"generation" json:"generation"`
	Firmware            string `yaml:"firmware" json:"firmware"`
	GuestFamily         string `yaml:"guest_family" json:"guest_family"`
	BootController      string `yaml:"boot_controller" json:"boot_controller"`
	DataController      string `yaml:"data_controller" json:"data_controller"`
	DiskFormat          string `yaml:"disk_format" json:"disk_format"`
	NICAdapter          string `yaml:"nic_adapter" json:"nic_adapter"`
	SecureBootSupported bool   `yaml:"secure_boot_supported" json:"secure_boot_supported"`
	SecureBootTemplate  string `yaml:"secure_boot_template" json:"secure_boot_template,omitempty"`
	Description         string `yaml:"description" json:"description,omitempty"`
}

type profileFile struct {
	Metadata        profileMeta       `yaml:"metadata"`
	Limits          Limits            `yaml:"limits"`
	Profiles        []Profile         `yaml:"profiles"`
	DiskControllers map[string]string `yaml:"disk_controllers"`
	NICAdapters     map[string]string `yaml:"nic_adapters"`
	MigrationMethod string            `yaml:"migration_method"`
}

type Guest struct {
	ID                 string   `yaml:"id" json:"id"`
	Family             string   `yaml:"family" json:"family"`
	Match              []string `yaml:"match" json:"match"`
	Support            string   `yaml:"support" json:"support"`
	Generations        []int    `yaml:"generations" json:"generations"`
	Integration        string   `yaml:"integration" json:"integration"`
	EOL                bool     `yaml:"eol" json:"eol"`
	SecureBootTemplate string   `yaml:"secure_boot_template" json:"secure_boot_template,omitempty"`
}

type guestFile struct {
	Metadata profileMeta `yaml:"metadata"`
	Guests   []Guest     `yaml:"guests"`
}

type readinessFile struct {
	Version           string            `yaml:"version"`
	Weights           map[string]int    `yaml:"weights"`
	Scores            map[string]int    `yaml:"scores"`
	SupportedFirmware []string          `yaml:"supported_firmware"`
	Checks            map[string]string `yaml:"checks"`
}

// Catalog is the loaded Hyper-V compatibility catalog.
type Catalog struct {
	ProfileVersion  string            `json:"profile_version"`
	GuestVersion    string            `json:"guest_version"`
	RulesVersion    string            `json:"rules_version"`
	CatalogHash     string            `json:"catalog_hash"`
	RulesHash       string            `json:"rules_hash"`
	Limits          Limits            `json:"limits"`
	Profiles        []Profile         `json:"profiles"`
	Guests          []Guest           `json:"guests"`
	DiskControllers map[string]string `json:"disk_controllers"`
	NICAdapters     map[string]string `json:"nic_adapters"`
	MigrationMethod string            `json:"migration_method"`
	Weights         map[string]int    `json:"weights"`
	Scores          map[string]int    `json:"scores"`
	Checks          map[string]string `json:"checks"`
}

var (
	loadOnce sync.Once
	loaded   Catalog
	loadErr  error
)

func sha(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Load returns the embedded Hyper-V catalog.
func Load() (Catalog, error) {
	loadOnce.Do(func() {
		profilesRaw, err1 := catalogFS.ReadFile("hyperv/hyperv-profiles-v1.yml")
		guestRaw, err2 := catalogFS.ReadFile("hyperv/hyperv-guest-os-v1.yml")
		rulesRaw, err3 := catalogFS.ReadFile("hyperv/hyperv-readiness-v1.yml")
		if err1 != nil || err2 != nil || err3 != nil {
			loadErr = ErrCatalog
			return
		}
		var pf profileFile
		var gf guestFile
		var rf readinessFile
		if yaml.Unmarshal(profilesRaw, &pf) != nil || yaml.Unmarshal(guestRaw, &gf) != nil || yaml.Unmarshal(rulesRaw, &rf) != nil {
			loadErr = ErrCatalog
			return
		}
		if pf.Metadata.CatalogVersion == "" || gf.Metadata.CatalogVersion == "" || rf.Version == "" || len(pf.Profiles) == 0 || len(gf.Guests) == 0 {
			loadErr = fmt.Errorf("%w: incomplete catalog", ErrCatalog)
			return
		}
		loaded = Catalog{
			ProfileVersion: pf.Metadata.CatalogVersion, GuestVersion: gf.Metadata.CatalogVersion, RulesVersion: rf.Version,
			CatalogHash: sha(profilesRaw, guestRaw), RulesHash: sha(rulesRaw),
			Limits: pf.Limits, Profiles: pf.Profiles, Guests: gf.Guests,
			DiskControllers: pf.DiskControllers, NICAdapters: pf.NICAdapters, MigrationMethod: pf.MigrationMethod,
			Weights: rf.Weights, Scores: rf.Scores, Checks: rf.Checks,
		}
	})
	return loaded, loadErr
}

func (c Catalog) profile(generation int, family string) (Profile, bool) {
	for _, p := range c.Profiles {
		if p.Generation == generation && p.GuestFamily == family {
			return p, true
		}
	}
	return Profile{}, false
}

func (c Catalog) guest(osName string) (Guest, bool) {
	name := strings.ToLower(strings.TrimSpace(osName))
	if name == "" {
		return Guest{}, false
	}
	for _, g := range c.Guests {
		for _, m := range g.Match {
			if strings.Contains(name, strings.ToLower(m)) {
				return g, true
			}
		}
	}
	return Guest{}, false
}

func (g Guest) supports(generation int) bool {
	for _, n := range g.Generations {
		if n == generation {
			return true
		}
	}
	return false
}

func (c Catalog) status(code string) string {
	if s, ok := c.Checks[code]; ok && s != "" {
		return s
	}
	return CheckWARN
}
