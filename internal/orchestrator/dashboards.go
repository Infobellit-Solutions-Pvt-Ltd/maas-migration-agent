package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/waveplanner"
)

// WaveControlsView tells the console which wave actions are valid in the current state (§9.4).
type WaveControlsView struct {
	CanStart  bool `json:"can_start"`
	CanPause  bool `json:"can_pause"`
	CanResume bool `json:"can_resume"`
	CanStop   bool `json:"can_stop"`
}

// WaveDashboardItem is one wave row in GET /v1/projects/{id}/dashboards/waves (§9.1).
type WaveDashboardItem struct {
	WaveID      string           `json:"wave_id"`
	WavePlanID  string           `json:"wave_plan_id"`
	Name        string           `json:"name"`
	Sequence    int              `json:"sequence"`
	WindowStart *time.Time       `json:"window_start,omitempty"`
	WindowEnd   *time.Time       `json:"window_end,omitempty"`
	State       string           `json:"state"`
	Concurrency int              `json:"concurrency"`
	Counts      WaveVMCounts     `json:"counts"`
	Controls    WaveControlsView `json:"controls"`
}

// WaveDashboardView is GET /v1/projects/{id}/dashboards/waves.
type WaveDashboardView struct {
	ProjectID          string                  `json:"project_id"`
	MigrationPath      string                  `json:"migration_path"`
	Concurrency        int                     `json:"concurrency"`
	PlanID             string                  `json:"plan_id,omitempty"`
	PlanVersion        int                     `json:"plan_version,omitempty"`
	PlanStatus         string                  `json:"plan_status,omitempty"`
	CanApprovePlan     bool                    `json:"can_approve_plan"`
	Waves              []WaveDashboardItem     `json:"waves"`
	BlockedVMs         []waveplanner.BlockedVM `json:"blocked_vms"`
	OpenExceptionCount int                     `json:"open_exception_count"`
}

// VMDashboardItem is one VM row in GET /v1/projects/{id}/dashboards/vms (§9.2).
type VMDashboardItem struct {
	SourceVMID         string `json:"source_vm_id"`
	ProjectVMID        string `json:"project_vm_id"`
	MigrationPath      string `json:"migration_path"`
	WaveID             string `json:"wave_id,omitempty"`
	WaveName           string `json:"wave_name,omitempty"`
	MembershipStatus   string `json:"membership_status,omitempty"`
	MigrationStatus    string `json:"migration_status"`
	MonitoringStatus   string `json:"monitoring_status"`
	Readiness          string `json:"readiness"`
	CurrentEngineStage string `json:"current_engine_stage,omitempty"`
	LastDiagnosisRef   string `json:"last_diagnosis_ref,omitempty"`
	ReadinessReportRef string `json:"readiness_report_ref,omitempty"`
	RecoveryOutcomeRef string `json:"recovery_outcome_ref,omitempty"`
	CanRetry           bool   `json:"can_retry"`
	OpenExceptionCount int    `json:"open_exception_count"`
}

// VMDashboardView is GET /v1/projects/{id}/dashboards/vms.
type VMDashboardView struct {
	ProjectID     string            `json:"project_id"`
	MigrationPath string            `json:"migration_path"`
	VMs           []VMDashboardItem `json:"vms"`
}

// ExceptionInboxView is GET /v1/projects/{id}/exceptions (§9.3).
type ExceptionInboxView struct {
	ProjectID   string          `json:"project_id"`
	OpenCount   int             `json:"open_count"`
	RoutedCount int             `json:"routed_count"`
	Exceptions  []ExceptionView `json:"exceptions"`
}

// GetWaveDashboard builds the §9.1 wave dashboard with state-gated control flags.
func (o *Orchestrator) GetWaveDashboard(ctx context.Context, actor Actor, projectID string) (WaveDashboardView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return WaveDashboardView{}, err
	}
	if err := requireRead(actor); err != nil {
		return WaveDashboardView{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return WaveDashboardView{}, err
	}
	conc := project.Concurrency
	if conc < 1 {
		conc = 1
	}
	out := WaveDashboardView{
		ProjectID:     project.ID,
		MigrationPath: project.MigrationPath,
		Concurrency:   conc,
		Waves:         []WaveDashboardItem{},
		BlockedVMs:    []waveplanner.BlockedVM{},
	}

	plan, err := o.store.GetLatestWavePlan(ctx, actor.TenantID, project.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return WaveDashboardView{}, wrapStore(err)
	}
	if err == nil {
		out.PlanID = plan.ID
		out.PlanVersion = plan.PlanVersion
		out.PlanStatus = plan.Status
		out.CanApprovePlan = plan.Status == "PENDING_APPROVAL"
		if art, aerr := o.store.GetArtifact(ctx, actor.TenantID, project.ID, plan.ArtifactID); aerr == nil {
			var doc waveplanner.WavePlanDoc
			if json.Unmarshal(art.PayloadBytes, &doc) == nil && doc.BlockedVMs != nil {
				out.BlockedVMs = doc.BlockedVMs
			}
		}
		planID := project.ApprovedWavePlanID
		if planID == "" {
			planID = plan.ID
		}
		waves, err := o.store.ListWaves(ctx, actor.TenantID, project.ID, planID)
		if err != nil {
			return WaveDashboardView{}, wrapStore(err)
		}
		waveViews, err := o.buildWaveViews(ctx, actor.TenantID, project.ID, vms, waves)
		if err != nil {
			return WaveDashboardView{}, err
		}
		anyRunning := false
		for _, wv := range waveViews {
			if wv.State == waveStateRunning {
				anyRunning = true
				break
			}
		}
		planApproved := project.ApprovedWavePlanID != "" && planID == project.ApprovedWavePlanID
		for i, wv := range waveViews {
			priorCompleted := true
			for j := 0; j < i; j++ {
				if waveViews[j].State != waveStateCompleted {
					priorCompleted = false
					break
				}
			}
			ctrl := WaveControlsView{
				CanStart:  planApproved && !anyRunning && priorCompleted && (wv.State == waveStateReady || wv.State == waveStatePlanned || wv.State == waveStateStopped),
				CanPause:  wv.State == waveStateRunning,
				CanResume: !anyRunning && wv.State == waveStatePaused,
				CanStop:   wv.State == waveStateRunning || wv.State == waveStatePaused,
			}
			out.Waves = append(out.Waves, WaveDashboardItem{
				WaveID:      wv.WaveID,
				WavePlanID:  wv.WavePlanID,
				Name:        wv.Name,
				Sequence:    wv.Sequence,
				WindowStart: wv.WindowStart,
				WindowEnd:   wv.WindowEnd,
				State:       wv.State,
				Concurrency: wv.Concurrency,
				Counts:      wv.Counts,
				Controls:    ctrl,
			})
		}
	}

	if exs, err := o.store.ListExceptions(ctx, actor.TenantID, project.ID); err == nil {
		for _, ex := range exs {
			if ex.Status != "RESOLVED" {
				out.OpenExceptionCount++
			}
		}
	}
	return out, nil
}

// GetVMDashboard builds the §9.2 per-VM dashboard.
func (o *Orchestrator) GetVMDashboard(ctx context.Context, actor Actor, projectID string) (VMDashboardView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return VMDashboardView{}, err
	}
	if err := requireRead(actor); err != nil {
		return VMDashboardView{}, err
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return VMDashboardView{}, err
	}

	waveNameByID := map[string]string{}
	waveStateByID := map[string]string{}
	membershipByVM := map[string]string{}
	planID := project.ApprovedWavePlanID
	if planID == "" {
		if latest, lerr := o.store.GetLatestWavePlan(ctx, actor.TenantID, project.ID); lerr == nil {
			planID = latest.ID
		}
	}
	if planID != "" {
		if waves, werr := o.store.ListWaves(ctx, actor.TenantID, project.ID, planID); werr == nil {
			for _, w := range waves {
				waveNameByID[w.ID] = w.Name
				waveStateByID[w.ID] = w.State
				if members, merr := o.store.ListWaveVMs(ctx, actor.TenantID, project.ID, w.ID); merr == nil {
					for _, m := range members {
						membershipByVM[m.SourceVMID] = m.MembershipStatus
					}
				}
			}
		}
	}

	openExByVM := map[string]int{}
	if exs, err := o.store.ListExceptions(ctx, actor.TenantID, project.ID); err == nil {
		for _, ex := range exs {
			if ex.Status != "RESOLVED" && ex.SourceVMID != "" {
				openExByVM[ex.SourceVMID]++
			}
		}
	}

	items := make([]VMDashboardItem, 0, len(vms))
	for _, vm := range vms {
		vv := vmView(vm)
		engineStage := vm.RsyncStage
		if engineStage == "" && project.MigrationPath == pathVMwareToHyperV && (vm.TargetHyperVVMID != "" || vm.LastDiagnosisRef != "") {
			engineStage = "starwind_migrate"
		}
		failed := strings.Contains(strings.ToUpper(vv.State), "FAILED") ||
			strings.EqualFold(vv.MigrationStatus, "FAILED") ||
			strings.EqualFold(vv.Readiness, "NOT_READY")
		waveAllows := vm.WaveID == "" || waveStateByID[vm.WaveID] == waveStateRunning
		canRetry := failed && !strings.EqualFold(vv.Readiness, "READY") && vm.LastDiagnosisRef != "" && waveAllows

		items = append(items, VMDashboardItem{
			SourceVMID:         vm.SourceVMID,
			ProjectVMID:        vm.ID,
			MigrationPath:      project.MigrationPath,
			WaveID:             vm.WaveID,
			WaveName:           waveNameByID[vm.WaveID],
			MembershipStatus:   membershipByVM[vm.SourceVMID],
			MigrationStatus:    vv.MigrationStatus,
			MonitoringStatus:   vv.MonitoringStatus,
			Readiness:          vv.Readiness,
			CurrentEngineStage: engineStage,
			LastDiagnosisRef:   vm.LastDiagnosisRef,
			ReadinessReportRef: vm.ReadinessReportRef,
			RecoveryOutcomeRef: vm.RecoveryOutcomeRef,
			CanRetry:           canRetry,
			OpenExceptionCount: openExByVM[vm.SourceVMID],
		})
	}
	return VMDashboardView{
		ProjectID:     project.ID,
		MigrationPath: project.MigrationPath,
		VMs:           items,
	}, nil
}

// ListExceptions returns the §9.3 unified exception inbox (persisted exceptions + blocked wave VMs).
func (o *Orchestrator) ListExceptions(ctx context.Context, actor Actor, projectID string) (ExceptionInboxView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ExceptionInboxView{}, err
	}
	if err := requireRead(actor); err != nil {
		return ExceptionInboxView{}, err
	}
	project, _, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return ExceptionInboxView{}, err
	}
	rows, err := o.store.ListExceptions(ctx, actor.TenantID, project.ID)
	if err != nil {
		return ExceptionInboxView{}, wrapStore(err)
	}
	out := ExceptionInboxView{
		ProjectID:  project.ID,
		Exceptions: make([]ExceptionView, 0, len(rows)),
	}
	for _, r := range rows {
		ev := exceptionView(r)
		out.Exceptions = append(out.Exceptions, ev)
		switch r.Status {
		case "OPEN":
			out.OpenCount++
		case "ROUTED":
			out.RoutedCount++
		}
	}
	return out, nil
}
