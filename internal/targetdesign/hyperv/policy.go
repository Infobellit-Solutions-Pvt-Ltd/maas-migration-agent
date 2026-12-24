package hyperv

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"sync"

	"gopkg.in/yaml.v3"
)

const (
	PolicyVersion = "hyperv-target-design-v1"
	DefaultPolicy = "hyperv-cluster-sizing"

	StorageCSV         = "CSV"
	StorageS2D         = "S2D"
	StorageOther       = "OTHER"
	StorageUnspecified = "UNSPECIFIED"

	RoleManagement    = "management"
	RoleCluster       = "cluster"
	RoleLiveMigration = "live_migration"
	RoleVMWorkload    = "vm_workload"

	OptionBalanced = "hv_balanced"
	OptionHeadroom = "hv_headroom"

	SeverityBlocker = "blocker"
	SeverityWarning = "warning"
)

//go:embed policy/hyperv-sizing-v1.yml
var policyFS embed.FS

// Policy is the versioned Hyper-V sizing policy.
type Policy struct {
	PolicyID                        string  `yaml:"policy_id" json:"policy_id"`
	PolicyVersion                   string  `yaml:"policy_version" json:"policy_version"`
	CPUOversubscription             float64 `yaml:"cpu_oversubscription" json:"cpu_oversubscription"`
	CPUHeadroomPercent              int     `yaml:"cpu_headroom_percent" json:"cpu_headroom_percent"`
	MemoryHeadroomPercent           int     `yaml:"memory_headroom_percent" json:"memory_headroom_percent"`
	StorageHeadroomPercent          int     `yaml:"storage_headroom_percent" json:"storage_headroom_percent"`
	FailoverNodes                   int     `yaml:"failover_nodes" json:"failover_nodes"`
	MinNodes                        int     `yaml:"min_nodes" json:"min_nodes"`
	AlternateCPUHeadroomPercent     int     `yaml:"alternate_cpu_headroom_percent" json:"alternate_cpu_headroom_percent"`
	AlternateMemoryHeadroomPercent  int     `yaml:"alternate_memory_headroom_percent" json:"alternate_memory_headroom_percent"`
	AlternateStorageHeadroomPercent int     `yaml:"alternate_storage_headroom_percent" json:"alternate_storage_headroom_percent"`
	Hash                            string  `yaml:"-" json:"hash,omitempty"`
	Raw                             []byte  `yaml:"-" json:"-"`
}

var (
	policyOnce sync.Once
	loaded     Policy
	loadErr    error
)

// LoadPolicy reads the embedded lab sizing policy.
func LoadPolicy() (Policy, error) {
	policyOnce.Do(func() {
		raw, err := policyFS.ReadFile("policy/hyperv-sizing-v1.yml")
		if err != nil {
			loadErr = err
			return
		}
		var p Policy
		if err := yaml.Unmarshal(raw, &p); err != nil {
			loadErr = err
			return
		}
		if p.PolicyID == "" || p.PolicyVersion == "" || p.CPUOversubscription <= 0 {
			loadErr = fmt.Errorf("hyper-v sizing policy is incomplete")
			return
		}
		sum := sha256.Sum256(raw)
		p.Hash = hex.EncodeToString(sum[:])
		p.Raw = raw
		loaded = p
	})
	return loaded, loadErr
}
