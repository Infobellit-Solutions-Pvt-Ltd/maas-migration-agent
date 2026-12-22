package agentsorch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/discovery/rvtools"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// ErrInvalidWorkbook means an upload is not a usable RVTools export.
var ErrInvalidWorkbook = fmt.Errorf("invalid_workbook")

// ImportRVTools stores an uploaded RVTools workbook as an immutable artifact
// and points the Discovery input at it in IMPORT mode on the VMware platform.
// attachOnly keeps the current collection mode, so a LIVE vCenter run can
// merge the workbook under the vCenter-first precedence rule.
func (o *Orchestrator) ImportRVTools(ctx context.Context, tenantID, projectID string, expectedVersion int, fileName string, data []byte, reason, actorID string, thenRerun, attachOnly bool) (workbookID string, inputVersion int, det rvtools.Detection, err error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return "", 0, det, err
	}
	if len(data) == 0 {
		return "", 0, det, fmt.Errorf("%w: empty file", ErrInvalidWorkbook)
	}
	if len(data) > rvtools.MaxUploadBytes {
		return "", 0, det, fmt.Errorf("%w: %v", ErrInvalidWorkbook, rvtools.ErrTooLarge)
	}
	det = rvtools.Detect(data, fileName)
	if !det.Valid {
		return "", 0, det, fmt.Errorf("%w: %s", ErrInvalidWorkbook, det.Reason)
	}
	if _, err := o.Store.GetProject(ctx, tenantID, projectID); err != nil {
		return "", 0, det, err
	}
	st, err := o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	if err != nil {
		return "", 0, det, err
	}
	if expectedVersion > 0 && st.StateVersion != expectedVersion {
		return "", 0, det, store.ErrStageVersionMismatch
	}
	if st.State == store.StageRunning {
		return "", 0, det, ErrBadState
	}

	sum := sha256.Sum256(data)
	ver, err := o.Store.NextArtifactVersion(ctx, projectID, stageagent.KindRVToolsWorkbook)
	if err != nil {
		return "", 0, det, err
	}
	meta, _ := json.Marshal(map[string]any{
		"schema_version":  stageagent.SchemaRVToolsWorkbook,
		"file_name":       fileName,
		"sha256":          det.SHA256,
		"size_bytes":      det.SizeBytes,
		"rvtools_version": det.RVToolsVersion,
		"sheets":          det.Sheets,
	})
	wb := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: stageagent.KindRVToolsWorkbook, Version: ver, SchemaName: stageagent.SchemaRVToolsWorkbook,
		ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
		SHA256:      hex.EncodeToString(sum[:]), PayloadJSON: meta, PayloadBytes: append([]byte(nil), data...),
		Sensitivity: "restricted", Origin: store.OriginImport,
	}
	if err := o.Store.CreateArtifact(ctx, wb); err != nil {
		return "", 0, det, err
	}

	var input stageagent.DiscoveryInput
	parent := ""
	if st.LatestInputArtifactID != "" {
		if base, err := o.Store.GetArtifact(ctx, tenantID, st.LatestInputArtifactID); err == nil {
			_ = json.Unmarshal(base.PayloadJSON, &input)
			parent = base.ID
		}
	}
	if input.SchemaVersion == "" {
		project, _ := o.Store.GetProject(ctx, tenantID, projectID)
		vms, _ := o.Store.ListProjectVMs(ctx, tenantID, projectID)
		ids := []string{}
		for _, v := range vms {
			ids = append(ids, v.SourceVMID)
		}
		input = stageagent.NewDiscoveryInput(projectID, project.AccountRef, ids, project.ExecutionMode)
	}
	input.Platform = stageagent.PlatformVMware
	input.RVToolsWorkbookRef = &stageagent.ArtifactRef{ArtifactID: wb.ID, Version: wb.Version, SHA256: wb.SHA256}
	if !attachOnly {
		input.CollectionMode = stageagent.CollectionIMPORT
	}
	inArt, err := o.writeInputArtifact(ctx, tenantID, projectID, input, store.OriginUserEdit, parent)
	if err != nil {
		return "", 0, det, err
	}
	if reason == "" {
		reason = "RVTools import " + fileName
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "INPUT_EDITED", map[string]any{"reason": reason, "rvtools_workbook_artifact_id": wb.ID, "sha256": wb.SHA256})
	st, _ = o.Store.GetStage(ctx, tenantID, projectID, stageagent.StageDiscovery)
	if st.State == store.StageAwaitingInput || st.State == store.StageNotStarted {
		st.State = store.StageReady
	}
	if st.State != store.StageRunning {
		switch st.State {
		case store.StageCompleted, store.StageAwaitingApproval, store.StageValidationFailed, store.StageFailed:
			st.State = store.StageReady
		}
	}
	_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
	if thenRerun {
		_, err = o.RunDiscovery(ctx, tenantID, projectID, stageagent.TriggerEdit, actorID, inArt.Version)
	}
	return wb.ID, inArt.Version, det, err
}

// RVToolsReport returns the import report produced for a workbook artifact.
func (o *Orchestrator) RVToolsReport(ctx context.Context, tenantID, projectID, workbookID string) (store.Artifact, error) {
	wb, err := o.Store.GetArtifact(ctx, tenantID, workbookID)
	if err != nil {
		return store.Artifact{}, err
	}
	if wb.ProjectID != projectID || wb.Kind != stageagent.KindRVToolsWorkbook {
		return store.Artifact{}, store.ErrNotFound
	}
	reports, err := o.Store.ListArtifacts(ctx, tenantID, projectID, stageagent.KindRVToolsImportReport)
	if err != nil {
		return store.Artifact{}, err
	}
	var latest *store.Artifact
	for i := range reports {
		if reports[i].ParentArtifactID != workbookID {
			continue
		}
		if latest == nil || reports[i].Version > latest.Version {
			latest = &reports[i]
		}
	}
	if latest == nil {
		return store.Artifact{}, store.ErrNotFound
	}
	return *latest, nil
}
