package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/notify"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// SetNotifier attaches the notification service used for outbox enqueue.
func (o *Orchestrator) SetNotifier(n *notify.Service) {
	if o != nil {
		o.notify = n
	}
}

// Notifier returns the attached notification service (may be nil).
func (o *Orchestrator) Notifier() *notify.Service {
	if o == nil {
		return nil
	}
	return o.notify
}

func (o *Orchestrator) enqueueNotify(ctx context.Context, tx *store.Store, e notify.Event) {
	if o == nil || o.notify == nil {
		return
	}
	_ = o.notify.Enqueue(ctx, tx, e)
}

func (o *Orchestrator) enqueueStageFailed(ctx context.Context, tx *store.Store, project store.Project, stageType string, exec store.Execution, summary string) {
	o.enqueueNotify(ctx, tx, notify.Event{
		Type:         notify.EventStageExecutionFailed,
		TenantID:     project.TenantID,
		ProjectID:    project.ID,
		ProjectName:  project.Name,
		Stage:        stageType,
		ExecutionID:  exec.ID,
		AttemptNo:    exec.AttemptNo,
		Description:  "agent execution failed",
		ErrorSummary: summary,
		OccurredAt:   o.now(),
	})
}

func (o *Orchestrator) enqueueValidationFailed(ctx context.Context, tx *store.Store, project store.Project, stageType string, exec store.Execution, reason string) {
	o.enqueueNotify(ctx, tx, notify.Event{
		Type:         notify.EventValidationFailed,
		TenantID:     project.TenantID,
		ProjectID:    project.ID,
		ProjectName:  project.Name,
		Stage:        stageType,
		ExecutionID:  exec.ID,
		AttemptNo:    exec.AttemptNo,
		Description:  "stage validation failed",
		ErrorSummary: reason,
		OccurredAt:   o.now(),
	})
}

func (o *Orchestrator) enqueueGuidedApproval(ctx context.Context, tx *store.Store, project store.Project, stageType string, exec store.Execution) {
	o.enqueueNotify(ctx, tx, notify.Event{
		Type:        notify.EventGuidedApprovalRequired,
		TenantID:    project.TenantID,
		ProjectID:   project.ID,
		ProjectName: project.Name,
		Stage:       stageType,
		ExecutionID: exec.ID,
		AttemptNo:   exec.AttemptNo,
		Description: "guided stage approval required",
		OccurredAt:  o.now(),
	})
}

func (o *Orchestrator) enqueueEngineerDecision(ctx context.Context, tx *store.Store, project store.Project, stageType, escalationID, handoffArtifactID, reason string, exec store.Execution) {
	o.enqueueNotify(ctx, tx, notify.Event{
		Type:              notify.EventEngineerDecisionRequired,
		AssociatedEvents:  []string{notify.AssociatedEngineerHandoffCreated},
		TenantID:          project.TenantID,
		ProjectID:         project.ID,
		ProjectName:       project.Name,
		Stage:             stageType,
		ExecutionID:       exec.ID,
		AttemptNo:         exec.AttemptNo,
		EscalationID:      escalationID,
		HandoffArtifactID: handoffArtifactID,
		Description:       reason,
		ErrorSummary:      reason,
		OccurredAt:        o.now(),
	})
}

func (o *Orchestrator) enqueueManualIntervention(ctx context.Context, tx *store.Store, project store.Project, stageType, escalationID, reason string) {
	o.enqueueNotify(ctx, tx, notify.Event{
		Type:         notify.EventManualInterventionRequired,
		TenantID:     project.TenantID,
		ProjectID:    project.ID,
		ProjectName:  project.Name,
		Stage:        stageType,
		EscalationID: escalationID,
		Description:  "engineer requested more information",
		ErrorSummary: reason,
		OccurredAt:   o.now(),
	})
}

func errorSummaryFromExec(exec store.Execution) string {
	if len(exec.Error) == 0 {
		return "agent execution failed"
	}
	var m map[string]string
	if err := json.Unmarshal(exec.Error, &m); err == nil {
		if msg := strings.TrimSpace(m["message"]); msg != "" {
			return msg
		}
	}
	return "agent execution failed"
}
