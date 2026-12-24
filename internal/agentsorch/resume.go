package agentsorch

import (
	"context"
	"fmt"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

const profileMappingLeaseTTL = 3 * time.Minute

// ResumeStep is one stage action in a resume plan/execute walk.
type ResumeStep struct {
	Stage   string `json:"stage"`
	Action  string `json:"action"`
	Detail  string `json:"detail,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
}

// ResumeReport is the plan or execute result for POST /resume.
type ResumeReport struct {
	ProjectID string       `json:"project_id"`
	PlanOnly  bool         `json:"plan_only"`
	Steps     []ResumeStep `json:"steps"`
}

func (o *Orchestrator) acquireProfileMappingTask(ctx context.Context, tenantID, projectID, stageID string, fencing int64) error {
	exp := o.now().Add(profileMappingLeaseTTL)
	if existing, err := o.Store.GetTaskByStage(ctx, tenantID, projectID, stageID); err == nil && existing.State == store.TaskRunning {
		existing.LeaseOwner = "orchestration-api"
		existing.LeaseExpiresAt = &exp
		existing.FencingToken = fencing
		return o.Store.UpdateTask(ctx, existing)
	}
	t := store.Task{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: stageID,
		State: store.TaskRunning, LeaseOwner: "orchestration-api", LeaseExpiresAt: &exp, FencingToken: fencing,
	}
	return o.Store.CreateTask(ctx, t)
}

func (o *Orchestrator) completeProfileMappingTask(ctx context.Context, tenantID, projectID, stageID string) error {
	t, err := o.Store.GetTaskByStage(ctx, tenantID, projectID, stageID)
	if err != nil {
		return nil
	}
	t.State = store.TaskCompleted
	t.LeaseOwner = ""
	t.LeaseExpiresAt = nil
	return o.Store.UpdateTask(ctx, t)
}

// SweepExpiredLeases marks expired RUNNING leases as INTERRUPTED and resets stages to READY.
func (o *Orchestrator) SweepExpiredLeases(ctx context.Context) (int, error) {
	expired, err := o.Store.ListExpiredLeases(ctx, o.now())
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range expired {
		t.State = store.TaskInterrupted
		t.FencingToken++
		t.LeaseOwner = ""
		t.LeaseExpiresAt = nil
		_ = o.Store.UpdateTask(ctx, t)

		// Find stage type by scanning known stages for this project.
		for _, stageType := range []string{stageagent.StageDiscovery, stageagent.StageSourceDesign, stageagent.StageProfileMapping, stageagent.StageTargetDesign} {
			st, err := o.Store.GetStage(ctx, t.TenantID, t.ProjectID, stageType)
			if err != nil || st.ID != t.StageID {
				continue
			}
			if st.State == store.StageRunning {
				if st.CurrentExecutionID != "" {
					if exec, err := o.Store.GetExecution(ctx, t.TenantID, st.CurrentExecutionID); err == nil && exec.State == store.ExecRunning {
						exec.State = store.ExecInterrupted
						exec.CompletedAt = o.now()
						_ = o.Store.UpdateExecution(ctx, exec)
					}
				}
				st.State = store.StageReady
				_ = o.Store.UpdateStage(ctx, t.TenantID, st, st.StateVersion)
			}
			_ = o.audit(ctx, t.TenantID, t.ProjectID, "system", "LEASE_EXPIRED", map[string]any{
				"task_id": t.ID, "stage": stageType, "fencing_token": t.FencingToken,
			})
			n++
			break
		}
	}
	return n, nil
}

// StartLeaseSweeper runs SweepExpiredLeases periodically until ctx is done.
func (o *Orchestrator) StartLeaseSweeper(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = 30 * time.Second
	}
	go func() {
		_, _ = o.SweepExpiredLeases(ctx)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_, _ = o.SweepExpiredLeases(ctx)
			}
		}
	}()
}

// ResumeProject walks Discovery → Source Design → Profile Mapping → Target Design; plan=true returns steps only.
func (o *Orchestrator) ResumeProject(ctx context.Context, tenantID, projectID, actorID string, planOnly bool) (ResumeReport, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return ResumeReport{}, err
	}
	report := ResumeReport{ProjectID: projectID, PlanOnly: planOnly, Steps: []ResumeStep{}}
	order := []string{stageagent.StageDiscovery, stageagent.StageSourceDesign, stageagent.StageProfileMapping, stageagent.StageTargetDesign}
	if routes, err := o.ListFailureRoutes(ctx, tenantID, projectID); err == nil && len(routes) > 0 {
		responsible := routes[len(routes)-1].ResponsibleStage
		for i, stageType := range order {
			if stageType == responsible {
				order = order[i:]
				report.Steps = append(report.Steps, ResumeStep{
					Stage: stageType, Action: "ROUTED_FAILURE",
					Detail:  "resume from responsible stage " + responsible + "; earlier completed stages are preserved",
					Skipped: true,
				})
				break
			}
		}
	}

	for _, stageType := range order {
		st, err := o.Store.GetStage(ctx, tenantID, projectID, stageType)
		if err != nil {
			return report, err
		}
		step := ResumeStep{Stage: stageType}

		switch st.State {
		case store.StageCompleted:
			if err := o.verifyStageDigest(ctx, tenantID, projectID, stageType, st); err != nil {
				step.Action = "RECOVERY_REQUIRED"
				step.Detail = err.Error()
				report.Steps = append(report.Steps, step)
				if !planOnly {
					st.State = store.StageRecoveryRequired
					_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
					_ = o.Store.UpdateProjectStatus(ctx, tenantID, projectID, store.ProjectRecoveryRequired)
					esc := store.EngineeringEscalation{
						ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, SourceStage: stageType,
						Category: "DIGEST_MISMATCH", Description: err.Error(), AssignedEngineeringRole: store.RoleEngineer,
						Status: store.EscalationOpen, AffectedResourceIDs: store.MustJSON([]string{}), EvidenceRefs: store.MustJSON([]string{}),
					}
					_ = o.Store.CreateEscalation(ctx, esc)
				}
				return report, nil
			}
			step.Action = "VERIFY_DIGEST"
			step.Skipped = true
			step.Detail = "COMPLETED; digests ok — not re-executed"
			report.Steps = append(report.Steps, step)
			continue

		case store.StageAwaitingInput, store.StageAwaitingApproval, store.StageBlockedEscalation:
			step.Action = "WAIT"
			step.Detail = st.State
			report.Steps = append(report.Steps, step)
			return report, nil

		case store.StageRunning, store.StageReady, store.StageFailed, store.StageValidationFailed, store.StageNotStarted, store.StageOutputSubmitted:
			if stageType == stageagent.StageProfileMapping || stageType == stageagent.StageTargetDesign {
				if st.State == store.StageRunning {
					if st.CurrentExecutionID != "" {
						if exec, err := o.Store.GetExecution(ctx, tenantID, st.CurrentExecutionID); err == nil {
							if exec.State == store.ExecCompleted && exec.OutputArtifactID != "" {
								step.Action = "WAIT_VALIDATION"
								step.Detail = "result present; operator should re-validate via run if needed"
								report.Steps = append(report.Steps, step)
								return report, nil
							}
							if exec.State == store.ExecRunning {
								exec.State = store.ExecInterrupted
								exec.CompletedAt = o.now()
								_ = o.Store.UpdateExecution(ctx, exec)
							}
						}
					}
					if !planOnly {
						st.State = store.StageReady
						_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
					}
				}
				step.Action = "RUN"
				step.Detail = stageagent.TriggerResume
				report.Steps = append(report.Steps, step)
				if !planOnly {
					if st.State != store.StageReady && st.State != store.StageFailed && st.State != store.StageValidationFailed && st.State != store.StageCompleted {
						st.State = store.StageReady
						_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
					}
					var runErr error
					if stageType == stageagent.StageProfileMapping {
						_, runErr = o.RunProfileMapping(ctx, tenantID, projectID, stageagent.TriggerResume, actorID, 0)
					} else {
						_, runErr = o.RunTargetDesign(ctx, tenantID, projectID, stageagent.TriggerResume, actorID, 0)
					}
					if runErr != nil {
						step.Detail = runErr.Error()
						report.Steps[len(report.Steps)-1] = step
						return report, runErr
					}
				}
				return report, nil
			}
			step.Action = "WAIT_UPSTREAM"
			step.Detail = fmt.Sprintf("%s is %s (resume runner not invoked)", stageType, st.State)
			report.Steps = append(report.Steps, step)
			return report, nil

		default:
			step.Action = "WAIT"
			step.Detail = st.State
			report.Steps = append(report.Steps, step)
			return report, nil
		}
	}
	return report, nil
}

func (o *Orchestrator) verifyStageDigest(ctx context.Context, tenantID, projectID, stageType string, st store.Stage) error {
	if st.AcceptedOutputArtifactID == "" {
		return fmt.Errorf("completed stage %s missing accepted output", stageType)
	}
	art, err := o.Store.GetArtifact(ctx, tenantID, st.AcceptedOutputArtifactID)
	if err != nil {
		return err
	}
	handoffs, err := o.Store.ListHandoffs(ctx, tenantID, projectID)
	if err != nil {
		return err
	}
	for _, h := range handoffs {
		if h.FromStage == stageType && h.Status == store.HandoffActive {
			if h.ArtifactID != art.ID || h.SHA256 != art.SHA256 {
				return fmt.Errorf("VERIFY_DIGEST mismatch for %s", stageType)
			}
			return nil
		}
	}
	// Discovery may complete without a downstream handoff in some fixtures — SHA self-check.
	if art.SHA256 == "" {
		return fmt.Errorf("empty sha for %s", stageType)
	}
	return nil
}

// DecideEscalation applies an engineer decision to a Profile Mapping escalation.
func (o *Orchestrator) DecideEscalation(ctx context.Context, tenantID, projectID, escalationID, decision, actorID, comment string, patch map[string]any) error {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return err
	}
	esc, err := o.Store.GetEscalation(ctx, tenantID, escalationID)
	if err != nil {
		return err
	}
	if esc.ProjectID != projectID {
		return store.ErrNotFound
	}
	if esc.Status != store.EscalationOpen && esc.Status != store.EscalationNeedsInformation {
		return store.ErrConflict
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, esc.SourceStage)
	if err != nil {
		return err
	}

	switch decision {
	case "RESOLVE":
		baseVer := 1
		if st.LatestInputArtifactID != "" {
			if latest, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
				baseVer = latest.Version
			}
		}
		if patch == nil {
			patch = map[string]any{}
		}
		switch esc.SourceStage {
		case stageagent.StageProfileMapping:
			_, err = o.EditProfileMappingInput(ctx, tenantID, projectID, st.StateVersion, baseVer, patch, "ENGINEER_RESOLUTION", actorID, true)
		case stageagent.StageTargetDesign:
			_, err = o.EditTargetDesignInput(ctx, tenantID, projectID, st.StateVersion, baseVer, patch, "ENGINEER_RESOLUTION", actorID, true)
		default:
			return store.ErrInvalid
		}
		if err != nil {
			return err
		}
		esc.Status = store.EscalationResolved
		if comment != "" {
			esc.Description = esc.Description + " | " + comment
		}
		_ = o.Store.UpdateEscalation(ctx, esc)
		_ = o.Store.UpdateProjectStatus(ctx, tenantID, projectID, store.ProjectInProgress)
		_ = o.audit(ctx, tenantID, projectID, actorID, "ESCALATION_RESOLVED", map[string]any{"escalation_id": escalationID})
		return nil

	case "NEEDS_INFORMATION":
		esc.Status = store.EscalationNeedsInformation
		_ = o.Store.UpdateEscalation(ctx, esc)
		st.State = store.StageAwaitingInput
		st.PauseReason = store.DecisionKindMissingInfo
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		schemaProps := map[string]any{
			"facts":   map[string]any{"type": "array"},
			"choices": map[string]any{"type": "array"},
		}
		prompt := "Engineer needs additional source facts or intent choices"
		if esc.SourceStage == stageagent.StageTargetDesign {
			schemaProps = map[string]any{"requirements": map[string]any{"type": "object"}}
			prompt = "Engineer needs updated target design requirements"
		}
		d := store.StageDecision{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageID: st.ID,
			Kind: store.DecisionKindMissingInfo, Code: "engineer_needs_information",
			Prompt: comment,
			AnswerSchema: store.MustJSON(map[string]any{
				"type": "object", "properties": schemaProps,
			}),
			ResolvableBy: stageagent.ResolvableOperator, Status: store.DecisionOpen,
		}
		if d.Prompt == "" {
			d.Prompt = prompt
		}
		_ = o.Store.CreateDecision(ctx, d)
		_ = o.audit(ctx, tenantID, projectID, actorID, "ESCALATION_NEEDS_INFORMATION", map[string]any{"escalation_id": escalationID, "decision_id": d.ID})
		return nil

	case "REJECT":
		esc.Status = store.EscalationRejected
		_ = o.Store.UpdateEscalation(ctx, esc)
		st.State = store.StageFailed
		_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		_ = o.Store.UpdateProjectStatus(ctx, tenantID, projectID, store.ProjectFailed)
		_ = o.audit(ctx, tenantID, projectID, actorID, "ESCALATION_REJECTED", map[string]any{"escalation_id": escalationID})
		return nil

	default:
		return store.ErrInvalid
	}
}
