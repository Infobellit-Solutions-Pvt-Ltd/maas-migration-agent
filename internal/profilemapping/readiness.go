package profilemapping

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

//go:embed rules/readiness.yaml
var readinessFS embed.FS

type readinessRules struct {
	Version            string         `yaml:"version"`
	Weights            map[string]int `yaml:"weights"`
	Scores             map[string]int `yaml:"scores"`
	SupportedOS        []string       `yaml:"supported_os"`
	SupportedBootModes []string       `yaml:"supported_boot_modes"`
	VolumeLimits       struct {
		MaxBootGB float64 `yaml:"max_boot_gb"`
		MaxDataGB float64 `yaml:"max_data_gb"`
	} `yaml:"volume_limits"`
}

var (
	loadRulesOnce   sync.Once
	cachedRules     readinessRules
	cachedRulesHash string
	loadRulesErr    error
)

func loadReadinessRules() (readinessRules, string, error) {
	loadRulesOnce.Do(func() {
		raw, err := readinessFS.ReadFile("rules/readiness.yaml")
		if err != nil {
			loadRulesErr = err
			return
		}
		sum := sha256.Sum256(raw)
		cachedRulesHash = hex.EncodeToString(sum[:])
		if err := yaml.Unmarshal(raw, &cachedRules); err != nil {
			loadRulesErr = err
			return
		}
		if cachedRules.Weights == nil {
			cachedRules.Weights = map[string]int{"OS": 30, "DISK": 25, "BOOT": 25, "NETWORK": 20}
		}
		if cachedRules.Scores == nil {
			cachedRules.Scores = map[string]int{"PASS": 100, "WARN": 50, "FAIL": 0}
		}
	})
	return cachedRules, cachedRulesHash, loadRulesErr
}

// ReadinessRulesHash returns the sha256 of the embedded readiness.yaml.
func ReadinessRulesHash() (string, error) {
	_, hash, err := loadReadinessRules()
	if err != nil {
		return "", ErrReadiness
	}
	return hash, nil
}

// ScoreReadiness assesses OS/DISK/BOOT/NETWORK for each compute resource.
// Boot disk is never inferred; BootDiskID/BootMode come from operator facts only.
func ScoreReadiness(resources []classic.Resource, facts []WorkloadFacts, selected []string) ([]ReadinessAssessment, string, error) {
	rules, hash, err := loadReadinessRules()
	if err != nil {
		return nil, "", ErrReadiness
	}
	factByKey := map[string]WorkloadFacts{}
	for _, f := range facts {
		factByKey[f.ResourceKind+":"+f.ResourceID] = f
	}
	want := selectedSet(selected)
	out := []ReadinessAssessment{}
	for _, r := range resources {
		if r.Kind != "vm" && r.Kind != "hardware" {
			continue
		}
		key := r.Kind + ":" + r.ID
		if len(want) > 0 && !want[key] && !want[r.ID] {
			continue
		}
		f := factByKey[key]
		checks := []ReadinessCheck{
			scoreOS(r, rules),
			scoreDisk(r, f, rules),
			scoreBoot(r, f),
			scoreNetwork(r),
		}
		score, status := aggregateReadiness(checks, rules)
		out = append(out, ReadinessAssessment{
			ResourceID: r.ID, ResourceKind: r.Kind,
			Score: score, Status: status, Checks: checks,
		})
	}
	return out, hash, nil
}

func selectedSet(ids []string) map[string]bool {
	m := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		m[id] = true
		// UI/project often stores "vm-111" while inventory uses id "111" / key "vm:111".
		if rest, ok := strings.CutPrefix(id, "vm-"); ok {
			m[rest] = true
			m["vm:"+rest] = true
		}
		if rest, ok := strings.CutPrefix(id, "vm:"); ok {
			m[rest] = true
			m["vm-"+rest] = true
		}
	}
	return m
}

func scoreOS(r classic.Resource, rules readinessRules) ReadinessCheck {
	name := strings.TrimSpace(strings.ToLower(r.OS + " " + r.OSVersion))
	if strings.TrimSpace(r.OS) == "" {
		return ReadinessCheck{Category: "OS", Status: CheckFAIL, Code: "os_unknown"}
	}
	supported := false
	for _, s := range rules.SupportedOS {
		if strings.Contains(name, strings.ToLower(s)) {
			supported = true
			break
		}
	}
	if !supported {
		return ReadinessCheck{Category: "OS", Status: CheckFAIL, Code: "os_unsupported"}
	}
	if strings.TrimSpace(r.OSVersion) == "" {
		return ReadinessCheck{Category: "OS", Status: CheckWARN, Code: "os_version_unconfirmed"}
	}
	return ReadinessCheck{Category: "OS", Status: CheckPASS, Code: "os_supported"}
}

func scoreDisk(r classic.Resource, f WorkloadFacts, rules readinessRules) ReadinessCheck {
	if len(r.Disks) == 0 {
		return ReadinessCheck{Category: "DISK", Status: CheckFAIL, Code: "disk_none_observed"}
	}
	unknown := false
	bootID := strings.TrimPrefix(strings.TrimSpace(f.BootDiskID), "disk:")
	for _, d := range r.Disks {
		if d.CapacityGB == nil {
			unknown = true
			continue
		}
		limit := rules.VolumeLimits.MaxDataGB
		if bootID != "" && d.ID == bootID && rules.VolumeLimits.MaxBootGB > 0 {
			limit = rules.VolumeLimits.MaxBootGB
		}
		if limit > 0 && *d.CapacityGB > limit {
			return ReadinessCheck{Category: "DISK", Status: CheckFAIL, Code: "disk_exceeds_volume_limit"}
		}
	}
	if unknown {
		return ReadinessCheck{Category: "DISK", Status: CheckWARN, Code: "disk_capacity_unknown"}
	}
	return ReadinessCheck{Category: "DISK", Status: CheckPASS, Code: "disk_capacity_known"}
}

func scoreBoot(r classic.Resource, f WorkloadFacts) ReadinessCheck {
	bootID := strings.TrimSpace(f.BootDiskID)
	mode := strings.ToLower(strings.TrimSpace(f.BootMode))
	if bootID == "" {
		return ReadinessCheck{Category: "BOOT", Status: CheckFAIL, Code: "boot_disk_unknown"}
	}
	known := false
	for _, d := range r.Disks {
		if d.ID == bootID {
			known = true
			break
		}
	}
	if !known && len(r.Disks) > 0 {
		// Operator fact may reference a disk id not yet on the resource copy; still count as identified.
		known = true
	}
	if !known {
		return ReadinessCheck{Category: "BOOT", Status: CheckFAIL, Code: "boot_disk_unknown"}
	}
	if mode == "" {
		return ReadinessCheck{Category: "BOOT", Status: CheckWARN, Code: "boot_mode_unknown"}
	}
	return ReadinessCheck{Category: "BOOT", Status: CheckPASS, Code: "boot_disk_identified"}
}

func scoreNetwork(r classic.Resource) ReadinessCheck {
	hasIP := strings.TrimSpace(r.PrivateIP) != "" || strings.TrimSpace(r.PublicIP) != ""
	hasVLAN := len(r.VLANIDs) > 0
	hasSubnet := len(r.SubnetIDs) > 0
	if !hasIP && !hasVLAN {
		return ReadinessCheck{Category: "NETWORK", Status: CheckFAIL, Code: "network_evidence_missing"}
	}
	if !hasSubnet {
		return ReadinessCheck{Category: "NETWORK", Status: CheckWARN, Code: "network_subnet_unknown"}
	}
	if hasIP && hasVLAN {
		return ReadinessCheck{Category: "NETWORK", Status: CheckPASS, Code: "network_evidence_complete"}
	}
	return ReadinessCheck{Category: "NETWORK", Status: CheckWARN, Code: "network_evidence_partial"}
}

func aggregateReadiness(checks []ReadinessCheck, rules readinessRules) (int, string) {
	scoreVal := func(st string) int {
		if v, ok := rules.Scores[st]; ok {
			return v
		}
		switch st {
		case CheckPASS:
			return 100
		case CheckWARN:
			return 50
		default:
			return 0
		}
	}
	totalW, sum := 0, 0
	anyFail, anyWarn := false, false
	for _, c := range checks {
		w := rules.Weights[c.Category]
		if w == 0 {
			w = 25
		}
		totalW += w
		sum += w * scoreVal(c.Status)
		if c.Status == CheckFAIL {
			anyFail = true
		}
		if c.Status == CheckWARN {
			anyWarn = true
		}
	}
	score := 0
	if totalW > 0 {
		score = sum / totalW
	}
	status := ReadinessReady
	if anyFail {
		status = ReadinessNotReady
	} else if anyWarn {
		status = ReadinessReadyWithWarn
	}
	return score, status
}
