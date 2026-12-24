package api

import (
	"net/http"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

func (s *Server) registerEscalationAndResumeRoutes() {
	s.Mux.HandleFunc("GET /v1/projects/{id}/escalations", s.listEscalations)
	s.Mux.HandleFunc("POST /v1/projects/{id}/escalations/{eid}/decision", s.decideEscalation)
	s.Mux.HandleFunc("POST /v1/projects/{id}/resume", s.resumeProject)
}

func (s *Server) listEscalations(w http.ResponseWriter, r *http.Request) {
	tenantID, _, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleAuditor && role != store.RoleApprover {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot list escalations")
		return
	}
	list, err := s.Store.ListEscalations(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, e := range list {
		out = append(out, map[string]any{
			"id": e.ID, "source_stage": e.SourceStage, "category": e.Category,
			"description": e.Description, "status": e.Status,
			"assigned_engineering_role": e.AssignedEngineeringRole,
			"evidence_refs":             e.EvidenceRefs,
			"created_at":                e.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) decideEscalation(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if role != store.RoleEngineer && role != store.RoleAdmin {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot decide escalations")
		return
	}
	var body struct {
		Decision string         `json:"decision"`
		Patch    map[string]any `json:"patch"`
		Comment  string         `json:"comment"`
	}
	if decode(r, &body) != nil || body.Decision == "" {
		writeErr(w, http.StatusBadRequest, "validation_failed", "decision required")
		return
	}
	err = s.Orch.DecideEscalation(r.Context(), tenantID, r.PathValue("id"), r.PathValue("eid"), body.Decision, userID, body.Comment, body.Patch)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	esc, _ := s.Store.GetEscalation(r.Context(), tenantID, r.PathValue("eid"))
	writeJSON(w, http.StatusOK, map[string]any{"escalation_id": esc.ID, "status": esc.Status})
}

func (s *Server) resumeProject(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleEngineer {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot resume")
		return
	}
	planOnly := r.URL.Query().Get("plan") == "true"
	report, err := s.Orch.ResumeProject(r.Context(), tenantID, r.PathValue("id"), userID, planOnly)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
