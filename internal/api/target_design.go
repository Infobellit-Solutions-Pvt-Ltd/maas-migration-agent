package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/targetdesign"
)

func (s *Server) registerTargetDesignRoutes() {
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/target_design/run", s.runTargetDesign)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/target_design", s.getTargetDesignStage)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/target_design/executions", s.listTargetDesignExecutions)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/target_design/executions/{eid}", s.getTargetDesignExecution)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/target_design/executions/{eid}/result", s.getTargetDesignResult)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/target_design/executions/{eid}/view", s.getTargetDesignView)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/target_design/executions/{eid}/tools", s.listTargetDesignTools)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/target_design/validation", s.getTargetDesignValidation)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/target_design/artifacts", s.listTargetDesignArtifacts)
	s.Mux.HandleFunc("PUT /v1/projects/{id}/stages/target_design/input", s.editTargetDesignInput)
	s.Mux.HandleFunc("PUT /v1/projects/{id}/stages/target_design/diagram", s.replaceTargetDesignDiagram)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/target_design/rerun", s.rerunTargetDesign)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/target_design/approve", s.approveTargetDesign)
}

func (s *Server) replaceTargetDesignDiagram(w http.ResponseWriter, r *http.Request) {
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
	optionID := r.URL.Query().Get("option_id")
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
		if v := r.FormValue("option_id"); v != "" {
			optionID = v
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
	diag, out, err := s.Orch.ReplaceTargetDesignDiagram(r.Context(), tenantID, r.PathValue("id"), optionID, xml, reason, userID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"diagram_artifact_id": diag.ID, "diagram_version": diag.Version, "diagram_sha256": diag.SHA256,
		"output_artifact_id": out.ID, "output_version": out.Version, "output_sha256": out.SHA256,
		"option_id": optionID,
	})
}

func (s *Server) runTargetDesign(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot run target design")
		return
	}
	exec, err := s.Orch.RunTargetDesign(r.Context(), tenantID, r.PathValue("id"), stageagent.TriggerInitial, userID, 0)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"execution_id": exec.ID, "attempt_no": exec.AttemptNo, "outcome": exec.Outcome,
		"validation_verdict": exec.ValidationVerdict, "output_artifact_id": exec.OutputArtifactID,
	})
}

func (s *Server) getTargetDesignStage(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	id := r.PathValue("id")
	st, err := s.Store.GetStage(r.Context(), tenantID, id, stageagent.StageTargetDesign)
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

func (s *Server) listTargetDesignExecutions(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageTargetDesign)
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

func (s *Server) getTargetDesignExecution(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) getTargetDesignResult(w http.ResponseWriter, r *http.Request) {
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
	art, err := s.Store.GetArtifact(r.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if companion == "diagram" || companion == "drawio" || companion == "sg-policy" {
		var out stageagent.TargetDesignOutput
		if json.Unmarshal(art.PayloadJSON, &out) != nil {
			writeErr(w, http.StatusBadRequest, "invalid_artifact", "cannot parse target-design-output")
			return
		}
		var ref *stageagent.ArtifactRef
		if companion == "sg-policy" {
			ref = out.SecurityGroupPolicyRef
		} else if len(out.Options) > 0 {
			optID := r.URL.Query().Get("option_id")
			for i := range out.Options {
				if (optID == "" && out.Options[i].ID == out.RecommendedOption) || out.Options[i].ID == optID {
					if companion == "drawio" {
						ref = out.Options[i].DrawioRef
					} else {
						ref = out.Options[i].DiagramRef
					}
					break
				}
			}
			if ref == nil {
				if companion == "drawio" {
					ref = out.Options[0].DrawioRef
				} else {
					ref = out.Options[0].DiagramRef
				}
			}
		}
		if ref == nil || ref.ArtifactID == "" {
			writeErr(w, http.StatusNotFound, "not_found", "companion missing")
			return
		}
		cArt, err := s.Store.GetArtifact(r.Context(), tenantID, ref.ArtifactID)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		if len(cArt.PayloadBytes) > 0 {
			writeJSON(w, http.StatusOK, map[string]any{"artifact_id": cArt.ID, "sha256": cArt.SHA256, "content_type": cArt.ContentType, "payload_text": string(cArt.PayloadBytes)})
			return
		}
		writeJSON(w, http.StatusOK, json.RawMessage(cArt.PayloadJSON))
		return
	}
	if art.Sensitivity == "restricted" && role == store.RoleAuditor {
		writeJSON(w, http.StatusOK, map[string]any{"artifact_id": art.ID, "sha256": art.SHA256, "version": art.Version, "restricted": true})
		return
	}
	writeJSON(w, http.StatusOK, json.RawMessage(art.PayloadJSON))
}

func (s *Server) getTargetDesignView(w http.ResponseWriter, r *http.Request) {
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
	if exec.OutputArtifactID == "" {
		writeErr(w, http.StatusNotFound, "not_found", "no result")
		return
	}
	art, err := s.Store.GetArtifact(r.Context(), tenantID, exec.OutputArtifactID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	var out stageagent.TargetDesignOutput
	if json.Unmarshal(art.PayloadJSON, &out) != nil {
		writeErr(w, http.StatusBadRequest, "invalid_artifact", "cannot parse target-design-output")
		return
	}
	var sg *targetdesign.SecurityGroupPolicy
	if out.SecurityGroupPolicyRef != nil && out.SecurityGroupPolicyRef.ArtifactID != "" {
		if sgArt, err := s.Store.GetArtifact(r.Context(), tenantID, out.SecurityGroupPolicyRef.ArtifactID); err == nil {
			var policy targetdesign.SecurityGroupPolicy
			if json.Unmarshal(sgArt.PayloadJSON, &policy) == nil {
				sg = &policy
			}
		}
	}
	writeJSON(w, http.StatusOK, targetdesign.BuildView(out, sg))
}

func (s *Server) listTargetDesignTools(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) getTargetDesignValidation(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageTargetDesign)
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

func (s *Server) listTargetDesignArtifacts(w http.ResponseWriter, r *http.Request) {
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
		case stageagent.KindTargetDesignInput, stageagent.KindTargetDesignOutput, stageagent.KindTargetDesignDiagram, stageagent.KindSecurityGroupPolicy:
			out = append(out, meta{ID: a.ID, Kind: a.Kind, SchemaName: a.SchemaName, SHA256: a.SHA256, Origin: a.Origin, Version: a.Version})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) editTargetDesignInput(w http.ResponseWriter, r *http.Request) {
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
	art, err := s.Orch.EditTargetDesignInput(r.Context(), tenantID, r.PathValue("id"), body.ExpectedStageVersion, body.BaseArtifactVersion, body.Patch, body.Reason, userID, body.ThenRerun)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	st, _ := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageTargetDesign)
	writeJSON(w, http.StatusCreated, map[string]any{
		"artifact_id": art.ID, "version": art.Version, "sha256": art.SHA256,
		"origin": art.Origin, "parent_artifact_id": art.ParentArtifactID,
		"stage_state": st.State, "state_version": st.StateVersion,
	})
}

func (s *Server) rerunTargetDesign(w http.ResponseWriter, r *http.Request) {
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
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageTargetDesign)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if body.ExpectedStageVersion != 0 && st.StateVersion != body.ExpectedStageVersion {
		writeErr(w, http.StatusConflict, "stage_version_mismatch", "version mismatch")
		return
	}
	exec, err := s.Orch.RunTargetDesign(r.Context(), tenantID, r.PathValue("id"), stageagent.TriggerReExecution, userID, body.InputArtifactVersion)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"execution_id": exec.ID, "attempt_no": exec.AttemptNo, "trigger": exec.Trigger,
		"invalidated_stages": []string{"MIGRATION_EXECUTION"},
	})
}

func (s *Server) approveTargetDesign(w http.ResponseWriter, r *http.Request) {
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
		Selections      *struct {
			SelectedOption string `json:"selected_option"`
		} `json:"selections"`
	}
	if decode(r, &body) != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid body")
		return
	}
	selected := ""
	if body.Selections != nil {
		selected = body.Selections.SelectedOption
	}
	approval, err := s.Orch.ApproveTargetDesign(r.Context(), tenantID, r.PathValue("id"), body.ArtifactID, body.ArtifactVersion, body.ArtifactSHA256, userID, selected)
	if err != nil {
		if errors.Is(err, agentsorch.ErrNotApplicable) {
			writeErr(w, http.StatusConflict, "not_applicable_in_autonomous_mode", err.Error())
			return
		}
		if errors.Is(err, store.ErrInvalid) {
			writeErr(w, http.StatusBadRequest, "validation_failed", "invalid selected_option")
			return
		}
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approval)
}
