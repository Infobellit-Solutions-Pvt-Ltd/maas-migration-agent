package orchestrator

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/reporting"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// Injectable renderers for unit tests (Failed PDF after JSON).
var (
	renderJSONFn = reporting.RenderJSON
	renderPDFFn  = reporting.RenderPDF
)

// FailNextReportPDF forces PDF rendering to fail until ResetReportRenderers.
func FailNextReportPDF() {
	renderPDFFn = func(reporting.Snapshot) ([]byte, string, error) {
		return nil, "", fmt.Errorf("injected pdf failure")
	}
}

// ResetReportRenderers restores default JSON/PDF renderers.
func ResetReportRenderers() {
	renderJSONFn = reporting.RenderJSON
	renderPDFFn = reporting.RenderPDF
}

// CreateReportResult is returned by POST /v1/projects/{id}/reports.
type CreateReportResult struct {
	ReportID       string    `json:"report_id"`
	SnapshotID     string    `json:"snapshot_id"`
	JSONArtifactID string    `json:"json_artifact_id,omitempty"`
	PDFArtifactID  string    `json:"pdf_artifact_id,omitempty"`
	JSONSHA256     string    `json:"json_sha256,omitempty"`
	PDFSHA256      string    `json:"pdf_sha256,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// ReportVersionView is one JSON/PDF generation attempt.
type ReportVersionView struct {
	ID           string    `json:"id"`
	Format       string    `json:"format"`
	ArtifactID   string    `json:"artifact_id,omitempty"`
	SHA256       string    `json:"sha256,omitempty"`
	Status       string    `json:"status"`
	ErrorMessage string    `json:"error_message,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// ReportView is GET /v1/projects/{id}/reports/{report_id}.
type ReportView struct {
	ReportID       string              `json:"report_id"`
	SnapshotID     string              `json:"snapshot_id"`
	ProjectID      string              `json:"project_id"`
	ProjectVersion int                 `json:"project_version"`
	CreatedAt      time.Time           `json:"created_at"`
	CreatedBy      string              `json:"created_by,omitempty"`
	JSONArtifactID string              `json:"json_artifact_id,omitempty"`
	PDFArtifactID  string              `json:"pdf_artifact_id,omitempty"`
	Versions       []ReportVersionView `json:"versions"`
}

// ArtifactIndexItem is one non-secret artifact index row.
type ArtifactIndexItem struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Version int    `json:"version"`
	SHA256  string `json:"sha256"`
	Schema  string `json:"schema,omitempty"`
}

// StageValidationView is the latest stage validation report.
type StageValidationView struct {
	Stage       string          `json:"stage"`
	ExecutionID string          `json:"execution_id"`
	ArtifactID  string          `json:"artifact_id"`
	Verdict     string          `json:"verdict"`
	Acceptance  string          `json:"acceptance"`
	Report      json.RawMessage `json:"report,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
}

// CreateReport builds an immutable snapshot and JSON (+ PDF) artifacts.
func (o *Orchestrator) CreateReport(ctx context.Context, actor Actor, projectID string) (CreateReportResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return CreateReportResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return CreateReportResult{}, err
	}
	project, _, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return CreateReportResult{}, err
	}

	snap, err := reporting.BuildSnapshot(ctx, o.store, actor.TenantID, project.ID)
	if err != nil {
		return CreateReportResult{}, wrapStore(err)
	}
	jsonBytes, jsonSHA, err := renderJSONFn(snap)
	if err != nil {
		return CreateReportResult{}, errValidation("report snapshot rejected", ErrorDetail{Field: "snapshot", Issue: err.Error()})
	}

	snapshotID := uuid.NewString()
	if err := o.store.InsertReportSnapshot(ctx, store.ReportSnapshot{
		ID: snapshotID, TenantID: actor.TenantID, ProjectID: project.ID,
		ProjectVersion: project.ProjectVersion, SnapshotJSON: jsonBytes, CreatedBy: actor.UserID,
	}); err != nil {
		return CreateReportResult{}, wrapStore(err)
	}

	result := CreateReportResult{
		ReportID: snapshotID, SnapshotID: snapshotID, CreatedAt: time.Now().UTC(),
	}

	jsonArt, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID,
		Kind: "project-report", ContentType: "application/json",
		SchemaName: reporting.SchemaVersion, Payload: jsonBytes, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		_ = o.store.InsertReportVersion(ctx, store.ReportVersion{
			ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID, SnapshotID: snapshotID,
			Format: "JSON", Status: "FAILED", ErrorMessage: err.Error(),
		})
		return CreateReportResult{}, wrapStore(err)
	}
	if err := o.store.InsertReportVersion(ctx, store.ReportVersion{
		ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID, SnapshotID: snapshotID,
		Format: "JSON", ArtifactID: jsonArt.ID, SHA256: jsonSHA, Status: "SUCCEEDED",
	}); err != nil {
		return CreateReportResult{}, wrapStore(err)
	}
	result.JSONArtifactID = jsonArt.ID
	result.JSONSHA256 = jsonSHA

	pdfBytes, pdfSHA, pdfErr := renderPDFFn(snap)
	if pdfErr != nil {
		_ = o.store.InsertReportVersion(ctx, store.ReportVersion{
			ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID, SnapshotID: snapshotID,
			Format: "PDF", Status: "FAILED", ErrorMessage: pdfErr.Error(),
		})
		_ = o.audit(ctx, o.store, actor, project.ID, "REPORT_CREATED_PARTIAL", snapshotID, "PDF_FAILED", json.RawMessage(`{}`))
		return result, fmt.Errorf("report pdf generation failed: %w", pdfErr)
	}
	pdfArt, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID,
		Kind: "project-report-pdf", ContentType: "application/pdf",
		SchemaName: reporting.SchemaVersion, Payload: pdfBytes, Origin: "ORCHESTRATOR",
	})
	if err != nil {
		_ = o.store.InsertReportVersion(ctx, store.ReportVersion{
			ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID, SnapshotID: snapshotID,
			Format: "PDF", Status: "FAILED", ErrorMessage: err.Error(),
		})
		return result, wrapStore(err)
	}
	if err := o.store.InsertReportVersion(ctx, store.ReportVersion{
		ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID, SnapshotID: snapshotID,
		Format: "PDF", ArtifactID: pdfArt.ID, SHA256: pdfSHA, Status: "SUCCEEDED",
	}); err != nil {
		return result, wrapStore(err)
	}
	result.PDFArtifactID = pdfArt.ID
	result.PDFSHA256 = pdfSHA

	checksums, _ := json.Marshal(map[string]string{
		"snapshot_id": snapshotID, "json_sha256": jsonSHA, "pdf_sha256": pdfSHA,
	})
	_ = o.audit(ctx, o.store, actor, project.ID, "REPORT_CREATED", snapshotID, "SUCCEEDED", checksums)
	return result, nil
}

// GetReport returns snapshot metadata and JSON/PDF version refs.
func (o *Orchestrator) GetReport(ctx context.Context, actor Actor, projectID, reportID string) (ReportView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ReportView{}, err
	}
	if err := requireRead(actor); err != nil {
		return ReportView{}, err
	}
	if _, _, _, err := o.loadContext(ctx, actor, projectID); err != nil {
		return ReportView{}, err
	}
	snap, err := o.store.GetReportSnapshot(ctx, actor.TenantID, projectID, reportID)
	if err != nil {
		return ReportView{}, wrapStore(err)
	}
	versions, err := o.store.ListReportVersions(ctx, actor.TenantID, snap.ID)
	if err != nil {
		return ReportView{}, wrapStore(err)
	}
	view := ReportView{
		ReportID: snap.ID, SnapshotID: snap.ID, ProjectID: snap.ProjectID,
		ProjectVersion: snap.ProjectVersion, CreatedAt: snap.CreatedAt, CreatedBy: snap.CreatedBy,
	}
	for _, v := range versions {
		view.Versions = append(view.Versions, ReportVersionView{
			ID: v.ID, Format: v.Format, ArtifactID: v.ArtifactID, SHA256: v.SHA256,
			Status: v.Status, ErrorMessage: v.ErrorMessage, CreatedAt: v.CreatedAt,
		})
		if v.Status == "SUCCEEDED" && v.Format == "JSON" {
			view.JSONArtifactID = v.ArtifactID
		}
		if v.Status == "SUCCEEDED" && v.Format == "PDF" {
			view.PDFArtifactID = v.ArtifactID
		}
	}
	return view, nil
}

// ListProjectArtifacts returns the non-secret artifact index.
func (o *Orchestrator) ListProjectArtifacts(ctx context.Context, actor Actor, projectID string) ([]ArtifactIndexItem, error) {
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
	rows, err := o.store.ListArtifacts(ctx, actor.TenantID, projectID)
	if err != nil {
		return nil, wrapStore(err)
	}
	out := make([]ArtifactIndexItem, 0, len(rows))
	for _, a := range rows {
		out = append(out, ArtifactIndexItem{
			ID: a.ID, Kind: a.Kind, Version: a.Version, SHA256: a.SHA256, Schema: a.SchemaName,
		})
	}
	return out, nil
}

// LatestStageValidation returns the newest validation for a stage path.
func (o *Orchestrator) LatestStageValidation(ctx context.Context, actor Actor, projectID, stagePath string) (StageValidationView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return StageValidationView{}, err
	}
	if err := requireRead(actor); err != nil {
		return StageValidationView{}, err
	}
	stageType, err := parseStage(stagePath)
	if err != nil {
		return StageValidationView{}, err
	}
	_, _, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return StageValidationView{}, err
	}
	st := stageByType(stages, stageType)
	if st.ID == "" {
		return StageValidationView{}, errNotFound("stage not found")
	}
	vals, err := o.store.ListValidationsForStage(ctx, actor.TenantID, st.ID)
	if err != nil {
		return StageValidationView{}, wrapStore(err)
	}
	if len(vals) == 0 {
		return StageValidationView{}, errNotFound("validation not found")
	}
	v := vals[0]
	return StageValidationView{
		Stage: stageType, ExecutionID: v.ExecutionID, ArtifactID: v.ArtifactID,
		Verdict: v.Verdict, Acceptance: v.Acceptance, Report: v.Report, CreatedAt: v.CreatedAt,
	}, nil
}
