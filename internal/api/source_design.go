package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

func (s *Server) registerSourceDesignRoutes() {
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/source_design/run", s.runSourceDesign)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/source_design", s.getSourceDesignStage)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/source_design/executions", s.listSourceDesignExecutions)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/source_design/executions/{eid}", s.getSourceDesignExecution)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/source_design/executions/{eid}/result", s.getSourceDesignResult)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/source_design/executions/{eid}/tools", s.listSourceDesignTools)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/source_design/validation", s.getSourceDesignValidation)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/source_design/artifacts", s.listSourceDesignArtifacts)
	s.Mux.HandleFunc("PUT /v1/projects/{id}/stages/source_design/input", s.editSourceDesignInput)
	s.Mux.HandleFunc("PUT /v1/projects/{id}/stages/source_design/diagram", s.replaceSourceDesignDiagram)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/source_design/rerun", s.rerunSourceDesign)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/source_design/approve", s.approveSourceDesign)
}

func (s *Server) replaceSourceDesignDiagram(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleEngineer {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot replace diagram")
		return
	}
	reason := r.URL.Query().Get("reason")
	var xml []byte
	ct := r.Header.Get("Content-Type")
	switch {
	case strings.HasPrefix(ct, "multipart/form-data"):
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			writeErr(w, http.StatusBadRequest, "validation_failed", "multipart required")
			return
		}
		if v := r.FormValue("reason"); v != "" {
			reason = v
		}
		file, _, err := r.FormFile("file")
		if err != nil {
			writeErr(w, http.StatusBadRequest, "validation_failed", "file required")
			return
		}
		defer file.Close()
		xml, err = io.ReadAll(io.LimitReader(file, 64<<20))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "validation_failed", "cannot read file")
			return
		}
	default:
		xml, err = io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "validation_failed", "cannot read body")
			return
		}
	}
	diag, out, err := s.Orch.ReplaceSourceDesignDiagram(r.Context(), tenantID, r.PathValue("id"), xml, reason, userID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"diagram_artifact_id": diag.ID, "diagram_version": diag.Version, "diagram_sha256": diag.SHA256,
		"output_artifact_id": out.ID, "output_version": out.Version, "output_sha256": out.SHA256,
	})
}

func (s *Server) listSourceDesignTools(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	list, err := s.Store.ListToolInvocations(r.Context(), tenantID, r.PathValue("id"), r.PathValue("eid"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	type row struct {
		ID, ToolName, Profile, Status, ErrorCode string
		DurationMS                               int
		StartedAt                                string
	}
	out := make([]row, 0, len(list))
	for _, t := range list {
		out = append(out, row{
			ID: t.ID, ToolName: t.ToolName, Profile: t.Profile, Status: t.Status,
			ErrorCode: t.ErrorCode, DurationMS: t.DurationMS, StartedAt: t.StartedAt.UTC().Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) runSourceDesign(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot run source design")
		return
	}
	exec, err := s.Orch.RunSourceDesign(r.Context(), tenantID, r.PathValue("id"), stageagent.TriggerInitial, userID, 0)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"execution_id": exec.ID, "attempt_no": exec.AttemptNo, "outcome": exec.Outcome,
		"validation_verdict": exec.ValidationVerdict, "output_artifact_id": exec.OutputArtifactID,
	})
}

func (s *Server) getSourceDesignStage(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	id := r.PathValue("id")
	st, err := s.Store.GetStage(r.Context(), tenantID, id, stageagent.StageSourceDesign)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	decisions, _ := s.Store.ListDecisions(r.Context(), tenantID, id, store.DecisionOpen)
	stageDecisions := make([]store.StageDecision, 0)
	for _, d := range decisions {
		if d.StageID == st.ID {
			stageDecisions = append(stageDecisions, d)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"stage_type": st.StageType, "state": st.State, "state_version": st.StateVersion,
		"current_execution_id":        st.CurrentExecutionID,
		"accepted_output_artifact_id": st.AcceptedOutputArtifactID,
		"latest_input_artifact_id":    st.LatestInputArtifactID,
		"pause_reason":                st.PauseReason,
		"open_decisions":              stageDecisions,
	})
}

func (s *Server) listSourceDesignExecutions(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageSourceDesign)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	list, err := s.Store.ListExecutions(r.Context(), tenantID, st.ID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) getSourceDesignExecution(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	exec, err := s.Store.GetExecution(r.Context(), tenantID, r.PathValue("eid"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, exec)
}

func (s *Server) getSourceDesignResult(w http.ResponseWriter, r *http.Request) {
	tenantID, _, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	exec, err := s.Store.GetExecution(r.Context(), tenantID, r.PathValue("eid"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if exec.OutputArtifactID == "" {
		writeErr(w, http.StatusNotFound, "not_found", "no result")
		return
	}
	companion := r.URL.Query().Get("companion")
	if companion == "diagram" {
		art, err := s.Store.GetArtifact(r.Context(), tenantID, exec.OutputArtifactID)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		var out stageagent.SourceDesignOutput
		if json.Unmarshal(art.PayloadJSON, &out) != nil || out.DiagramRef == nil {
			writeErr(w, http.StatusNotFound, "not_found", "no diagram")
			return
		}
		diag, err := s.Store.GetArtifact(r.Context(), tenantID, out.DiagramRef.ArtifactID)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		if role == store.RoleAuditor && diag.Sensitivity == "restricted" {
			writeJSON(w, http.StatusOK, map[string]any{"artifact_id": diag.ID, "sha256": diag.SHA256, "version": diag.Version, "restricted": true})
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusOK)
		if len(diag.PayloadBytes) > 0 {
			_, _ = w.Write(diag.PayloadBytes)
			return
		}
		_, _ = w.Write(diag.PayloadJSON)
		return
	}

	art, err := s.Store.GetArtifact(r.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if art.Sensitivity == "restricted" && role == store.RoleAuditor {
		writeJSON(w, http.StatusOK, map[string]any{"artifact_id": art.ID, "sha256": art.SHA256, "version": art.Version, "restricted": true})
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(art.PayloadJSON))
}

func (s *Server) getSourceDesignValidation(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageSourceDesign)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	val, err := s.Store.LatestValidation(r.Context(), tenantID, st.ID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(val.Report))
}

func (s *Server) listSourceDesignArtifacts(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	list, err := s.Store.ListArtifacts(r.Context(), tenantID, r.PathValue("id"), "")
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	type meta struct {
		ID, Kind, SchemaName, SHA256, Origin string
		Version                              int
	}
	out := make([]meta, 0)
	for _, a := range list {
		switch a.Kind {
		case stageagent.KindSourceDesignInput, stageagent.KindSourceDesignOutput, stageagent.KindSourceDesignDiagram:
			out = append(out, meta{ID: a.ID, Kind: a.Kind, SchemaName: a.SchemaName, SHA256: a.SHA256, Origin: a.Origin, Version: a.Version})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) editSourceDesignInput(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleEngineer {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot edit input")
		return
	}
	var body struct {
		ExpectedStageVersion int            `json:"expected_stage_version"`
		BaseArtifactVersion  int            `json:"base_artifact_version"`
		Patch                map[string]any `json:"patch"`
		Reason               string         `json:"reason"`
		ThenRerun            bool           `json:"then_rerun"`
	}
	if decode(r, &body) != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid body")
		return
	}
	art, err := s.Orch.EditSourceDesignInput(r.Context(), tenantID, r.PathValue("id"), body.ExpectedStageVersion, body.BaseArtifactVersion, body.Patch, body.Reason, userID, body.ThenRerun)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	st, _ := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageSourceDesign)
	writeJSON(w, http.StatusCreated, map[string]any{
		"artifact_id": art.ID, "version": art.Version, "sha256": art.SHA256,
		"origin": art.Origin, "parent_artifact_id": art.ParentArtifactID,
		"stage_state": st.State, "state_version": st.StateVersion,
	})
}

func (s *Server) rerunSourceDesign(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleEngineer {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot rerun")
		return
	}
	var body struct {
		ExpectedStageVersion int    `json:"expected_stage_version"`
		InputArtifactVersion int    `json:"input_artifact_version"`
		Reason               string `json:"reason"`
	}
	_ = decode(r, &body)
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageSourceDesign)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if body.ExpectedStageVersion != 0 && st.StateVersion != body.ExpectedStageVersion {
		writeErr(w, http.StatusConflict, "stage_version_mismatch", "version mismatch")
		return
	}
	exec, err := s.Orch.RunSourceDesign(r.Context(), tenantID, r.PathValue("id"), stageagent.TriggerReExecution, userID, body.InputArtifactVersion)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"execution_id": exec.ID, "attempt_no": exec.AttemptNo, "trigger": exec.Trigger,
		"invalidated_stages": []string{"PROFILE_MAPPING", "TARGET_DESIGN"},
	})
}

func (s *Server) approveSourceDesign(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !s.Store.HasRole(r.Context(), tenantID, userID, store.RoleApprover, store.RoleAdmin) {
		writeErr(w, http.StatusForbidden, "forbidden", "approver required")
		return
	}
	var body struct {
		ArtifactID      string `json:"artifact_id"`
		ArtifactVersion int    `json:"artifact_version"`
		ArtifactSHA256  string `json:"artifact_sha256"`
	}
	if decode(r, &body) != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid body")
		return
	}
	approval, err := s.Orch.ApproveSourceDesign(r.Context(), tenantID, r.PathValue("id"), body.ArtifactID, body.ArtifactVersion, body.ArtifactSHA256, userID)
	if err != nil {
		if errors.Is(err, orchestrator.ErrNotApplicable) {
			writeErr(w, http.StatusConflict, "not_applicable_in_autonomous_mode", err.Error())
			return
		}
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approval)
}
