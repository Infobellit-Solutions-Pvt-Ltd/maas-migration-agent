package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Exception is one open, routed, or resolved failure row in the Phase 2 exception inbox.
type Exception struct {
	ID               string
	TenantID         string
	ProjectID        string
	WaveID           string
	SourceVMID       string
	CheckOrStage     string
	ResponsibleStage string
	Status           string // OPEN | ROUTED | RESOLVED
	Summary          string
	AvailableAction  string
	EvidenceRefs     []string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// InsertException persists a new exception row.
func (s *Store) InsertException(ctx context.Context, ex Exception) (Exception, error) {
	if ex.ID == "" {
		ex.ID = uuid.NewString()
	}
	if ex.Status == "" {
		ex.Status = "OPEN"
	}
	if ex.AvailableAction == "" {
		ex.AvailableAction = "route"
	}
	ev, _ := json.Marshal(ex.EvidenceRefs)
	if len(ex.EvidenceRefs) == 0 {
		ev = []byte("[]")
	}
	var waveParam any
	if ex.WaveID != "" {
		waveParam = ex.WaveID
	}
	err := s.q.QueryRow(ctx, `
		INSERT INTO exceptions (
			id, tenant_id, project_id, wave_id, source_vm_id,
			check_or_stage, responsible_stage, status, summary, available_action, evidence_refs
		)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		RETURNING created_at, updated_at`,
		ex.ID, ex.TenantID, ex.ProjectID, waveParam, ex.SourceVMID,
		ex.CheckOrStage, ex.ResponsibleStage, ex.Status, ex.Summary, ex.AvailableAction, ev,
	).Scan(&ex.CreatedAt, &ex.UpdatedAt)
	if err != nil {
		return Exception{}, err
	}
	return ex, nil
}

// GetException loads one tenant-scoped exception by ID.
func (s *Store) GetException(ctx context.Context, tenantID, projectID, exceptionID string) (Exception, error) {
	var ex Exception
	var ev []byte
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, COALESCE(wave_id::text,''), source_vm_id,
		       check_or_stage, responsible_stage, status, summary, available_action,
		       evidence_refs, created_at, updated_at
		FROM exceptions
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3`,
		tenantID, projectID, exceptionID).Scan(
		&ex.ID, &ex.TenantID, &ex.ProjectID, &ex.WaveID, &ex.SourceVMID,
		&ex.CheckOrStage, &ex.ResponsibleStage, &ex.Status, &ex.Summary, &ex.AvailableAction,
		&ev, &ex.CreatedAt, &ex.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Exception{}, ErrNotFound
	}
	if err != nil {
		return Exception{}, err
	}
	_ = json.Unmarshal(ev, &ex.EvidenceRefs)
	if ex.EvidenceRefs == nil {
		ex.EvidenceRefs = []string{}
	}
	return ex, nil
}

// ListExceptions returns all exceptions for a project ordered newest first.
func (s *Store) ListExceptions(ctx context.Context, tenantID, projectID string) ([]Exception, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, COALESCE(wave_id::text,''), source_vm_id,
		       check_or_stage, responsible_stage, status, summary, available_action,
		       evidence_refs, created_at, updated_at
		FROM exceptions
		WHERE tenant_id = $1 AND project_id = $2
		ORDER BY created_at DESC`, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Exception
	for rows.Next() {
		var ex Exception
		var ev []byte
		if err := rows.Scan(
			&ex.ID, &ex.TenantID, &ex.ProjectID, &ex.WaveID, &ex.SourceVMID,
			&ex.CheckOrStage, &ex.ResponsibleStage, &ex.Status, &ex.Summary, &ex.AvailableAction,
			&ev, &ex.CreatedAt, &ex.UpdatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(ev, &ex.EvidenceRefs)
		if ex.EvidenceRefs == nil {
			ex.EvidenceRefs = []string{}
		}
		out = append(out, ex)
	}
	return out, rows.Err()
}

// UpdateException updates responsible_stage, status, available_action, and appends evidence_refs.
func (s *Store) UpdateException(ctx context.Context, tenantID, projectID, exceptionID, responsibleStage, status, availableAction string, evidenceRefs []string) error {
	ev, _ := json.Marshal(evidenceRefs)
	if len(evidenceRefs) == 0 {
		ev = []byte("[]")
	}
	tag, err := s.q.Exec(ctx, `
		UPDATE exceptions
		SET responsible_stage = CASE WHEN $4 <> '' THEN $4 ELSE responsible_stage END,
		    status = $5,
		    available_action = CASE WHEN $6 <> '' THEN $6 ELSE available_action END,
		    evidence_refs = $7,
		    updated_at = now()
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3`,
		tenantID, projectID, exceptionID, responsibleStage, status, availableAction, ev)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ResolveExceptionsForVM marks all OPEN/ROUTED exceptions for a VM as RESOLVED.
func (s *Store) ResolveExceptionsForVM(ctx context.Context, tenantID, projectID, sourceVMID string) error {
	_, err := s.q.Exec(ctx, `
		UPDATE exceptions
		SET status = 'RESOLVED', updated_at = now()
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3 AND status <> 'RESOLVED'`,
		tenantID, projectID, sourceVMID)
	return err
}

// IsLandingZoneApplied reports whether terraform_apply_landing_zone has already succeeded for this project.
func (s *Store) IsLandingZoneApplied(ctx context.Context, tenantID, projectID string) (bool, string, error) {
	var applied bool
	var vpcID string
	err := s.q.QueryRow(ctx, `
		SELECT COALESCE(landing_zone_applied,false), COALESCE(landing_zone_vpc_id,'')
		FROM projects WHERE tenant_id = $1 AND id = $2`, tenantID, projectID).Scan(&applied, &vpcID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "", ErrNotFound
	}
	return applied, vpcID, err
}

// MarkLandingZoneApplied records that terraform_apply_landing_zone succeeded once for this project.
func (s *Store) MarkLandingZoneApplied(ctx context.Context, tenantID, projectID, vpcID string) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE projects
		SET landing_zone_applied = TRUE, landing_zone_vpc_id = $3, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`, tenantID, projectID, vpcID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
