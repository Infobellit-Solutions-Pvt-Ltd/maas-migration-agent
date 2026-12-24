// Package rsync is the MEA Echo v1.2 / Rsync migration engine (mock or live HTTP).
package rsync

import (
	"fmt"
	"strings"
)

// Stage names match the Echo v1.2 host-migration chain.
const (
	StagePrecheck    = "precheck"
	StageInitialSync = "initial-sync"
	StageDeltaSync   = "delta-sync"
	StagePostcheck   = "postcheck"
	StageReport      = "report"
)

// Normalized status values used across MEA and Orchestrator.
const (
	StatusPending          = "PENDING"
	StatusRunning          = "RUNNING"
	StatusUnknown          = "UNKNOWN"
	StatusSucceeded        = "SUCCEEDED"
	StatusFailed           = "FAILED"
	StatusCancelled        = "CANCELLED"
	StatusPaused           = "PAUSED"
	StatusRecoveryRequired = "RECOVERY_REQUIRED"
)

// StageOrder is the logical progression (delta-sync is repeatable).
var StageOrder = []string{
	StagePrecheck, StageInitialSync, StageDeltaSync, StagePostcheck, StageReport,
}

// KnownStage reports whether stage is one of the five Echo host stages.
func KnownStage(stage string) bool {
	stage = strings.TrimSpace(stage)
	for _, candidate := range StageOrder {
		if candidate == stage {
			return true
		}
	}
	return false
}

// NormalizeStatus maps Echo v1.2 status strings onto MEA normalized statuses.
func NormalizeStatus(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "PASSED", "COMPLETED", "SUCCEEDED":
		return StatusSucceeded
	case "RUNNING", "IN_PROGRESS", "ACCEPTED":
		return StatusRunning
	case "FAILED":
		return StatusFailed
	case "CANCELED", "CANCELLED":
		return StatusCancelled
	case "PAUSED":
		return StatusPaused
	case "RECOVERY_REQUIRED":
		return StatusRecoveryRequired
	case "PENDING":
		return StatusPending
	default:
		return StatusUnknown
	}
}

// StageState returns the upper-case Echo state for one stage, or PENDING.
func StageState(status StatusResponse, stage string) string {
	stage = strings.ToLower(strings.TrimSpace(stage))
	for _, entry := range status.Stages {
		name := strings.ToLower(strings.TrimSpace(entry.Stage))
		if name == "" {
			name = strings.ToLower(strings.TrimSpace(entry.Name))
		}
		if name != stage {
			continue
		}
		state := strings.ToUpper(strings.TrimSpace(entry.Status))
		if state == "" {
			return StatusPending
		}
		return state
	}
	return StatusPending
}

func isStagePassed(state string) bool {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "PASSED", "SUCCEEDED", "COMPLETED":
		return true
	default:
		return false
	}
}

// CanStartStageFromStatus applies the Echo v1.2 operator order against a live
// or mock StatusResponse. A FAILED stage may be started again directly because
// Echo closes the failed stage workflow and accepts a fresh execution.
func CanStartStageFromStatus(status StatusResponse, stage string, cutoverConfirmed bool) error {
	stage = strings.TrimSpace(stage)
	if !KnownStage(stage) {
		return fmt.Errorf("unknown stage %q", stage)
	}
	overall := strings.ToUpper(strings.TrimSpace(status.OverallStatus))
	switch overall {
	case "RECOVERY_REQUIRED":
		return fmt.Errorf("a stage is waiting for recovery")
	case "CANCELED", "CANCELLED":
		return fmt.Errorf("the migration is canceled")
	case "PAUSED":
		return fmt.Errorf("continue the migration before starting another stage")
	}
	for _, candidate := range StageOrder {
		if StageState(status, candidate) == "RUNNING" {
			return fmt.Errorf("a stage is still running")
		}
	}
	switch stage {
	case StagePrecheck:
		if isStagePassed(StageState(status, StagePrecheck)) {
			return fmt.Errorf("precheck already passed")
		}
	case StageInitialSync:
		if !isStagePassed(StageState(status, StagePrecheck)) {
			return fmt.Errorf("run precheck before initial-sync")
		}
		if isStagePassed(StageState(status, StageInitialSync)) {
			return fmt.Errorf("initial-sync runs once and has already passed")
		}
	case StageDeltaSync:
		if !isStagePassed(StageState(status, StageInitialSync)) {
			return fmt.Errorf("run initial-sync once before delta-sync")
		}
		if isStagePassed(StageState(status, StagePostcheck)) {
			return fmt.Errorf("postcheck has already passed")
		}
	case StagePostcheck:
		if isStagePassed(StageState(status, StagePostcheck)) {
			return fmt.Errorf("postcheck already passed")
		}
		if !isStagePassed(StageState(status, StageDeltaSync)) {
			return fmt.Errorf("run delta-sync before postcheck")
		}
		if !cutoverConfirmed {
			return fmt.Errorf("stop the source application and run delta-sync once more before postcheck")
		}
	case StageReport:
		if isStagePassed(StageState(status, StageReport)) {
			return fmt.Errorf("report already passed")
		}
		if !isStagePassed(StageState(status, StagePostcheck)) {
			return fmt.Errorf("run postcheck before report")
		}
	}
	return nil
}

// StartOpts controls CanStartStage for final delta.
type StartOpts struct {
	ApplicationStopped bool
	FinalDelta         bool // true => this delta-sync is the cutover final delta
}

// CanStartStage reports whether next may start given the last successful stage.
// current may be empty for the first stage (precheck).
func CanStartStage(current, next string, opts StartOpts) bool {
	current = strings.TrimSpace(current)
	next = strings.TrimSpace(next)
	switch next {
	case StagePrecheck:
		return current == "" || current == StagePrecheck
	case StageInitialSync:
		return current == StagePrecheck
	case StageDeltaSync:
		if opts.FinalDelta {
			if !opts.ApplicationStopped {
				return false
			}
			// Final delta after initial-sync or after interim delta-sync.
			return current == StageInitialSync || current == StageDeltaSync
		}
		// Interim delta after initial-sync or prior delta.
		return current == StageInitialSync || current == StageDeltaSync
	case StagePostcheck:
		return current == StageDeltaSync
	case StageReport:
		return current == StagePostcheck
	default:
		return false
	}
}

// StageRequiresAction is true for mutating Echo stages that need ACTION approval.
func StageRequiresAction(stage string, finalDelta bool) bool {
	switch strings.TrimSpace(stage) {
	case StageInitialSync:
		return true
	case StageDeltaSync:
		return true
	default:
		return false
	}
}

// ActionForStage maps Echo stage + final flag to orchestrator ACTION name.
func ActionForStage(stage string, finalDelta bool) string {
	switch strings.TrimSpace(stage) {
	case StageInitialSync:
		return "rsync_initial_sync"
	case StageDeltaSync:
		if finalDelta {
			return "rsync_final_delta"
		}
		return "rsync_delta_sync"
	default:
		return ""
	}
}
