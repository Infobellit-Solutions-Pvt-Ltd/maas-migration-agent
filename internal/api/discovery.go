// Package api serves /v1 orchestration HTTP endpoints.
package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/agentsorch"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/rvtools"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/inventoryfile"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// Context keys / headers.
const (
	HeaderTenantID    = "X-Tenant-Id"
	HeaderUserID      = "X-User-Id"
	HeaderRequestID   = "X-Request-Id"
	HeaderIdempotency = "Idempotency-Key"
)

// Server hosts Discovery APIs.
type Server struct {
	Store store.Store
	Orch  *agentsorch.Orchestrator
	Mux   *http.ServeMux
}

// NewServer registers /v1 Discovery routes.
func NewServer(s store.Store, orch *agentsorch.Orchestrator) *Server {
	srv := &Server{Store: s, Orch: orch, Mux: http.NewServeMux()}
	srv.routes()
	return srv
}

func (s *Server) routes() {
	s.Mux.HandleFunc("POST /v1/tenants", s.createTenant)
	s.Mux.HandleFunc("POST /v1/projects", s.createProject)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/discovery/run", s.runDiscovery)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/discovery", s.getDiscoveryStage)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/discovery/executions", s.listExecutions)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/discovery/executions/{eid}", s.getExecution)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/discovery/executions/{eid}/result", s.getResult)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/discovery/validation", s.getValidation)
	s.Mux.HandleFunc("GET /v1/projects/{id}/stages/discovery/artifacts", s.listArtifacts)
	s.Mux.HandleFunc("PUT /v1/projects/{id}/stages/discovery/input", s.editInput)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/discovery/rerun", s.rerun)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/discovery/approve", s.approve)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/discovery/import", s.importInventory)
	s.Mux.HandleFunc("POST /v1/projects/{id}/stages/discovery/import-file", s.importInventoryFile)
	s.Mux.HandleFunc("POST /v1/projects/{id}/discovery/rvtools", s.uploadRVTools)
	s.Mux.HandleFunc("GET /v1/projects/{id}/discovery/rvtools/{artifact_id}/report", s.rvtoolsReport)
	s.Mux.HandleFunc("GET /v1/projects/{id}/decisions", s.listDecisions)
	s.Mux.HandleFunc("POST /v1/projects/{id}/decisions/{decision_id}/answer", s.answerDecision)
	s.Mux.HandleFunc("GET /v1/projects/{id}/history", s.history)
	s.Mux.HandleFunc("GET /v1/projects/{id}/handoffs", s.handoffs)
	s.registerSourceDesignRoutes()
	s.registerProfileMappingRoutes()
	s.registerTargetDesignRoutes()
	s.registerEscalationAndResumeRoutes()
	s.registerRevisionRoutes()
}

func (s *Server) auth(r *http.Request) (tenantID, userID, role string, err error) {
	tenantID = r.Header.Get(HeaderTenantID)
	userID = r.Header.Get(HeaderUserID)
	if tenantID == "" || userID == "" {
		return "", "", "", errUnauthorized
	}
	role, err = s.Store.RoleFor(r.Context(), tenantID, userID)
	if err != nil {
		return "", "", "", errForbidden
	}
	return tenantID, userID, role, nil
}

var (
	errUnauthorized = errors.New("unauthorized")
	errForbidden    = errors.New("forbidden")
)

func (s *Server) createTenant(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		UserID string `json:"user_id"`
		Role   string `json:"role"`
	}
	if decode(r, &body) != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid body")
		return
	}
	if body.ID == "" {
		body.ID = uuid.NewString()
	}
	if body.UserID == "" {
		body.UserID = uuid.NewString()
	}
	if body.Role == "" {
		body.Role = store.RoleOperator
	}
	_ = s.Store.CreateTenant(r.Context(), store.Tenant{ID: body.ID, Status: store.TenantActive})
	_ = s.Store.CreateUser(r.Context(), store.User{ID: body.UserID, Subject: body.UserID})
	_ = s.Store.CreateMembership(r.Context(), store.Membership{ID: uuid.NewString(), TenantID: body.ID, UserID: body.UserID, Role: body.Role})
	// Also grant Approver and Engineer on same user for local testing convenience when role is admin.
	if body.Role == store.RoleAdmin {
		_ = s.Store.CreateMembership(r.Context(), store.Membership{ID: uuid.NewString(), TenantID: body.ID, UserID: body.UserID, Role: store.RoleApprover})
	}
	writeJSON(w, http.StatusCreated, map[string]string{"tenant_id": body.ID, "user_id": body.UserID})
}

func (s *Server) createProject(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot create project")
		return
	}
	var body struct {
		ID                   string   `json:"id"`
		Name                 string   `json:"name"`
		Mode                 string   `json:"execution_mode"`
		AccountRef           string   `json:"account_ref"`
		AccountID            int64    `json:"account_id"`
		SourceVMIDs          []string `json:"source_vm_ids"`
		CollectionPreference string   `json:"collection_preference"` // LIVE|IMPORT — UI default only; LIVE still needs IBM_API_KEY at run
		Platform             string   `json:"platform"`              // classic (default) or vmware
	}
	if decode(r, &body) != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid body")
		return
	}
	vmwareProject := strings.EqualFold(strings.TrimSpace(body.Platform), stageagent.PlatformVMware)
	if body.Name == "" || body.AccountRef == "" || (!vmwareProject && len(body.SourceVMIDs) != 2) {
		writeErr(w, http.StatusBadRequest, "validation_failed", "need name, account_ref, exactly 2 source_vm_ids (VMware projects may list any number)")
		return
	}
	if body.Platform != "" && !vmwareProject && !strings.EqualFold(body.Platform, stageagent.PlatformClassic) {
		writeErr(w, http.StatusBadRequest, "validation_failed", "platform must be classic or vmware")
		return
	}
	if body.ID == "" {
		body.ID = uuid.NewString()
	}
	if body.Mode == "" {
		body.Mode = stageagent.ModeGuided
	}
	pref := body.CollectionPreference
	if pref != "" && pref != stageagent.CollectionLIVE && pref != stageagent.CollectionIMPORT {
		writeErr(w, http.StatusBadRequest, "validation_failed", "collection_preference must be LIVE or IMPORT")
		return
	}
	if err := s.Orch.BootstrapProjectWithPlatform(r.Context(), tenantID, body.ID, body.Name, body.Mode, body.AccountRef, body.AccountID, body.SourceVMIDs, userID, pref, body.Platform); err != nil {
		writeErr(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"project_id": body.ID})
}

func (s *Server) runDiscovery(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot run discovery")
		return
	}
	id := r.PathValue("id")
	exec, err := s.Orch.RunDiscovery(r.Context(), tenantID, id, stageagent.TriggerInitial, userID, 0)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"execution_id": exec.ID, "attempt_no": exec.AttemptNo, "outcome": exec.Outcome,
		"validation_verdict": exec.ValidationVerdict, "output_artifact_id": exec.OutputArtifactID,
	})
}

func (s *Server) getDiscoveryStage(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	id := r.PathValue("id")
	st, err := s.Store.GetStage(r.Context(), tenantID, id, stageagent.StageDiscovery)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	decisions, _ := s.Store.ListDecisions(r.Context(), tenantID, id, store.DecisionOpen)
	writeJSON(w, http.StatusOK, map[string]any{
		"stage_type": st.StageType, "state": st.State, "state_version": st.StateVersion,
		"current_execution_id":        st.CurrentExecutionID,
		"accepted_output_artifact_id": st.AcceptedOutputArtifactID,
		"latest_input_artifact_id":    st.LatestInputArtifactID,
		"pause_reason":                st.PauseReason,
		"open_decisions":              decisions,
	})
}

func (s *Server) listExecutions(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	id := r.PathValue("id")
	st, err := s.Store.GetStage(r.Context(), tenantID, id, stageagent.StageDiscovery)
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

func (s *Server) getExecution(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) getResult(w http.ResponseWriter, r *http.Request) {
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

func (s *Server) getValidation(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	id := r.PathValue("id")
	st, err := s.Store.GetStage(r.Context(), tenantID, id, stageagent.StageDiscovery)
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

func (s *Server) listArtifacts(w http.ResponseWriter, r *http.Request) {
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
	out := make([]meta, 0, len(list))
	for _, a := range list {
		out = append(out, meta{ID: a.ID, Kind: a.Kind, SchemaName: a.SchemaName, SHA256: a.SHA256, Origin: a.Origin, Version: a.Version})
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) editInput(w http.ResponseWriter, r *http.Request) {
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
	art, err := s.Orch.EditDiscoveryInput(r.Context(), tenantID, r.PathValue("id"), body.ExpectedStageVersion, body.BaseArtifactVersion, body.Patch, body.Reason, userID, body.ThenRerun)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	st, _ := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageDiscovery)
	writeJSON(w, http.StatusCreated, map[string]any{
		"artifact_id": art.ID, "version": art.Version, "sha256": art.SHA256,
		"origin": art.Origin, "parent_artifact_id": art.ParentArtifactID,
		"stage_state": st.State, "state_version": st.StateVersion,
	})
}

func (s *Server) rerun(w http.ResponseWriter, r *http.Request) {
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
	st, err := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageDiscovery)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if body.ExpectedStageVersion != 0 && st.StateVersion != body.ExpectedStageVersion {
		writeErr(w, http.StatusConflict, "stage_version_mismatch", "version mismatch")
		return
	}
	exec, err := s.Orch.RunDiscovery(r.Context(), tenantID, r.PathValue("id"), stageagent.TriggerReExecution, userID, body.InputArtifactVersion)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"execution_id": exec.ID, "attempt_no": exec.AttemptNo, "trigger": exec.Trigger,
		"invalidated_stages": []string{"SOURCE_DESIGN", "PROFILE_MAPPING", "TARGET_DESIGN"},
	})
}

func (s *Server) approve(w http.ResponseWriter, r *http.Request) {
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
	approval, err := s.Orch.ApproveDiscovery(r.Context(), tenantID, r.PathValue("id"), body.ArtifactID, body.ArtifactVersion, body.ArtifactSHA256, userID)
	if err != nil {
		if errors.Is(err, agentsorch.ErrNotApplicable) {
			writeErr(w, http.StatusConflict, "not_applicable_in_autonomous_mode", err.Error())
			return
		}
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approval)
}

func (s *Server) importInventory(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleEngineer {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot import")
		return
	}
	var body struct {
		ExpectedStageVersion int                        `json:"expected_stage_version"`
		InventoryImport      stageagent.InventoryImport `json:"inventory_import"`
		Reason               string                     `json:"reason"`
		ThenRerun            bool                       `json:"then_rerun"`
	}
	if decode(r, &body) != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid body")
		return
	}
	impID, inVer, err := s.Orch.ImportInventory(r.Context(), tenantID, r.PathValue("id"), body.ExpectedStageVersion, body.InventoryImport, body.Reason, userID, body.ThenRerun)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	st, _ := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageDiscovery)
	writeJSON(w, http.StatusCreated, map[string]any{
		"import_artifact_id": impID, "input_artifact_version": inVer,
		"stage_state": st.State, "state_version": st.StateVersion,
	})
}

func (s *Server) importInventoryFile(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleEngineer {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot import")
		return
	}
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "multipart required")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "file required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 64<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "cannot read file")
		return
	}
	if rvtools.IsRVTools(data) {
		s.storeRVTools(w, r, tenantID, userID, hdr.Filename, data)
		return
	}
	var accountID int64
	if v := r.FormValue("account_id"); v != "" {
		accountID, err = strconv.ParseInt(v, 10, 64)
		if err != nil || accountID <= 0 {
			writeErr(w, http.StatusBadRequest, "validation_failed", "invalid account_id")
			return
		}
	}
	imp, err := inventoryfile.Parse(hdr.Filename, data, accountID)
	if err != nil {
		issue := "validation_failed"
		if errors.Is(err, inventoryfile.ErrUnsupported) {
			issue = "unsupported_file"
		}
		writeErr(w, http.StatusBadRequest, issue, err.Error())
		return
	}
	expected := 0
	if v := r.FormValue("expected_stage_version"); v != "" {
		expected, _ = strconv.Atoi(v)
	}
	thenRerun := strings.EqualFold(r.FormValue("then_rerun"), "true") || r.FormValue("then_rerun") == "1"
	reason := r.FormValue("reason")
	if reason == "" {
		reason = "file import " + hdr.Filename
	}
	impID, inVer, err := s.Orch.ImportInventory(r.Context(), tenantID, r.PathValue("id"), expected, imp, reason, userID, thenRerun)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	st, _ := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageDiscovery)
	writeJSON(w, http.StatusCreated, map[string]any{
		"import_artifact_id": impID, "input_artifact_version": inVer,
		"stage_state": st.State, "state_version": st.StateVersion,
		"account_id": imp.AccountID, "filename": hdr.Filename,
	})
}

func (s *Server) listDecisions(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	status := r.URL.Query().Get("status")
	list, err := s.Store.ListDecisions(r.Context(), tenantID, r.PathValue("id"), status)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) answerDecision(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	var body struct {
		ExpectedStageVersion int            `json:"expected_stage_version"`
		Answer               map[string]any `json:"answer"`
		Comment              string         `json:"comment"`
	}
	if decode(r, &body) != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "invalid body")
		return
	}
	d, err := s.Store.GetDecision(r.Context(), tenantID, r.PathValue("decision_id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if d.Kind == store.DecisionKindException {
		action, _ := body.Answer["action"].(string)
		if action == "RETRY" && !s.Store.HasRole(r.Context(), tenantID, userID, store.RoleApprover, store.RoleAdmin) {
			writeErr(w, http.StatusForbidden, "forbidden", "approver required for RETRY")
			return
		}
		if action == "IMPORT" && !canOperate(role) && role != store.RoleEngineer {
			writeErr(w, http.StatusForbidden, "forbidden", "operator required for IMPORT")
			return
		}
	} else if !canOperate(role) && role != store.RoleEngineer {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot answer")
		return
	}
	if err := s.Orch.AnswerDecision(r.Context(), tenantID, r.PathValue("id"), r.PathValue("decision_id"), body.ExpectedStageVersion, body.Answer, userID, body.Comment); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "answered"})
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	list, err := s.Store.ListAudit(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handoffs(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	list, err := s.Store.ListHandoffs(r.Context(), tenantID, r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func canOperate(role string) bool {
	return role == store.RoleOperator || role == store.RoleAdmin || role == store.RoleEngineer
}

func decode(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 64<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, issue, message string) {
	writeJSON(w, code, map[string]string{"issue": issue, "message": message})
}

func writeAuthErr(w http.ResponseWriter, err error) {
	if errors.Is(err, errUnauthorized) {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "missing auth headers")
		return
	}
	writeErr(w, http.StatusForbidden, "forbidden", "forbidden")
}

func writeStoreErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrStageVersionMismatch):
		issue := "conflict"
		if errors.Is(err, store.ErrStageVersionMismatch) {
			issue = "stage_version_mismatch"
		}
		writeErr(w, http.StatusConflict, issue, err.Error())
	case errors.Is(err, store.ErrTenantFrozen):
		writeErr(w, http.StatusForbidden, "tenant_frozen", err.Error())
	case errors.Is(err, store.ErrInvalid), errors.Is(err, agentsorch.ErrBadState):
		writeErr(w, http.StatusBadRequest, "validation_failed", err.Error())
	default:
		msg := err.Error()
		if strings.Contains(msg, "secret") || strings.Contains(msg, "api_key") {
			msg = "internal_error"
		}
		writeErr(w, http.StatusInternalServerError, "internal_error", msg)
	}
}
