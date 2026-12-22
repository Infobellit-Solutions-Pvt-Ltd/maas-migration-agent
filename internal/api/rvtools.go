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
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

func (s *Server) uploadRVTools(w http.ResponseWriter, r *http.Request) {
	tenantID, userID, role, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	if !canOperate(role) && role != store.RoleEngineer {
		writeErr(w, http.StatusForbidden, "forbidden", "role cannot import")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, rvtools.MaxUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(rvtools.MaxUploadBytes); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "payload_too_large", "workbook exceeds 64 MiB")
			return
		}
		writeErr(w, http.StatusBadRequest, "validation_failed", "multipart required")
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "file required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, rvtools.MaxUploadBytes+1))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "validation_failed", "cannot read file")
		return
	}
	if len(data) > rvtools.MaxUploadBytes {
		writeErr(w, http.StatusRequestEntityTooLarge, "payload_too_large", "workbook exceeds 64 MiB")
		return
	}
	if !strings.HasSuffix(strings.ToLower(hdr.Filename), ".xlsx") {
		writeErr(w, http.StatusBadRequest, "invalid_workbook", "RVTools import requires an .xlsx workbook")
		return
	}
	s.storeRVTools(w, r, tenantID, userID, hdr.Filename, data)
}

func (s *Server) storeRVTools(w http.ResponseWriter, r *http.Request, tenantID, userID, fileName string, data []byte) {
	expected := 0
	if v := r.FormValue("expected_stage_version"); v != "" {
		expected, _ = strconv.Atoi(v)
	}
	thenRerun := strings.EqualFold(r.FormValue("then_rerun"), "true") || r.FormValue("then_rerun") == "1"
	attachOnly := strings.EqualFold(r.FormValue("attach_only"), "true") || r.FormValue("attach_only") == "1"
	reason := r.FormValue("reason")
	if reason == "" {
		reason = "RVTools import " + fileName
	}
	id, inVer, det, err := s.Orch.ImportRVTools(r.Context(), tenantID, r.PathValue("id"), expected, fileName, data, reason, userID, thenRerun, attachOnly)
	if err != nil {
		if errors.Is(err, agentsorch.ErrInvalidWorkbook) {
			writeErr(w, http.StatusBadRequest, "invalid_workbook", err.Error())
			return
		}
		writeStoreErr(w, err)
		return
	}
	st, _ := s.Store.GetStage(r.Context(), tenantID, r.PathValue("id"), stageagent.StageDiscovery)
	writeJSON(w, http.StatusCreated, map[string]any{
		"workbook_artifact_id":   id,
		"import_artifact_id":     id,
		"input_artifact_version": inVer,
		"stage_state":            st.State,
		"state_version":          st.StateVersion,
		"filename":               fileName,
		"sha256":                 det.SHA256,
		"rvtools_version":        det.RVToolsVersion,
		"sheets":                 det.Sheets,
		"platform":               stageagent.PlatformVMware,
	})
}

func (s *Server) rvtoolsReport(w http.ResponseWriter, r *http.Request) {
	tenantID, _, _, err := s.auth(r)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	art, err := s.Orch.RVToolsReport(r.Context(), tenantID, r.PathValue("id"), r.PathValue("artifact_id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	payload := art.PayloadJSON
	if len(payload) == 0 {
		payload = art.PayloadBytes
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"artifact_id":          art.ID,
		"version":              art.Version,
		"sha256":               art.SHA256,
		"workbook_artifact_id": art.ParentArtifactID,
		"report":               json.RawMessage(payload),
	})
}
