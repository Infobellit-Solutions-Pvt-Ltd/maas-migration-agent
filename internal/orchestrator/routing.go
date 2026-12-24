package orchestrator

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

const (
	// ResponsibleEscalation indicates an unsupported change requiring engineering escalation (§8.6).
	ResponsibleEscalation = "ENGINEERING_ESCALATION"
)

// ExceptionView is one unified failure / exception row in GET /v1/projects/{id}/exceptions.
type ExceptionView struct {
	ID               string    `json:"id"`
	ProjectID        string    `json:"project_id"`
	WaveID           string    `json:"wave_id,omitempty"`
	SourceVMID       string    `json:"source_vm_id,omitempty"`
	CheckOrStage     string    `json:"check_or_stage"`
	ResponsibleStage string    `json:"responsible_stage"`
	Status           string    `json:"status"` // OPEN | ROUTED | RESOLVED
	Summary          string    `json:"summary,omitempty"`
	EvidenceRefs     []string  `json:"evidence_refs"`
	AvailableActions []string  `json:"available_actions"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// RouteExceptionResult is returned by POST /v1/projects/{id}/exceptions/{exception_id}/route.
type RouteExceptionResult struct {
	Exception        ExceptionView `json:"exception"`
	ReportArtifactID string        `json:"report_artifact_id"`
	EscalationID     string        `json:"escalation_id,omitempty"`
	AutoRerun        bool          `json:"auto_rerun"` // always false per §8.6
}

// RecordExceptionRequest is an optional operator/test request to record a failed check for routing.
type RecordExceptionRequest struct {
	WaveID       string   `json:"wave_id,omitempty"`
	SourceVMID   string   `json:"source_vm_id,omitempty"`
	CheckOrStage string   `json:"check_or_stage"`
	Summary      string   `json:"summary,omitempty"`
	EvidenceRefs []string `json:"evidence_refs,omitempty"`
}

// ClassifyResponsibleStage implements the §8.6 deterministic failed-check routing matrix.
func ClassifyResponsibleStage(checkOrStage, summary string) (responsibleStage string, defaultAction string) {
	s := strings.ToLower(strings.TrimSpace(checkOrStage + " " + summary))
	switch {
	case strings.Contains(s, "unsupported") || strings.Contains(s, "os_unsupported") || strings.Contains(s, "escalation"):
		return ResponsibleEscalation, "escalate"
	case strings.Contains(s, "inventory") || strings.Contains(s, "dependency") || strings.Contains(s, "source_fact") || strings.Contains(s, "discovery"):
		return stageDiscovery, "route"
	case strings.Contains(s, "topology") || strings.Contains(s, "diagram") || strings.Contains(s, "source_design"):
		return stageSource, "route"
	case strings.Contains(s, "mapping") || strings.Contains(s, "profile") || strings.Contains(s, "hyperv_shape") || strings.Contains(s, "mapping_not_ready"):
		return stageMapping, "route"
	case strings.Contains(s, "landing_zone") || strings.Contains(s, "security_group") || strings.Contains(s, "sg_") ||
		strings.Contains(s, "vsi_design") || strings.Contains(s, "hyperv_host") || strings.Contains(s, "switch") ||
		strings.Contains(s, "storage_path") || strings.Contains(s, "target_design"):
		return stageTarget, "route"
	default:
		// Terraform, Echo Rsync, StarWind, post-migrate validation -> MIGRATION_EXECUTION.
		return stageMigration, "retry"
	}
}

// RecordException creates an OPEN exception row for a failed check or stage.
func (o *Orchestrator) RecordException(ctx context.Context, actor Actor, projectID string, req RecordExceptionRequest) (ExceptionView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ExceptionView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return ExceptionView{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return ExceptionView{}, err
	}
	req.CheckOrStage = strings.TrimSpace(req.CheckOrStage)
	if req.CheckOrStage == "" {
		return ExceptionView{}, errValidation("check_or_stage is required")
	}
	if containsSecret([]byte(req.Summary)) {
		return ExceptionView{}, errValidation("summary contains secret material")
	}
	project, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return ExceptionView{}, err
	}
	waveID := strings.TrimSpace(req.WaveID)
	if waveID == "" && req.SourceVMID != "" {
		if vm, err := findVM(vms, req.SourceVMID); err == nil {
			waveID = vm.WaveID
		}
	}
	respStage, action := ClassifyResponsibleStage(req.CheckOrStage, req.Summary)
	ex, err := o.store.InsertException(ctx, store.Exception{
		ID:               uuid.NewString(),
		TenantID:         actor.TenantID,
		ProjectID:        project.ID,
		WaveID:           waveID,
		SourceVMID:       strings.TrimSpace(req.SourceVMID),
		CheckOrStage:     req.CheckOrStage,
		ResponsibleStage: respStage,
		Status:           "OPEN",
		Summary:          strings.TrimSpace(req.Summary),
		AvailableAction:  action,
		EvidenceRefs:     req.EvidenceRefs,
	})
	if err != nil {
		return ExceptionView{}, wrapStore(err)
	}
	_ = o.audit(ctx, o.store, actor, project.ID, "EXCEPTION_RECORDED", ex.ID, ex.ResponsibleStage, nil)
	return exceptionView(ex), nil
}

// RouteException classifies a failed check and routes it to the responsible agent (§8.6).
// Routing writes an immutable exception-report.v1 artifact, never auto-reruns the target agent,
// and never alters completed (READY / LOCKED_COMPLETED) VMs.
func (o *Orchestrator) RouteException(ctx context.Context, actor Actor, projectID, exceptionID string) (RouteExceptionResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return RouteExceptionResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return RouteExceptionResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return RouteExceptionResult{}, err
	}
	project, _, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return RouteExceptionResult{}, err
	}
	ex, err := o.store.GetException(ctx, actor.TenantID, project.ID, exceptionID)
	if err != nil {
		return RouteExceptionResult{}, wrapStore(err)
	}
	if ex.Status == "RESOLVED" {
		return RouteExceptionResult{}, errConflict("exception is already RESOLVED", ErrorDetail{Field: "exception_id", Issue: "already_resolved"})
	}

	respStage, action := ClassifyResponsibleStage(ex.CheckOrStage, ex.Summary)
	var reportID string
	var escID string

	err = o.store.InTx(ctx, func(tx *store.Store) error {
		payload, _ := json.Marshal(map[string]any{
			"schema_version":    "exception-report.v1",
			"exception_id":      ex.ID,
			"project_id":        project.ID,
			"wave_id":           ex.WaveID,
			"source_vm_id":      ex.SourceVMID,
			"check_or_stage":    ex.CheckOrStage,
			"responsible_stage": respStage,
			"status":            "ROUTED",
			"summary":           ex.Summary,
			"evidence_refs":     ex.EvidenceRefs,
			"auto_rerun":        false,
			"routed_at":         time.Now().UTC().Format(time.RFC3339),
		})
		art, err := tx.InsertArtifact(ctx, store.WriteArtifact{
			TenantID:   actor.TenantID,
			ProjectID:  project.ID,
			Kind:       "exception-report",
			SchemaName: "exception-report.v1",
			Payload:    payload,
			Origin:     "ORCHESTRATOR",
		})
		if err != nil {
			return wrapStore(err)
		}
		reportID = art.ID

		ev := append([]string(nil), ex.EvidenceRefs...)
		ev = append(ev, art.ID)

		if respStage == ResponsibleEscalation {
			affected, _ := json.Marshal([]string{ex.SourceVMID})
			evJSON, _ := json.Marshal(ev)
			esc := store.Escalation{
				ID:                      uuid.NewString(),
				TenantID:                actor.TenantID,
				ProjectID:               project.ID,
				SourceStage:             ex.CheckOrStage,
				AffectedResourceIDs:     affected,
				Category:                "UNSUPPORTED_CHANGE",
				Description:             ex.Summary,
				Reason:                  "routed_unsupported_exception",
				EvidenceRefs:            evJSON,
				AssignedEngineeringRole: "ENGINEER",
				Status:                  "OPEN",
			}
			if err := tx.InsertEscalation(ctx, esc); err == nil {
				escID = esc.ID
			}
		}

		if err := tx.UpdateException(ctx, actor.TenantID, project.ID, ex.ID, respStage, "ROUTED", action, ev); err != nil {
			return wrapStore(err)
		}
		ex.ResponsibleStage = respStage
		ex.Status = "ROUTED"
		ex.AvailableAction = action
		ex.EvidenceRefs = ev
		return o.audit(ctx, tx, actor, project.ID, "EXCEPTION_ROUTED", ex.ID, respStage, checksum(art))
	})
	if err != nil {
		return RouteExceptionResult{}, err
	}
	return RouteExceptionResult{
		Exception:        exceptionView(ex),
		ReportArtifactID: reportID,
		EscalationID:     escID,
		AutoRerun:        false,
	}, nil
}

// recordVMFailureException records an OPEN exception row when a VM migration or readiness check fails.
func (o *Orchestrator) recordVMFailureException(ctx context.Context, tenantID, projectID, waveID, sourceVMID, checkOrStage, summary string, evidenceRefs []string) {
	respStage, action := ClassifyResponsibleStage(checkOrStage, summary)
	_, _ = o.store.InsertException(ctx, store.Exception{
		ID:               uuid.NewString(),
		TenantID:         tenantID,
		ProjectID:        projectID,
		WaveID:           waveID,
		SourceVMID:       sourceVMID,
		CheckOrStage:     checkOrStage,
		ResponsibleStage: respStage,
		Status:           "OPEN",
		Summary:          summary,
		AvailableAction:  action,
		EvidenceRefs:     evidenceRefs,
	})
}

func exceptionView(ex store.Exception) ExceptionView {
	actions := []string{}
	if ex.Status != "RESOLVED" {
		switch ex.ResponsibleStage {
		case ResponsibleEscalation:
			actions = []string{"escalate"}
		case stageMigration:
			actions = []string{"retry", "route", "escalate"}
		default:
			actions = []string{"route", "escalate"}
		}
	}
	ev := ex.EvidenceRefs
	if ev == nil {
		ev = []string{}
	}
	return ExceptionView{
		ID:               ex.ID,
		ProjectID:        ex.ProjectID,
		WaveID:           ex.WaveID,
		SourceVMID:       ex.SourceVMID,
		CheckOrStage:     ex.CheckOrStage,
		ResponsibleStage: ex.ResponsibleStage,
		Status:           ex.Status,
		Summary:          ex.Summary,
		EvidenceRefs:     ev,
		AvailableActions: actions,
		CreatedAt:        ex.CreatedAt,
		UpdatedAt:        ex.UpdatedAt,
	}
}
