package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/gateway"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/waveplanner"
)

const (
	waveStatePlanned   = "PLANNED"
	waveStateReady     = "READY"
	waveStateRunning   = "RUNNING"
	waveStatePaused    = "PAUSED"
	waveStateStopped   = "STOPPED"
	waveStateCompleted = "COMPLETED"
	waveStateFailed    = "FAILED"
)

// WavePlanRequest is POST /v1/projects/{id}/wave-plan and /wave-plan/revisions.
type WavePlanRequest struct {
	Priority         map[string]int                `json:"priority,omitempty"`
	MigrationWindows []waveplanner.MigrationWindow `json:"migration_windows,omitempty"`
	Dependencies     []waveplanner.DependencyEdge  `json:"dependencies,omitempty"`
	MaxVMsPerWave    int                           `json:"max_vms_per_wave,omitempty"`
	VMReadiness      map[string]string             `json:"vm_readiness,omitempty"`
}

// ApproveWavePlanRequest is POST /v1/projects/{id}/wave-plan/approve.
type ApproveWavePlanRequest struct {
	ArtifactID  string `json:"artifact_id"`
	PlanVersion int    `json:"plan_version"`
	SHA256      string `json:"sha256"`
}

// SetConcurrencyRequest is PUT /v1/projects/{id}/concurrency.
type SetConcurrencyRequest struct {
	Concurrency int `json:"concurrency"`
}

// WaveVMCounts summarizes independent per-VM statuses within one wave.
type WaveVMCounts struct {
	Total           int `json:"total"`
	Ready           int `json:"ready"`
	Running         int `json:"running"`
	Failed          int `json:"failed"`
	Planned         int `json:"planned"`
	LockedCompleted int `json:"locked_completed"`
}

// WaveVMStatus is one VM's independent status inside a wave view.
type WaveVMStatus struct {
	SourceVMID       string `json:"source_vm_id"`
	ProjectVMID      string `json:"project_vm_id"`
	MembershipStatus string `json:"membership_status"`
	LifecycleState   string `json:"lifecycle_state"`
	MigrationStatus  string `json:"migration_status"`
	Readiness        string `json:"readiness"`
}

// WaveView is one wave with per-VM statuses and summary counts.
type WaveView struct {
	WaveID      string         `json:"wave_id"`
	WavePlanID  string         `json:"wave_plan_id"`
	Name        string         `json:"name"`
	Sequence    int            `json:"sequence"`
	State       string         `json:"state"`
	WindowStart *time.Time     `json:"window_start,omitempty"`
	WindowEnd   *time.Time     `json:"window_end,omitempty"`
	Concurrency int            `json:"concurrency"`
	VMs         []WaveVMStatus `json:"vms"`
	Counts      WaveVMCounts   `json:"counts"`
}

// WavePlanView is returned by POST/GET /v1/projects/{id}/wave-plan and /approve and /revisions.
type WavePlanView struct {
	PlanID        string                  `json:"plan_id"`
	ProjectID     string                  `json:"project_id"`
	PlanVersion   int                     `json:"plan_version"`
	ArtifactID    string                  `json:"artifact_id"`
	SHA256        string                  `json:"sha256"`
	Status        string                  `json:"status"`
	MigrationPath string                  `json:"migration_path"`
	Concurrency   int                     `json:"concurrency"`
	Waves         []WaveView              `json:"waves"`
	BlockedVMs    []waveplanner.BlockedVM `json:"blocked_vms"`
}

// SetConcurrency updates the project's configurable in-wave concurrency (1..5).
func (o *Orchestrator) SetConcurrency(ctx context.Context, actor Actor, projectID string, req SetConcurrencyRequest) (ProjectView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ProjectView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return ProjectView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return ProjectView{}, err
	}
	if req.Concurrency < 1 || req.Concurrency > 5 {
		return ProjectView{}, errValidation("concurrency must be between 1 and 5", ErrorDetail{Field: "concurrency", Issue: "out_of_range"})
	}
	var view ProjectView
	err = o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateProjectConcurrency(ctx, actor.TenantID, projectID, req.Concurrency); err != nil {
			return wrapStore(err)
		}
		if err := o.audit(ctx, tx, actor, projectID, "CONCURRENCY_UPDATED", projectID, "UPDATED", nil); err != nil {
			return err
		}
		p, err := tx.GetProject(ctx, actor.TenantID, projectID)
		if err != nil {
			return wrapStore(err)
		}
		vms, err := tx.ListVMs(ctx, actor.TenantID, projectID)
		if err != nil {
			return wrapStore(err)
		}
		stages, err := tx.ListStages(ctx, actor.TenantID, projectID)
		if err != nil {
			return wrapStore(err)
		}
		view = projectView(p, vms, currentStage(stages))
		return nil
	})
	return view, err
}

// CreateWavePlan runs the deterministic Wave Planner after PROFILE_MAPPING is accepted
// and persists wave-plan.v1 as PENDING_APPROVAL.
func (o *Orchestrator) CreateWavePlan(ctx context.Context, actor Actor, projectID string, req WavePlanRequest) (WavePlanView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WavePlanView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return WavePlanView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return WavePlanView{}, err
	}
	project, vms, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WavePlanView{}, err
	}
	pmStage := stageByType(stages, stageMapping)
	if pmStage.AcceptedOutputArtifactID == nil || *pmStage.AcceptedOutputArtifactID == "" {
		return WavePlanView{}, errConflict("PROFILE_MAPPING must be accepted before wave planning", ErrorDetail{Field: "stage", Issue: "profile_mapping_not_accepted"})
	}

	planReq, err := o.buildWavePlanRequest(ctx, actor.TenantID, project, vms, stages, req)
	if err != nil {
		return WavePlanView{}, err
	}
	nextVer, err := o.store.NextWavePlanVersion(ctx, actor.TenantID, project.ID)
	if err != nil {
		return WavePlanView{}, wrapStore(err)
	}
	planReq.PlanVersion = nextVer

	doc, err := waveplanner.Plan(planReq)
	if err != nil {
		return WavePlanView{}, errValidation(err.Error(), ErrorDetail{Field: "vms", Issue: "planning_failed"})
	}

	return o.persistWavePlan(ctx, actor, project, vms, doc, "WAVE_PLAN_CREATED")
}

// ReviseWavePlan creates the next versioned wave-plan.v1 revision preserving LOCKED_COMPLETED VMs
// and rejecting moves of in-flight VMs unless the active wave is PAUSED.
func (o *Orchestrator) ReviseWavePlan(ctx context.Context, actor Actor, projectID string, req WavePlanRequest) (WavePlanView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WavePlanView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return WavePlanView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return WavePlanView{}, err
	}
	project, vms, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WavePlanView{}, err
	}
	pmStage := stageByType(stages, stageMapping)
	if pmStage.AcceptedOutputArtifactID == nil || *pmStage.AcceptedOutputArtifactID == "" {
		return WavePlanView{}, errConflict("PROFILE_MAPPING must be accepted before revising wave plan", ErrorDetail{Field: "stage", Issue: "profile_mapping_not_accepted"})
	}

	var prior store.WavePlan
	if project.ApprovedWavePlanID != "" {
		prior, err = o.store.GetWavePlan(ctx, actor.TenantID, project.ID, project.ApprovedWavePlanID)
	} else {
		prior, err = o.store.GetLatestWavePlan(ctx, actor.TenantID, project.ID)
	}
	if err != nil {
		return WavePlanView{}, errConflict("an existing wave plan is required before creating a revision", ErrorDetail{Field: "wave_plan", Issue: "no_prior_plan"})
	}
	priorArt, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, prior.ArtifactID)
	if err != nil {
		return WavePlanView{}, wrapStore(err)
	}
	var priorDoc waveplanner.WavePlanDoc
	if err := json.Unmarshal(priorArt.PayloadBytes, &priorDoc); err != nil {
		return WavePlanView{}, errConflict("prior wave-plan artifact is invalid")
	}
	priorWaves, err := o.store.ListWaves(ctx, actor.TenantID, project.ID, prior.ID)
	if err != nil {
		return WavePlanView{}, wrapStore(err)
	}
	waveStates := make(map[string]string, len(priorWaves))
	for _, w := range priorWaves {
		waveStates[w.ID] = w.State
	}

	planReq, err := o.buildWavePlanRequest(ctx, actor.TenantID, project, vms, stages, req)
	if err != nil {
		return WavePlanView{}, err
	}
	nextVer, err := o.store.NextWavePlanVersion(ctx, actor.TenantID, project.ID)
	if err != nil {
		return WavePlanView{}, wrapStore(err)
	}
	planReq.PlanVersion = nextVer

	doc, err := waveplanner.Revise(waveplanner.ReviseRequest{
		PlanRequest:     planReq,
		PriorPlan:       priorDoc,
		PriorWaveStates: waveStates,
	})
	if err != nil {
		if errors.Is(err, waveplanner.ErrPlanRevisionLocked) {
			return WavePlanView{}, errConflict(err.Error(), ErrorDetail{Field: "wave_plan", Issue: "plan_revision_locked"})
		}
		return WavePlanView{}, errValidation(err.Error(), ErrorDetail{Field: "wave_plan", Issue: "revision_failed"})
	}

	return o.persistWavePlan(ctx, actor, project, vms, doc, "WAVE_PLAN_REVISED")
}

// GetWavePlan returns the latest wave plan (pending or approved) with its waves and blocked VMs.
func (o *Orchestrator) GetWavePlan(ctx context.Context, actor Actor, projectID string) (WavePlanView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WavePlanView{}, err
	}
	if err := requireRead(actor); err != nil {
		return WavePlanView{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WavePlanView{}, err
	}
	plan, err := o.store.GetLatestWavePlan(ctx, actor.TenantID, project.ID)
	if err != nil {
		return WavePlanView{}, wrapStore(err)
	}
	return o.buildWavePlanView(ctx, actor.TenantID, project, vms, plan)
}

// ApproveWavePlan pins the exact artifact_id, plan_version, and sha256 to approve a wave plan.
// Required in both GUIDED and AUTONOMOUS execution modes.
func (o *Orchestrator) ApproveWavePlan(ctx context.Context, actor Actor, projectID string, req ApproveWavePlanRequest) (WavePlanView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WavePlanView{}, err
	}
	if err := requireApprove(actor); err != nil {
		return WavePlanView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return WavePlanView{}, err
	}
	req.ArtifactID = strings.TrimSpace(req.ArtifactID)
	req.SHA256 = strings.TrimSpace(req.SHA256)
	if req.ArtifactID == "" || req.SHA256 == "" || req.PlanVersion < 1 {
		return WavePlanView{}, errValidation("artifact_id, plan_version, and sha256 are required")
	}

	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WavePlanView{}, err
	}
	plan, err := o.store.GetLatestWavePlan(ctx, actor.TenantID, project.ID)
	if err != nil {
		return WavePlanView{}, wrapStore(err)
	}
	if plan.ArtifactID != req.ArtifactID || plan.PlanVersion != req.PlanVersion || !strings.EqualFold(plan.SHA256, req.SHA256) {
		return WavePlanView{}, errConflict("wave plan approval must pin exact artifact_id, plan_version, and sha256", ErrorDetail{Field: "sha256", Issue: "pin_mismatch"})
	}
	if plan.Status == "APPROVED" {
		return o.buildWavePlanView(ctx, actor.TenantID, project, vms, plan)
	}

	err = o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.ApproveWavePlan(ctx, actor.TenantID, project.ID, plan.ID); err != nil {
			return wrapStore(err)
		}
		if err := tx.InsertApproval(ctx, store.Approval{
			ID:             uuid.NewString(),
			TenantID:       actor.TenantID,
			ProjectID:      project.ID,
			ApprovalType:   "WAVE_PLAN",
			Action:         "wave_plan_approve",
			PayloadVersion: plan.PlanVersion,
			PayloadSHA256:  plan.SHA256,
			ArtifactID:     plan.ArtifactID,
			ApproverUserID: actor.UserID,
			Status:         "GRANTED",
		}); err != nil {
			return wrapStore(err)
		}
		if err := o.audit(ctx, tx, actor, project.ID, "WAVE_PLAN_APPROVED", plan.ID, "APPROVED", nil); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return WavePlanView{}, err
	}
	plan.Status = "APPROVED"
	vms2, _ := o.store.ListVMs(ctx, actor.TenantID, project.ID)
	project.ApprovedWavePlanID = plan.ID
	return o.buildWavePlanView(ctx, actor.TenantID, project, vms2, plan)
}

// ListWaves lists waves for the project's approved (or latest) wave plan.
func (o *Orchestrator) ListWaves(ctx context.Context, actor Actor, projectID string) ([]WaveView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return nil, err
	}
	if err := requireRead(actor); err != nil {
		return nil, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return nil, err
	}
	planID := project.ApprovedWavePlanID
	if planID == "" {
		plan, err := o.store.GetLatestWavePlan(ctx, actor.TenantID, project.ID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return []WaveView{}, nil
			}
			return nil, wrapStore(err)
		}
		planID = plan.ID
	}
	waves, err := o.store.ListWaves(ctx, actor.TenantID, project.ID, planID)
	if err != nil {
		return nil, wrapStore(err)
	}
	return o.buildWaveViews(ctx, actor.TenantID, project.ID, vms, waves)
}

// GetWave returns one wave with per-VM independent statuses and counts.
func (o *Orchestrator) GetWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WaveView{}, err
	}
	if err := requireRead(actor); err != nil {
		return WaveView{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WaveView{}, err
	}
	w, err := o.store.GetWave(ctx, actor.TenantID, project.ID, waveID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	views, err := o.buildWaveViews(ctx, actor.TenantID, project.ID, vms, []store.Wave{w})
	if err != nil {
		return WaveView{}, err
	}
	return views[0], nil
}

// StartWave transitions an approved, sequential, non-conflicting wave to RUNNING.
func (o *Orchestrator) StartWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WaveView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return WaveView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return WaveView{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WaveView{}, err
	}
	w, err := o.store.GetWave(ctx, actor.TenantID, project.ID, waveID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	if project.ApprovedWavePlanID == "" || w.WavePlanID != project.ApprovedWavePlanID {
		return WaveView{}, errConflict("wave plan must be approved before starting a wave", ErrorDetail{Field: "wave_plan", Issue: "wave_not_approved"})
	}
	if w.State == waveStateCompleted {
		return WaveView{}, errConflict("wave is already COMPLETED", ErrorDetail{Field: "wave_id", Issue: "wave_completed"})
	}
	if w.State == waveStateRunning {
		return WaveView{}, errConflict("wave is already RUNNING", ErrorDetail{Field: "wave_id", Issue: "wave_already_running"})
	}
	if w.State == waveStatePaused {
		return WaveView{}, errConflict("wave is PAUSED; use resume instead of start", ErrorDetail{Field: "wave_id", Issue: "wave_paused"})
	}

	// Enforce sequential wave order: all prior waves in the same plan must be COMPLETED.
	allWaves, err := o.store.ListWaves(ctx, actor.TenantID, project.ID, w.WavePlanID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	for _, other := range allWaves {
		if other.Sequence < w.Sequence && other.State != waveStateCompleted {
			return WaveView{}, errConflict("prior wave must be COMPLETED before starting next wave", ErrorDetail{Field: "wave_id", Issue: "prior_wave_incomplete"})
		}
	}

	// Enforce single active wave per project.
	hasRunning, err := o.store.HasRunningWave(ctx, actor.TenantID, project.ID, w.ID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	if hasRunning {
		return WaveView{}, errConflict("only one wave may be active at a time", ErrorDetail{Field: "wave_id", Issue: "active_wave_conflict"})
	}

	conc := project.Concurrency
	if conc < 1 {
		conc = 1
	}
	err = o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateWaveState(ctx, actor.TenantID, project.ID, w.ID, waveStateRunning, conc); err != nil {
			return wrapStore(err)
		}
		// Ensure any already-READY VMs remain LOCKED_COMPLETED and are skipped.
		for _, vm := range vms {
			if vm.WaveID == w.ID && strings.EqualFold(vm.Readiness, "READY") {
				_ = tx.LockCompletedWaveVM(ctx, actor.TenantID, project.ID, vm.SourceVMID)
			}
		}
		return o.audit(ctx, tx, actor, project.ID, "WAVE_STARTED", w.ID, waveStateRunning, nil)
	})
	if err != nil {
		return WaveView{}, err
	}
	return o.GetWave(ctx, actor, projectID, waveID)
}

// PauseWave transitions a RUNNING wave to PAUSED: blocks new VM starts while letting in-flight VMs finish safely.
func (o *Orchestrator) PauseWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WaveView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return WaveView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return WaveView{}, err
	}
	w, err := o.store.GetWave(ctx, actor.TenantID, projectID, waveID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	if w.State != waveStateRunning {
		return WaveView{}, errConflict("only a RUNNING wave can be paused", ErrorDetail{Field: "wave_id", Issue: "invalid_wave_state"})
	}
	err = o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateWaveState(ctx, actor.TenantID, projectID, w.ID, waveStatePaused, 0); err != nil {
			return wrapStore(err)
		}
		return o.audit(ctx, tx, actor, projectID, "WAVE_PAUSED", w.ID, waveStatePaused, nil)
	})
	if err != nil {
		return WaveView{}, err
	}
	return o.GetWave(ctx, actor, projectID, waveID)
}

// ResumeWave transitions a PAUSED wave back to RUNNING without restarting READY / LOCKED_COMPLETED VMs.
func (o *Orchestrator) ResumeWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WaveView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return WaveView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return WaveView{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WaveView{}, err
	}
	w, err := o.store.GetWave(ctx, actor.TenantID, project.ID, waveID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	if w.State != waveStatePaused {
		return WaveView{}, errConflict("only a PAUSED wave can be resumed", ErrorDetail{Field: "wave_id", Issue: "invalid_wave_state"})
	}
	hasRunning, err := o.store.HasRunningWave(ctx, actor.TenantID, project.ID, w.ID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	if hasRunning {
		return WaveView{}, errConflict("another wave is already RUNNING", ErrorDetail{Field: "wave_id", Issue: "active_wave_conflict"})
	}
	err = o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateWaveState(ctx, actor.TenantID, project.ID, w.ID, waveStateRunning, project.Concurrency); err != nil {
			return wrapStore(err)
		}
		for _, vm := range vms {
			if vm.WaveID == w.ID && strings.EqualFold(vm.Readiness, "READY") {
				_ = tx.LockCompletedWaveVM(ctx, actor.TenantID, project.ID, vm.SourceVMID)
			}
		}
		return o.audit(ctx, tx, actor, project.ID, "WAVE_RESUMED", w.ID, waveStateRunning, nil)
	})
	if err != nil {
		return WaveView{}, err
	}
	return o.GetWave(ctx, actor, projectID, waveID)
}

// StopWave transitions a RUNNING or PAUSED wave to STOPPED, blocks new starts,
// cancels in-flight Classic Rsync workloads where supported, and preserves completed VMs.
func (o *Orchestrator) StopWave(ctx context.Context, actor Actor, projectID, waveID string) (WaveView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WaveView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return WaveView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return WaveView{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WaveView{}, err
	}
	w, err := o.store.GetWave(ctx, actor.TenantID, project.ID, waveID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	if w.State != waveStateRunning && w.State != waveStatePaused {
		return WaveView{}, errConflict("only a RUNNING or PAUSED wave can be stopped", ErrorDetail{Field: "wave_id", Issue: "invalid_wave_state"})
	}

	// Cancel in-flight Classic Rsync workloads for non-completed VMs in this wave (best-effort).
	members, err := o.store.ListWaveVMs(ctx, actor.TenantID, project.ID, w.ID)
	if err != nil {
		return WaveView{}, wrapStore(err)
	}
	memberSet := make(map[string]struct{}, len(members))
	for _, m := range members {
		memberSet[m.SourceVMID] = struct{}{}
	}
	if project.MigrationPath == pathClassicToVPC && o.gateway != nil {
		for _, vm := range vms {
			if _, inWave := memberSet[vm.SourceVMID]; !inWave {
				continue
			}
			if strings.EqualFold(vm.Readiness, "READY") {
				continue // never touch completed VMs
			}
			if vm.RsyncWorkloadID != "" && isVMRunning(vm) {
				_, _ = o.gateway.Invoke(ctx, gateway.ToolRequest{
					TenantID: actor.TenantID, ProjectID: project.ID, ExecutionID: uuid.NewString(),
					AgentID: stageAgentID[stageMigration], ToolName: gateway.ToolRsyncAction,
					ResourceIDs: []string{vm.SourceVMID},
					Arguments:   mustJSON(map[string]any{"workload_id": vm.RsyncWorkloadID, "action": "cancel"}),
				})
				_ = o.store.UpdateVMRsync(ctx, actor.TenantID, project.ID, vm.SourceVMID, vm.RsyncWorkloadID, vm.RsyncStage, "CANCELLED", "STOPPED", vm.MonitoringStatus, vm.RsyncCutoverConfirmed)
			}
		}
	}

	err = o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateWaveState(ctx, actor.TenantID, project.ID, w.ID, waveStateStopped, 0); err != nil {
			return wrapStore(err)
		}
		for _, vm := range vms {
			if _, inWave := memberSet[vm.SourceVMID]; inWave && strings.EqualFold(vm.Readiness, "READY") {
				_ = tx.LockCompletedWaveVM(ctx, actor.TenantID, project.ID, vm.SourceVMID)
			}
		}
		return o.audit(ctx, tx, actor, project.ID, "WAVE_STOPPED", w.ID, waveStateStopped, nil)
	})
	if err != nil {
		return WaveView{}, err
	}
	return o.GetWave(ctx, actor, projectID, waveID)
}

// checkWaveExecutionAllowed enforces wave pause/stop, wave running state, completed-VM protection,
// and in-wave concurrency limits before starting a VM migration execution.
// Projects without waves (Phase 1 two-VM Classic / single-VM pilot without a wave plan) pass through.
func (o *Orchestrator) checkWaveExecutionAllowed(ctx context.Context, tenantID, projectID string, vm store.VM, allVMs []store.VM) error {
	if vm.WaveID == "" {
		return nil
	}
	w, err := o.store.GetWave(ctx, tenantID, projectID, vm.WaveID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return wrapStore(err)
	}
	if strings.EqualFold(vm.Readiness, "READY") {
		return errConflict("VM is already READY and locked completed", ErrorDetail{Field: "source_vm_id", Issue: "vm_locked_completed"})
	}
	switch w.State {
	case waveStatePaused:
		return errConflict("wave is PAUSED; new VM starts are blocked", ErrorDetail{Field: "wave_id", Issue: "wave_paused"})
	case waveStateStopped:
		return errConflict("wave is STOPPED; new VM starts are blocked", ErrorDetail{Field: "wave_id", Issue: "wave_stopped"})
	case waveStateRunning:
		// Allowed; check concurrency limit below.
	default:
		return errConflict("wave must be RUNNING to execute VM migration", ErrorDetail{Field: "wave_id", Issue: "wave_not_running"})
	}
	// Enforce in-wave concurrency slot limit across other VMs in this wave.
	limit := w.Concurrency
	if limit < 1 {
		limit = 1
	}
	active := 0
	for _, other := range allVMs {
		if other.SourceVMID == vm.SourceVMID || other.WaveID != w.ID {
			continue
		}
		if isVMRunning(other) {
			active++
		}
	}
	if active >= limit {
		return errConflict("wave concurrency limit reached", ErrorDetail{Field: "concurrency", Issue: "concurrency_limit_reached"})
	}
	return nil
}

// onVMCompleted locks the completed VM in wave_vms and auto-completes its wave
// (promoting the next wave to READY) when every member VM is READY.
func (o *Orchestrator) onVMCompleted(ctx context.Context, actor Actor, projectID, sourceVMID string) {
	_ = o.store.LockCompletedWaveVM(ctx, actor.TenantID, projectID, sourceVMID)
	_ = o.store.ResolveExceptionsForVM(ctx, actor.TenantID, projectID, sourceVMID)
	vms, err := o.store.ListVMs(ctx, actor.TenantID, projectID)
	if err != nil {
		return
	}
	vm, err := findVM(vms, sourceVMID)
	if err != nil || vm.WaveID == "" {
		return
	}
	w, err := o.store.GetWave(ctx, actor.TenantID, projectID, vm.WaveID)
	if err != nil || w.State == waveStateCompleted {
		return
	}
	members, err := o.store.ListWaveVMs(ctx, actor.TenantID, projectID, w.ID)
	if err != nil || len(members) == 0 {
		return
	}
	vmByID := make(map[string]store.VM, len(vms))
	for _, v := range vms {
		vmByID[v.SourceVMID] = v
	}
	for _, m := range members {
		if !strings.EqualFold(vmByID[m.SourceVMID].Readiness, "READY") {
			return
		}
	}
	_ = o.store.UpdateWaveState(ctx, actor.TenantID, projectID, w.ID, waveStateCompleted, 0)
	_ = o.audit(ctx, o.store, actor, projectID, "WAVE_COMPLETED", w.ID, waveStateCompleted, nil)

	// Promote next sequential PLANNED wave to READY.
	if waves, err := o.store.ListWaves(ctx, actor.TenantID, projectID, w.WavePlanID); err == nil {
		for _, next := range waves {
			if next.Sequence > w.Sequence && next.State == waveStatePlanned {
				_ = o.store.UpdateWaveState(ctx, actor.TenantID, projectID, next.ID, waveStateReady, 0)
				break
			}
		}
	}
}

func isVMRunning(vm store.VM) bool {
	ls := strings.ToUpper(strings.TrimSpace(vm.LifecycleState))
	rs := strings.ToUpper(strings.TrimSpace(vm.RsyncStatus))
	return ls == "RUNNING" || ls == "MIGRATING" || rs == "RUNNING" || rs == "IN_PROGRESS"
}

func (o *Orchestrator) buildWavePlanRequest(
	ctx context.Context, tenantID string, project store.Project, vms []store.VM, stages []store.Stage, req WavePlanRequest,
) (waveplanner.PlanRequest, error) {
	// Merge stored wave_inputs from SelectVMs with request overrides.
	var stored struct {
		Priority         map[string]int                `json:"priority"`
		MigrationWindows []waveplanner.MigrationWindow `json:"migration_windows"`
	}
	if len(project.WaveInputs) > 0 {
		_ = json.Unmarshal(project.WaveInputs, &stored)
	}
	priority := stored.Priority
	if len(req.Priority) > 0 {
		priority = req.Priority
	}
	windows := stored.MigrationWindows
	if len(req.MigrationWindows) > 0 {
		windows = req.MigrationWindows
	}

	// Extract Profile Mapping readiness from accepted PROFILE_MAPPING output artifact.
	readinessByVM := map[string]string{}
	pmStage := stageByType(stages, stageMapping)
	if pmStage.AcceptedOutputArtifactID != nil && *pmStage.AcceptedOutputArtifactID != "" {
		if art, err := o.store.GetArtifact(ctx, tenantID, project.ID, *pmStage.AcceptedOutputArtifactID); err == nil {
			for k, v := range extractMappingReadiness(art.PayloadBytes) {
				readinessByVM[k] = v
			}
		}
	}
	for k, v := range req.VMReadiness {
		readinessByVM[k] = v
	}

	// Extract Discovery dependency pairs if not overridden on request.
	deps := req.Dependencies
	if len(deps) == 0 {
		discStage := stageByType(stages, stageDiscovery)
		if discStage.AcceptedOutputArtifactID != nil && *discStage.AcceptedOutputArtifactID != "" {
			if art, err := o.store.GetArtifact(ctx, tenantID, project.ID, *discStage.AcceptedOutputArtifactID); err == nil {
				deps = extractDiscoveryDependencies(art.PayloadBytes)
			}
		}
	}

	vmInputs := make([]waveplanner.VMInput, 0, len(vms))
	for _, vm := range vms {
		if !vm.Selected {
			continue
		}
		mr := readinessByVM[vm.SourceVMID]
		if mr == "" {
			mr = vm.MappingReadiness
		}
		vmInputs = append(vmInputs, waveplanner.VMInput{
			SourceVMID:       vm.SourceVMID,
			MappingReadiness: mr,
			CurrentReadiness: vm.Readiness,
			LifecycleState:   vm.LifecycleState,
			RsyncStatus:      vm.RsyncStatus,
		})
	}
	conc := project.Concurrency
	if conc < 1 {
		conc = 1
	}
	return waveplanner.PlanRequest{
		ProjectID:        project.ID,
		MigrationPath:    project.MigrationPath,
		Concurrency:      conc,
		VMs:              vmInputs,
		Dependencies:     deps,
		Priority:         priority,
		MigrationWindows: windows,
		MaxVMsPerWave:    req.MaxVMsPerWave,
	}, nil
}

func (o *Orchestrator) persistWavePlan(
	ctx context.Context, actor Actor, project store.Project, vms []store.VM, doc waveplanner.WavePlanDoc, auditAction string,
) (WavePlanView, error) {
	payload, err := json.Marshal(doc)
	if err != nil {
		return WavePlanView{}, err
	}
	vmBySource := make(map[string]store.VM, len(vms))
	for _, vm := range vms {
		vmBySource[vm.SourceVMID] = vm
	}

	var storedPlan store.WavePlan
	err = o.store.InTx(ctx, func(tx *store.Store) error {
		art, err := tx.InsertArtifact(ctx, store.WriteArtifact{
			TenantID:   actor.TenantID,
			ProjectID:  project.ID,
			Kind:       "wave-plan",
			SchemaName: waveplanner.SchemaVersion,
			Payload:    payload,
			Origin:     "ORCHESTRATOR",
		})
		if err != nil {
			return wrapStore(err)
		}
		waves := make([]store.Wave, 0, len(doc.Waves))
		var memberships []store.WaveVM
		for _, pw := range doc.Waves {
			lockedSet := make(map[string]struct{}, len(pw.LockedVMIDs))
			for _, id := range pw.LockedVMIDs {
				lockedSet[id] = struct{}{}
			}
			wState := waveStatePlanned
			if len(pw.LockedVMIDs) > 0 && len(pw.LockedVMIDs) == len(pw.VMIDs) {
				wState = waveStateCompleted
			}
			waves = append(waves, store.Wave{
				ID:          pw.WaveID,
				TenantID:    actor.TenantID,
				ProjectID:   project.ID,
				WavePlanID:  doc.PlanID,
				Name:        pw.Name,
				Sequence:    pw.Sequence,
				State:       wState,
				WindowStart: pw.WindowStart,
				WindowEnd:   pw.WindowEnd,
				Concurrency: pw.Concurrency,
			})
			for _, vmID := range pw.VMIDs {
				vm, ok := vmBySource[vmID]
				if !ok {
					continue
				}
				mStatus := "PLANNED"
				if _, locked := lockedSet[vmID]; locked {
					mStatus = "LOCKED_COMPLETED"
				}
				memberships = append(memberships, store.WaveVM{
					WaveID:           pw.WaveID,
					ProjectVMID:      vm.ID,
					TenantID:         actor.TenantID,
					ProjectID:        project.ID,
					SourceVMID:       vmID,
					MembershipStatus: mStatus,
				})
			}
		}
		storedPlan, err = tx.InsertWavePlan(ctx, store.WavePlan{
			ID:          doc.PlanID,
			TenantID:    actor.TenantID,
			ProjectID:   project.ID,
			PlanVersion: doc.PlanVersion,
			ArtifactID:  art.ID,
			SHA256:      art.SHA256,
			Status:      "PENDING_APPROVAL",
		}, waves, memberships)
		if err != nil {
			return wrapStore(err)
		}
		return o.audit(ctx, tx, actor, project.ID, auditAction, storedPlan.ID, "PENDING_APPROVAL", checksum(art))
	})
	if err != nil {
		return WavePlanView{}, err
	}
	return o.buildWavePlanView(ctx, actor.TenantID, project, vms, storedPlan)
}

func (o *Orchestrator) buildWavePlanView(
	ctx context.Context, tenantID string, project store.Project, vms []store.VM, plan store.WavePlan,
) (WavePlanView, error) {
	art, err := o.store.GetArtifact(ctx, tenantID, project.ID, plan.ArtifactID)
	if err != nil {
		return WavePlanView{}, wrapStore(err)
	}
	var doc waveplanner.WavePlanDoc
	_ = json.Unmarshal(art.PayloadBytes, &doc)
	waves, err := o.store.ListWaves(ctx, tenantID, project.ID, plan.ID)
	if err != nil {
		return WavePlanView{}, wrapStore(err)
	}
	waveViews, err := o.buildWaveViews(ctx, tenantID, project.ID, vms, waves)
	if err != nil {
		return WavePlanView{}, err
	}
	blocked := doc.BlockedVMs
	if blocked == nil {
		blocked = []waveplanner.BlockedVM{}
	}
	return WavePlanView{
		PlanID:        plan.ID,
		ProjectID:     project.ID,
		PlanVersion:   plan.PlanVersion,
		ArtifactID:    plan.ArtifactID,
		SHA256:        plan.SHA256,
		Status:        plan.Status,
		MigrationPath: project.MigrationPath,
		Concurrency:   doc.Concurrency,
		Waves:         waveViews,
		BlockedVMs:    blocked,
	}, nil
}

func (o *Orchestrator) buildWaveViews(
	ctx context.Context, tenantID, projectID string, vms []store.VM, waves []store.Wave,
) ([]WaveView, error) {
	vmBySource := make(map[string]store.VM, len(vms))
	for _, vm := range vms {
		vmBySource[vm.SourceVMID] = vm
	}
	out := make([]WaveView, 0, len(waves))
	for _, w := range waves {
		members, err := o.store.ListWaveVMs(ctx, tenantID, projectID, w.ID)
		if err != nil {
			return nil, wrapStore(err)
		}
		var statuses []WaveVMStatus
		var counts WaveVMCounts
		for _, m := range members {
			vm := vmBySource[m.SourceVMID]
			vv := vmView(vm)
			statuses = append(statuses, WaveVMStatus{
				SourceVMID:       m.SourceVMID,
				ProjectVMID:      m.ProjectVMID,
				MembershipStatus: m.MembershipStatus,
				LifecycleState:   vv.State,
				MigrationStatus:  vv.MigrationStatus,
				Readiness:        vv.Readiness,
			})
			counts.Total++
			if m.MembershipStatus == "LOCKED_COMPLETED" {
				counts.LockedCompleted++
			}
			switch {
			case strings.EqualFold(vv.Readiness, "READY"):
				counts.Ready++
			case strings.Contains(strings.ToUpper(vv.State), "FAILED") || strings.EqualFold(vv.MigrationStatus, "FAILED"):
				counts.Failed++
			case isVMRunning(vm):
				counts.Running++
			default:
				counts.Planned++
			}
		}
		out = append(out, WaveView{
			WaveID:      w.ID,
			WavePlanID:  w.WavePlanID,
			Name:        w.Name,
			Sequence:    w.Sequence,
			State:       w.State,
			WindowStart: w.WindowStart,
			WindowEnd:   w.WindowEnd,
			Concurrency: w.Concurrency,
			VMs:         statuses,
			Counts:      counts,
		})
	}
	return out, nil
}

func extractMappingReadiness(raw []byte) map[string]string {
	out := map[string]string{}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return out
	}
	// Format 1: {"readiness": [{"resource_id": "vm-01", "status": "READY"}]} (agents/stages.go & agents/hyperv.go)
	if arr, ok := obj["readiness"].([]any); ok {
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			id, _ := m["resource_id"].(string)
			if id == "" {
				id, _ = m["source_vm_id"].(string)
			}
			status, _ := m["status"].(string)
			if status == "" {
				status, _ = m["readiness"].(string)
			}
			if id != "" && status != "" {
				out[id] = strings.ToUpper(strings.TrimSpace(status))
			}
		}
	}
	// Format 2: {"mappings": [{"source_vm_id": "vm-01", "readiness": "READY"}]}
	for _, key := range []string{"vm_mappings", "mappings"} {
		if arr, ok := obj[key].([]any); ok {
			for _, item := range arr {
				m, ok := item.(map[string]any)
				if !ok {
					continue
				}
				id, _ := m["source_vm_id"].(string)
				if id == "" {
					id, _ = m["resource_id"].(string)
				}
				status, _ := m["readiness"].(string)
				if id != "" && status != "" {
					out[id] = strings.ToUpper(strings.TrimSpace(status))
				}
			}
		}
	}
	// Format 3: {"readiness_by_vm": {"vm-01": "READY"}}
	if mp, ok := obj["readiness_by_vm"].(map[string]any); ok {
		for k, v := range mp {
			if s, ok := v.(string); ok && s != "" {
				out[k] = strings.ToUpper(strings.TrimSpace(s))
			}
		}
	}
	return out
}

func extractDiscoveryDependencies(raw []byte) []waveplanner.DependencyEdge {
	var out []waveplanner.DependencyEdge
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return out
	}
	parseArr := func(v any) {
		arr, ok := v.([]any)
		if !ok {
			return
		}
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			from, _ := m["from"].(string)
			if from == "" {
				from, _ = m["source_vm_id"].(string)
			}
			to, _ := m["to"].(string)
			if to == "" {
				to, _ = m["target_vm_id"].(string)
			}
			if from != "" && to != "" && from != to {
				out = append(out, waveplanner.DependencyEdge{From: from, To: to})
			}
		}
	}
	parseArr(obj["dependencies"])
	parseArr(obj["communication_pairs"])
	if inv, ok := obj["inventory"].(map[string]any); ok {
		parseArr(inv["dependencies"])
		parseArr(inv["communication_pairs"])
	}
	return out
}
