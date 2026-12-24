package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/profilemapping"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

func (s *Server) registerProfileMappingRoutes() {
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/profile_mapping/run", s.runProfileMapping)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/profile_mapping", s.getProfileMappingStage)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/profile_mapping/executions", s.listProfileMappingExecutions)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/profile_mapping/executions/{eid}", s.getProfileMappingExecution)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/profile_mapping/executions/{eid}/result", s.getProfileMappingResult)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/profile_mapping/executions/{eid}/view", s.getProfileMappingView)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/profile_mapping/executions/{eid}/tools", s.listProfileMappingTools)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/profile_mapping/validation", s.getProfileMappingValidation)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/profile_mapping/artifacts", s.listProfileMappingArtifacts)
	s.Mux.HandleFunc("PUT /v1/projects/{id}/stages/profile_mapping/input", s.editProfileMappingInput)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/profile_mapping/rerun", s.rerunProfileMapping)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/profile_mapping/approve", s.approveProfileMapping)
}

func (s *Server) runProfileMapping(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot run profile mapping")
		return
	}
	exec, err := s.Orch.RunProfileMapping(r.Context(), tenantID, r.PathValue("id"), stageagent.TriggerInitial, userID, 0)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"execution_id": exec.ID, "attempt_no": exec.AttemptNo, "outcome": exec.Outcome,
		"validation_verdict": exec.ValidationVerdict, "output_artifact_id": exec.OutputArtifactID,
	})
}

func (s *Server) getProfileMappingStage(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	id := r.PathValue("id")
	st, err := s.Store.GetStage(r.Context(), tenantID, id, stageagent.StageProfileMapping)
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

func (s *Server) listProfileMappingExecutions(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageProfileMapping)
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

func (s *Server) getProfileMappingExecution(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) getProfileMappingResult(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) getProfileMappingView(w http.ResponseWriter, r *http.Request) {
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
	var out stageagent.ProfileMappingOutput
	if json.Unmarshal(art.PayloadJSON, &out) != nil {
		writeErr(w, http.StatusBadRequest, "invalid_artifact", "cannot parse profile-mapping-output")
		return
	}
	names := map[string]string{}
	osByID := map[string]string{}
	// Best-effort names from source design topology if input pins it.
	st, _ := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageProfileMapping)
	if st.LatestInputArtifactID != "" {
		if inArt, err := s.Store.GetArtifact(r.Context(), tenantID, st.LatestInputArtifactID); err == nil {
			var input stageagent.ProfileMappingInput
			if json.Unmarshal(inArt.PayloadJSON, &input) == nil && input.SourceDesignRef.ArtifactID != "" {
				if sdArt, err := s.Store.GetArtifact(r.Context(), tenantID, input.SourceDesignRef.ArtifactID); err == nil {
					var sd stageagent.SourceDesignOutput
					if json.Unmarshal(sdArt.PayloadJSON, &sd) == nil {
						for _, res := range sd.Topology.Resources {
							names[res.ID] = res.Name
							osByID[res.ID] = res.OS
							if res.OSVersion != "" {
								osByID[res.ID] = res.OS + " " + res.OSVersion
							}
						}
					}
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, profilemapping.BuildView(out, names, osByID))
}

func (s *Server) listProfileMappingTools(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) getProfileMappingValidation(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageProfileMapping)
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

func (s *Server) listProfileMappingArtifacts(w http.ResponseWriter, r *http.Request) {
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
		case stageagent.KindProfileMappingInput, stageagent.KindProfileMappingOutput:
			out = append(out, meta{ID: a.ID, Kind: a.Kind, SchemaName: a.SchemaName, SHA256: a.SHA256, Origin: a.Origin, Version: a.Version})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) editProfileMappingInput(w http.ResponseWriter, r *http.Request) {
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
	art, err := s.Orch.EditProfileMappingInput(r.Context(), tenantID, r.PathValue("id"), body.ExpectedStageVersion, body.BaseArtifactVersion, body.Patch, body.Reason, userID, body.ThenRerun)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	st, _ := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageProfileMapping)
	writeJSON(w, http.StatusCreated, map[string]any{
		"artifact_id": art.ID, "version": art.Version, "sha256": art.SHA256,
		"origin": art.Origin, "parent_artifact_id": art.ParentArtifactID,
		"stage_state": st.State, "state_version": st.StateVersion,
	})
}

func (s *Server) rerunProfileMapping(w http.ResponseWriter, r *http.Request) {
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
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageProfileMapping)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if body.ExpectedStageVersion != 0 && st.StateVersion != body.ExpectedStageVersion {
		writeErr(w, http.StatusConflict, "stage_version_mismatch", "version mismatch")
		return
	}
	exec, err := s.Orch.RunProfileMapping(r.Context(), tenantID, r.PathValue("id"), stageagent.TriggerReExecution, userID, body.InputArtifactVersion)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"execution_id": exec.ID, "attempt_no": exec.AttemptNo, "trigger": exec.Trigger,
		"invalidated_stages": []string{"TARGET_DESIGN"},
	})
}

func (s *Server) approveProfileMapping(w http.ResponseWriter, r *http.Request) {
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
			ProfileIntents   []stageagent.ProfileIntentChoice `json:"profile_intents"`
			AcknowledgedGaps []string                         `json:"acknowledged_gaps"`
		} `json:"selections"`
	}
	if decode(r, &body) != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid body")
		return
	}
	var intents []stageagent.ProfileIntentChoice
	var acknowledged []string
	if body.Selections != nil {
		intents = body.Selections.ProfileIntents
		acknowledged = body.Selections.AcknowledgedGaps
	}
	approval, err := s.Orch.ApproveProfileMappingWithGaps(r.Context(), tenantID, r.PathValue("id"), body.ArtifactID, body.ArtifactVersion, body.ArtifactSHA256, userID, intents, acknowledged)
	if err != nil {
		if errors.Is(err, agentsorch.ErrUnacknowledgedGaps) {
			writeErr(w, http.StatusConflict, "unacknowledged_gaps", err.Error())
			return
		}
		if errors.Is(err, agentsorch.ErrNotApplicable) {
			writeErr(w, http.StatusConflict, "not_applicable_in_autonomous_mode", err.Error())
			return
		}
		if errors.Is(err, store.ErrInvalid) {
			writeErr(w, http.StatusBadRequest, "validation_failed", "invalid profile_intents")
			return
		}
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approval)
}
