package api

import (
	"net/http"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

func (s *Server) registerRevisionRoutes() {
	s.Mux.HandleFunc("POST /v1/projects/{id}/revisions", s.createRevision)
	s.Mux.HandleFunc("GET /v1/projects/{id}/revisions", s.listRevisions)
	s.Mux.HandleFunc("GET /v1/projects/{id}/revisions/{rev}/compare/{other}", s.compareRevisions)
	s.Mux.HandleFunc("POST /v1/projects/{id}/approvals/{approval_id}/invalidate", s.invalidateApproval)
	s.Mux.HandleFunc("POST /v1/projects/{id}/failures/{failure_id}/route", s.routeFailure)
	s.Mux.HandleFunc("GET /v1/projects/{id}/failures", s.listFailureRoutes)
}

func (s *Server) createRevision(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot create revisions")
		return
	}
	var req agentsorch.RevisionRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid revision request")
		return
	}
	rev, err := s.Orch.CreateRevision(r.Context(), tenantID, r.PathValue("id"), userID, req)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, rev)
}

func (s *Server) listRevisions(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	list, err := s.Orch.ListRevisions(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	routes, _ := s.Orch.ListFailureRoutes(r.Context(), tenantID, r.PathValue("id"))
	writeJSON(w, http.StatusOK, map[string]any{"revisions": list, "failure_routes": routes})
}

func (s *Server) compareRevisions(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	cmp, err := s.Orch.CompareRevisions(r.Context(), tenantID, r.PathValue("id"), r.PathValue("rev"), r.PathValue("other"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cmp)
}

func (s *Server) invalidateApproval(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleApprover {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot invalidate approvals")
		return
	}
	var req struct {
		Stage  string `json:"stage"`
		Reason string `json:"reason"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "validation_failed", "invalid invalidation request")
			return
		}
	}
	rev, err := s.Orch.InvalidateApproval(r.Context(), tenantID, r.PathValue("id"), r.PathValue("approval_id"), req.Stage, req.Reason, userID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rev)
}

func (s *Server) routeFailure(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot route failures")
		return
	}
	var req agentsorch.RouteFailureRequest
	if r.ContentLength != 0 {
		if err := decode(r, &req); err != nil {
			writeErr(w, http.StatusBadRequest, "validation_failed", "invalid failure route request")
			return
		}
	}
	route, err := s.Orch.RouteFailure(r.Context(), tenantID, r.PathValue("id"), r.PathValue("failure_id"), userID, req)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, route)
}

func (s *Server) listFailureRoutes(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	routes, err := s.Orch.ListFailureRoutes(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, routes)
}
