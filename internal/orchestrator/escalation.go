package orchestrator

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

func (o *Orchestrator) referUnsupported(ctx context.Context, actor Actor, project store.Project, st store.Stage, exec store.Execution, artifact store.Artifact, report validationReport, result ResultEnvelope) (StartResult, error) {
	reason := "unsupported change requires engineer referral"
	for _, level := range report.Levels {
		if level.Level == "INVARIANTS" && level.Reason != "" {
			reason = level.Reason
			break
		}
	}
	resources := affectedResources(result.Blockers, artifact.PayloadBytes)
	escalationID := uuid.NewString()
	handoffPayload, err := json.Marshal(map[string]any{
		"schema_version": schemaEngineerHandoff,
		"project_id":     project.ID,
		"stage":          st.StageType,
		"status":         statusBlockedEscalation,
		"reason":         reason,
		"next_step":      "Provide a verified engineer resolution. Cloud changes are not applied in this slice.",
		"artifact_refs":  []string{artifact.ID, report.ValidationID},
		"escalation_id":  escalationID,
	})
	if err != nil {
		return StartResult{}, err
	}
	if containsSecret(handoffPayload) {
		return StartResult{}, errOutOfScope("engineer handoff contains secret material")
	}
	st.State = stateBlockedEscalation
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		handoff, err := tx.InsertArtifact(ctx, store.WriteArtifact{
			TenantID: actor.TenantID, ProjectID: project.ID, Kind: "engineer-handoff",
			SchemaName: schemaEngineerHandoff, Payload: handoffPayload, Origin: "ORCHESTRATOR",
			CreatedByExecutionID: &exec.ID,
		})
		if err != nil {
			return err
		}
		evidence, _ := json.Marshal([]string{artifact.ID, report.ValidationID, handoff.ID})
		if err := tx.InsertEscalation(ctx, store.Escalation{
			ID: escalationID, TenantID: actor.TenantID, ProjectID: project.ID,
			SourceStage: st.StageType, AffectedResourceIDs: resources,
			Category: "UNSUPPORTED", Description: reason, Reason: reason,
			EvidenceRefs: evidence, AssignedEngineeringRole: roleEngineer, Status: "OPEN",
		}); err != nil {
			return err
		}
		if err := tx.UpdateStage(ctx, st); err != nil {
			return err
		}
		if err := tx.UpdateProjectStatus(ctx, actor.TenantID, project.ID, statusBlockedEscalation); err != nil {
			return err
		}
		if err := o.audit(ctx, tx, actor, project.ID, "ESCALATION_OPENED", escalationID, st.StageType, checksum(handoff)); err != nil {
			return err
		}
		if err := o.audit(ctx, tx, actor, project.ID, "FAILURE_DIAGNOSED", exec.ID, "UNSUPPORTED", nil); err != nil {
			return err
		}
		o.enqueueEngineerDecision(ctx, tx, project, st.StageType, escalationID, handoff.ID, reason, exec)
		return nil
	}); err != nil {
		return StartResult{}, err
	}
	o.obs.EscalationLogged(ctx, actor.TenantID, project.ID, st.StageType, "")
	return StartResult{ExecutionID: exec.ID, AttemptNo: exec.AttemptNo, Stage: st.StageType, State: stateBlockedEscalation}, nil
}

func (o *Orchestrator) ListEscalations(ctx context.Context, actor Actor, projectID string) ([]EscalationView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return nil, err
	}
	if err := requireRead(actor); err != nil {
		return nil, err
	}
	if _, _, _, err := o.loadContext(ctx, actor, projectID); err != nil {
		return nil, err
	}
	rows, err := o.store.ListEscalations(ctx, actor.TenantID, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]EscalationView, 0, len(rows))
	for _, row := range rows {
		out = append(out, escalationView(row))
	}
	return out, nil
}

func (o *Orchestrator) DecideEscalation(ctx context.Context, actor Actor, projectID, escalationID string, req EscalationDecisionRequest) (EscalationView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return EscalationView{}, err
	}
	if err := requireEngineer(actor); err != nil {
		return EscalationView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return EscalationView{}, err
	}
	project, _, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return EscalationView{}, err
	}
	row, err := o.store.GetEscalation(ctx, actor.TenantID, project.ID, escalationID)
	if err != nil {
		return EscalationView{}, wrapStore(err)
	}
	if row.Status != "OPEN" && row.Status != "ASSIGNED" && row.Status != "UNDER_REVIEW" && row.Status != "NEEDS_INFORMATION" {
		return EscalationView{}, errConflict("escalation is already closed")
	}
	decision := strings.ToUpper(strings.TrimSpace(req.Decision))
	st := stageByType(stages, row.SourceStage)
	if st.ID == "" {
		return EscalationView{}, errNotFound("stage not found")
	}
	switch decision {
	case "RESOLVE":
		row.Status = "RESOLVED"
		row.EngineerDecision = &decision
		if res := strings.TrimSpace(req.Resolution); res != "" {
			if containsSecret([]byte(res)) {
				return EscalationView{}, errValidation("resolution contains secret material")
			}
			row.ProposedResolution = &res
		}
	case "NEEDS_INFORMATION":
		row.Status = "NEEDS_INFORMATION"
		row.EngineerDecision = &decision
	case "REJECT":
		row.Status = "REJECTED"
		row.EngineerDecision = &decision
		st.State = stateFailed
	default:
		return EscalationView{}, errValidation("decision must be RESOLVE, NEEDS_INFORMATION, or REJECT", ErrorDetail{Field: "decision", Issue: "unsupported"})
	}
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateEscalation(ctx, row); err != nil {
			return err
		}
		switch decision {
		case "RESOLVE":
			resolutionText := strings.TrimSpace(req.Resolution)
			if resolutionText == "" {
				resolutionText = "engineer resolved; operator may retry the stage"
			}
			payload, err := json.Marshal(map[string]any{
				"schema_version": schemaEngineerResolution,
				"escalation_id":  row.ID,
				"stage":          st.StageType,
				"resolution":     resolutionText,
				"note":           "Cloud changes are not applied in this slice. Operator may start or retry the stage.",
			})
			if err != nil {
				return err
			}
			if containsSecret(payload) {
				return errOutOfScope("engineer resolution contains secret material")
			}
			art, err := tx.InsertArtifact(ctx, store.WriteArtifact{
				TenantID: actor.TenantID, ProjectID: project.ID, Kind: "engineer-resolution",
				SchemaName: schemaEngineerResolution, Payload: payload, Origin: "ORCHESTRATOR",
			})
			if err != nil {
				return err
			}
			st.State = stateReady
			st.CurrentExecutionID = nil
			if err := tx.UpdateStage(ctx, st); err != nil {
				return err
			}
			if err := tx.UpdateProjectStatus(ctx, actor.TenantID, project.ID, statusInProgress); err != nil {
				return err
			}
			if err := o.audit(ctx, tx, actor, project.ID, "ESCALATION_DECIDED", row.ID, decision, checksum(art)); err != nil {
				return err
			}
			return o.audit(ctx, tx, actor, project.ID, "ESCALATION_RESOLVED", row.ID, st.StageType, checksum(art))
		case "REJECT":
			if err := tx.UpdateStage(ctx, st); err != nil {
				return err
			}
			if err := tx.UpdateProjectStatus(ctx, actor.TenantID, project.ID, statusFailed); err != nil {
				return err
			}
		case "NEEDS_INFORMATION":
			reason := row.Reason
			if res := strings.TrimSpace(req.Resolution); res != "" {
				reason = res
			}
			o.enqueueManualIntervention(ctx, tx, project, st.StageType, row.ID, reason)
		}
		return o.audit(ctx, tx, actor, project.ID, "ESCALATION_DECIDED", row.ID, decision, nil)
	}); err != nil {
		return EscalationView{}, err
	}
	got, err := o.store.GetEscalation(ctx, actor.TenantID, project.ID, escalationID)
	if err != nil {
		return EscalationView{}, wrapStore(err)
	}
	return escalationView(got), nil
}

func escalationView(row store.Escalation) EscalationView {
	return EscalationView{
		ID: row.ID, ProjectID: row.ProjectID, SourceStage: row.SourceStage,
		AffectedResourceIDs: jsonOrEmpty(row.AffectedResourceIDs), Category: row.Category,
		Description: row.Description, Reason: row.Reason, EvidenceRefs: jsonOrEmpty(row.EvidenceRefs),
		ProposedResolution: row.ProposedResolution, AssignedEngineeringRole: row.AssignedEngineeringRole,
		Status: row.Status, EngineerDecision: row.EngineerDecision,
	}
}

func affectedResources(blockers json.RawMessage, payload []byte) json.RawMessage {
	keys := map[string]struct{}{}
	var rows []map[string]any
	if json.Unmarshal(blockers, &rows) != nil {
		rows = nil
	}
	var obj map[string]any
	if json.Unmarshal(payload, &obj) == nil {
		rows = append(rows, blockerMaps(obj["blockers"])...)
	}
	out := make([]string, 0)
	for _, row := range rows {
		if key, _ := row["resource_key"].(string); key != "" {
			if _, ok := keys[key]; ok {
				continue
			}
			keys[key] = struct{}{}
			out = append(out, key)
		}
	}
	raw, _ := json.Marshal(out)
	return raw
}
