package starwind

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
)

const (
	ModeMock = "mock"
	ModeLive = "live"

	StatusSucceeded = "SUCCEEDED"
	StatusFailed    = "FAILED"
)

// Config configures the StarWind V2V engine.
type Config struct {
	Mode       string // mock | live; empty resolves via env + credential presence
	ScriptPath string // path to non-interactive StarWind controller wrapper for live mode
}

// MigrateRequest is the pinned starwind-migrate-request.v1 payload (no secret values).
type MigrateRequest struct {
	SourceVMID     string        `json:"source_vm_id"`
	Disks          []string      `json:"disks"`
	HyperVHostRef  string        `json:"hyperv_host_ref"`
	SwitchName     string        `json:"switch_name"`
	StoragePath    string        `json:"storage_path"`
	VMName         string        `json:"vm_name"`
	Generation     int           `json:"generation"`
	CPU            int           `json:"cpu"`
	MemoryMB       int           `json:"memory_mb"`
	ShutdownSource bool          `json:"shutdown_source"`
	SecretHandles  SecretHandles `json:"secret_handles"`
}

// PrecheckResult is returned by non-mutating starwind.precheck.
type PrecheckResult struct {
	SourceVMID string   `json:"source_vm_id"`
	Status     string   `json:"status"`
	Checks     []string `json:"checks"`
	Message    string   `json:"message,omitempty"`
	Mode       string   `json:"mode"`
}

// MigrateResult is returned by ACTION-gated starwind.migrate.
type MigrateResult struct {
	JobID            string   `json:"job_id"`
	SourceVMID       string   `json:"source_vm_id"`
	TargetHyperVVMID string   `json:"target_hyperv_vm_id,omitempty"`
	ConvertedDisks   []string `json:"converted_disks,omitempty"`
	Status           string   `json:"status"`
	Message          string   `json:"message,omitempty"`
	Mode             string   `json:"mode"`
}

// Engine executes StarWind V2V precheck and migrate operations.
type Engine struct {
	cfg      Config
	mu       sync.Mutex
	failNext map[string]bool
}

// NewEngine constructs a StarWind engine following Phase 2 mock/live rules:
//   - MAAS_STARWIND_MODE=mock (or cfg.Mode=mock): always mock (CI/tests)
//   - MAAS_STARWIND_MODE=live (or cfg.Mode=live): always live, fail closed
//   - unset: live when vCenter + Hyper-V credentials exist, otherwise mock
func NewEngine(cfg Config) *Engine {
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(os.Getenv("MAAS_STARWIND_MODE")))
	}
	if mode != ModeMock && mode != ModeLive {
		if HasLiveCredentials() {
			mode = ModeLive
		} else {
			mode = ModeMock
		}
	}
	cfg.Mode = mode
	if strings.TrimSpace(cfg.ScriptPath) == "" {
		cfg.ScriptPath = strings.TrimSpace(os.Getenv("MAAS_STARWIND_SCRIPT"))
	}
	return &Engine{cfg: cfg, failNext: map[string]bool{}}
}

// Mode returns mock or live.
func (e *Engine) Mode() string {
	if e == nil {
		return ModeMock
	}
	return e.cfg.Mode
}

// FailNext injects a single mock migrate failure for sourceVMID (tests only).
func (e *Engine) FailNext(sourceVMID string) {
	if e == nil || e.cfg.Mode != ModeMock {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failNext[sourceVMID] = true
}

// Precheck runs non-mutating source/target/storage checks.
func (e *Engine) Precheck(ctx context.Context, req MigrateRequest) (PrecheckResult, error) {
	if strings.TrimSpace(req.SourceVMID) == "" {
		return PrecheckResult{}, errors.New("source_vm_id required")
	}
	if err := ValidateHandles(req.SecretHandles); err != nil {
		return PrecheckResult{}, err
	}
	if e.cfg.Mode == ModeMock {
		return PrecheckResult{
			SourceVMID: req.SourceVMID,
			Status:     StatusSucceeded,
			Checks:     []string{"vcenter_reachable", "hyperv_winrm_reachable", "storage_free_space", "starwind_ready"},
			Message:    "mock precheck passed",
			Mode:       ModeMock,
		}, nil
	}
	return e.livePrecheck(ctx, req)
}

// Migrate performs shutdown, VMDK transfer, StarWind V2V conversion, and Hyper-V VM creation.
func (e *Engine) Migrate(ctx context.Context, req MigrateRequest) (MigrateResult, error) {
	if strings.TrimSpace(req.SourceVMID) == "" {
		return MigrateResult{}, errors.New("source_vm_id required")
	}
	if err := ValidateHandles(req.SecretHandles); err != nil {
		return MigrateResult{}, err
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		shouldFail := e.failNext[req.SourceVMID]
		delete(e.failNext, req.SourceVMID)
		e.mu.Unlock()

		jobID := deterministicID("swjob", req.SourceVMID+"|"+req.VMName)
		if shouldFail {
			return MigrateResult{
				JobID:      jobID,
				SourceVMID: req.SourceVMID,
				Status:     StatusFailed,
				Message:    "injected mock starwind convert failure",
				Mode:       ModeMock,
			}, nil
		}
		targetID := deterministicID("hvvm", req.SourceVMID+"|"+req.HyperVHostRef)
		disks := append([]string(nil), req.Disks...)
		if len(disks) == 0 {
			disks = []string{"Hard disk 1"}
		}
		return MigrateResult{
			JobID:            jobID,
			SourceVMID:       req.SourceVMID,
			TargetHyperVVMID: targetID,
			ConvertedDisks:   disks,
			Status:           StatusSucceeded,
			Message:          "mock starwind v2v conversion succeeded",
			Mode:             ModeMock,
		}, nil
	}
	return e.liveMigrate(ctx, req)
}

func deterministicID(prefix, seed string) string {
	sum := sha256.Sum256([]byte(seed))
	return fmt.Sprintf("%s-%s", prefix, hex.EncodeToString(sum[:6]))
}
