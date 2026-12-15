// Package rsync is the MEA Echo / Rsync migration engine (mock or live HTTP).
package rsync

import "strings"

// Stage names match the Phase 1 Echo chain.
const (
	StagePrecheck     = "precheck"
	StageInitialSync  = "initial-sync"
	StageDeltaSync    = "delta-sync"
	StagePostcheck    = "postcheck"
	StageReport       = "report"
)

// Normalized status values.
const (
	StatusPending   = "PENDING"
	StatusRunning   = "RUNNING"
	StatusUnknown   = "UNKNOWN"
	StatusSucceeded = "SUCCEEDED"
	StatusFailed    = "FAILED"
)

// StageOrder is the logical progression (delta-sync is repeatable).
var StageOrder = []string{
	StagePrecheck, StageInitialSync, StageDeltaSync, StagePostcheck, StageReport,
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
