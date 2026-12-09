package orchestrator

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// RetryStage resets a FAILED or VALIDATION_FAILED stage to READY and starts a new attempt.
func (o *Orchestrator) RetryStage(ctx context.Context, actor Actor, projectID, stagePath, traceID string) (StartResult, error) {
	stageType, err := parseStage(stagePath)
	if err != nil {
		return StartResult{}, err
	}
	actor, err = bindActor(actor)
	if err != nil {
		return StartResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return StartResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return StartResult{}, err
	}
	if err := o.reconcileInterrupted(ctx, actor, projectID); err != nil {
		return StartResult{}, err
	}
	project, _, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return StartResult{}, err
	}
	if project.Status == statusBlockedEscalation {
		return StartResult{}, errConflict("project is blocked on engineering escalation", ErrorDetail{Field: "status", Issue: statusBlockedEscalation})
	}
	st := stageByType(stages, stageType)
	if st.ID == "" {
		return StartResult{}, errNotFound("stage not found")
	}
	if st.State != stateFailed && st.State != stateValidationFailed {
		return StartResult{}, errConflict("stage is not retryable", ErrorDetail{Field: "stage", Issue: st.State})
	}
	st.State = stateReady
	st.CurrentExecutionID = nil
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateStage(ctx, st); err != nil {
			return err
		}
		if project.Status == statusFailed {
			if err := tx.UpdateProjectStatus(ctx, actor.TenantID, project.ID, statusInProgress); err != nil {
				return err
			}
		}
		return o.audit(ctx, tx, actor, project.ID, "STAGE_RETRY_PREPARED", st.ID, stageType, nil)
	}); err != nil {
		return StartResult{}, err
	}
	return o.startStage(ctx, actor, projectID, stageType, traceID, true, triggerRetry)
}

// Resume builds a resume plan and optionally applies START/RETRY actions.
func (o *Orchestrator) Resume(ctx context.Context, actor Actor, projectID string, apply bool) (ResumePlan, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ResumePlan{}, err
	}
	if err := requireOperate(actor); err != nil {
		return ResumePlan{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return ResumePlan{}, err
	}
	if err := o.reconcileInterrupted(ctx, actor, projectID); err != nil {
		return ResumePlan{}, err
	}
	project, _, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return ResumePlan{}, err
	}
	plan := ResumePlan{Actions: make([]ResumeAction, 0, len(stages)), Applied: apply}
	for _, st := range orderedStages(stages) {
		switch st.State {
		case stateCompleted:
			detail := "artifact present"
			if st.AcceptedOutputArtifactID == nil {
				detail = "missing accepted artifact"
				plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "RECOVERY_REQUIRED", Detail: detail})
				if plan.ResumeFromStage == "" {
					plan.ResumeFromStage = st.StageType
				}
				continue
			}
			if _, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, *st.AcceptedOutputArtifactID); err != nil {
				plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "RECOVERY_REQUIRED", Detail: "accepted artifact missing"})
				if plan.ResumeFromStage == "" {
					plan.ResumeFromStage = st.StageType
				}
				continue
			}
			plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "VERIFY_DIGEST", Detail: detail})
		case stateReady:
			if plan.ResumeFromStage == "" {
				plan.ResumeFromStage = st.StageType
			}
			plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "START", Detail: "stage is READY"})
			if apply && project.Status != statusBlockedEscalation && project.Status != statusFailed {
				if _, err := o.startStage(ctx, actor, projectID, st.StageType, uuid.NewString(), true, triggerResume); err != nil {
					return plan, err
				}
			}
			return plan, nil
		case stateFailed, stateValidationFailed:
			if plan.ResumeFromStage == "" {
				plan.ResumeFromStage = st.StageType
			}
			plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "RETRY", Detail: st.State})
			if apply {
				if _, err := o.RetryStage(ctx, actor, projectID, stagePathOf(st.StageType), uuid.NewString()); err != nil {
					return plan, err
				}
			}
			return plan, nil
		case stateAwaitingApproval:
			if plan.ResumeFromStage == "" {
				plan.ResumeFromStage = st.StageType
			}
			plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "WAIT_APPROVAL", Detail: "Guided stage approval required"})
			return plan, nil
		case stateBlockedEscalation:
			if plan.ResumeFromStage == "" {
				plan.ResumeFromStage = st.StageType
			}
			plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "WAIT_ESCALATION", Detail: "engineering escalation open"})
			return plan, nil
		case stateRunning:
			if plan.ResumeFromStage == "" {
				plan.ResumeFromStage = st.StageType
			}
			plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "WAIT_RUNNING", Detail: "execution still marked RUNNING"})
			return plan, nil
		case stateNotStarted:
			continue
		default:
			if plan.ResumeFromStage == "" {
				plan.ResumeFromStage = st.StageType
			}
			plan.Actions = append(plan.Actions, ResumeAction{Stage: st.StageType, Action: "WAIT", Detail: st.State})
			return plan, nil
		}
	}
	return plan, nil
}

func stagePathOf(stageType string) string {
	for path, stage := range pathToStage {
		if stage == stageType {
			return path
		}
	}
	return ""
}

// reconcileInterrupted marks stuck RUNNING executions as FAILED so operators can retry.
func (o *Orchestrator) reconcileInterrupted(ctx context.Context, actor Actor, projectID string) error {
	project, _, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return err
	}
	for _, st := range stages {
		if st.State != stateRunning || st.CurrentExecutionID == nil {
			continue
		}
		exec, err := o.store.GetExecution(ctx, actor.TenantID, *st.CurrentExecutionID)
		if err != nil {
			return wrapStore(err)
		}
		if exec.CompletedAt != nil || exec.State != stateRunning {
			continue
		}
		completed := o.now()
		exec.CompletedAt = &completed
		exec.State = stateFailed
		outcome := outcomeFailed
		exec.Outcome = &outcome
		category := "INTERRUPTED"
		exec.FailureCategory = &category
		raw, _ := json.Marshal(map[string]string{"message": "execution interrupted; process restarted or abandoned"})
		exec.Error = raw
		st.State = stateFailed
		if err := o.store.InTx(ctx, func(tx *store.Store) error {
			if err := tx.UpdateExecution(ctx, exec); err != nil {
				return err
			}
			if err := tx.UpdateStage(ctx, st); err != nil {
				return err
			}
			if project.Status == statusInProgress || project.Status == statusCreated {
				if err := tx.UpdateProjectStatus(ctx, actor.TenantID, project.ID, statusFailed); err != nil {
					return err
				}
			}
			return o.audit(ctx, tx, actor, project.ID, "EXECUTION_INTERRUPTED", exec.ID, st.StageType, nil)
		}); err != nil {
			return err
		}
	}
	return nil
}
