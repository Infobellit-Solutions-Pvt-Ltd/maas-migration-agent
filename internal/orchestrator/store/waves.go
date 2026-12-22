package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// WavePlan is one immutable versioned wave plan for a project.
type WavePlan struct {
	ID          string
	TenantID    string
	ProjectID   string
	PlanVersion int
	ArtifactID  string
	SHA256      string
	Status      string // PENDING_APPROVAL | APPROVED | SUPERSEDED
	CreatedAt   time.Time
}

// Wave is one ordered migration wave belonging to a WavePlan.
type Wave struct {
	ID          string
	TenantID    string
	ProjectID   string
	WavePlanID  string
	Name        string
	Sequence    int
	State       string // PLANNED | READY | RUNNING | PAUSED | STOPPED | COMPLETED | FAILED
	WindowStart *time.Time
	WindowEnd   *time.Time
	Concurrency int
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// WaveVM is one VM membership row inside a wave.
type WaveVM struct {
	WaveID           string
	ProjectVMID      string
	TenantID         string
	ProjectID        string
	SourceVMID       string
	MembershipStatus string // PLANNED | LOCKED_COMPLETED | MOVED
}

// UpdateProjectConcurrency sets the project's in-wave concurrency (1..5).
func (s *Store) UpdateProjectConcurrency(ctx context.Context, tenantID, projectID string, concurrency int) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE projects
		SET concurrency = $3, project_version = project_version + 1, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`, tenantID, projectID, concurrency)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveProjectWaveInputs persists operator priority / migration windows JSONB on projects.
func (s *Store) SaveProjectWaveInputs(ctx context.Context, tenantID, projectID string, raw json.RawMessage) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	tag, err := s.q.Exec(ctx, `
		UPDATE projects
		SET wave_inputs = $3, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`, tenantID, projectID, []byte(raw))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// NextWavePlanVersion returns the next plan_version for a project.
func (s *Store) NextWavePlanVersion(ctx context.Context, tenantID, projectID string) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `
		SELECT COALESCE(MAX(plan_version), 0) + 1
		FROM wave_plans WHERE tenant_id = $1 AND project_id = $2`, tenantID, projectID).Scan(&n)
	return n, err
}

// InsertWavePlan inserts a wave plan, its waves, and its wave_vms rows.
func (s *Store) InsertWavePlan(ctx context.Context, plan WavePlan, waves []Wave, memberships []WaveVM) (WavePlan, error) {
	if plan.ID == "" {
		plan.ID = uuid.NewString()
	}
	if plan.Status == "" {
		plan.Status = "PENDING_APPROVAL"
	}
	err := s.q.QueryRow(ctx, `
		INSERT INTO wave_plans (id, tenant_id, project_id, plan_version, artifact_id, sha256, status)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		RETURNING created_at`,
		plan.ID, plan.TenantID, plan.ProjectID, plan.PlanVersion, plan.ArtifactID, plan.SHA256, plan.Status,
	).Scan(&plan.CreatedAt)
	if err != nil {
		return WavePlan{}, err
	}
	for _, w := range waves {
		if w.ID == "" {
			w.ID = uuid.NewString()
		}
		if w.State == "" {
			w.State = "PLANNED"
		}
		if w.Concurrency < 1 {
			w.Concurrency = 1
		}
		if _, err := s.q.Exec(ctx, `
			INSERT INTO waves (id, tenant_id, project_id, wave_plan_id, name, sequence, state, window_start, window_end, concurrency)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
			w.ID, w.TenantID, w.ProjectID, plan.ID, w.Name, w.Sequence, w.State, w.WindowStart, w.WindowEnd, w.Concurrency,
		); err != nil {
			return WavePlan{}, err
		}
	}
	for _, m := range memberships {
		if m.MembershipStatus == "" {
			m.MembershipStatus = "PLANNED"
		}
		if _, err := s.q.Exec(ctx, `
			INSERT INTO wave_vms (wave_id, project_vm_id, tenant_id, project_id, source_vm_id, membership_status)
			VALUES ($1,$2,$3,$4,$5,$6)`,
			m.WaveID, m.ProjectVMID, m.TenantID, m.ProjectID, m.SourceVMID, m.MembershipStatus,
		); err != nil {
			return WavePlan{}, err
		}
	}
	return plan, nil
}

// GetLatestWavePlan returns the highest-version wave plan for a project.
func (s *Store) GetLatestWavePlan(ctx context.Context, tenantID, projectID string) (WavePlan, error) {
	var p WavePlan
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, plan_version, artifact_id, sha256, status, created_at
		FROM wave_plans
		WHERE tenant_id = $1 AND project_id = $2
		ORDER BY plan_version DESC LIMIT 1`, tenantID, projectID).Scan(
		&p.ID, &p.TenantID, &p.ProjectID, &p.PlanVersion, &p.ArtifactID, &p.SHA256, &p.Status, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return WavePlan{}, ErrNotFound
	}
	return p, err
}

// GetWavePlan loads one wave plan by ID.
func (s *Store) GetWavePlan(ctx context.Context, tenantID, projectID, planID string) (WavePlan, error) {
	var p WavePlan
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, plan_version, artifact_id, sha256, status, created_at
		FROM wave_plans
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3`, tenantID, projectID, planID).Scan(
		&p.ID, &p.TenantID, &p.ProjectID, &p.PlanVersion, &p.ArtifactID, &p.SHA256, &p.Status, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return WavePlan{}, ErrNotFound
	}
	return p, err
}

// ApproveWavePlan supersedes any prior APPROVED plan, marks this plan APPROVED,
// updates projects.approved_wave_plan_id, updates project_vms.wave_id, and sets the first non-completed wave READY.
func (s *Store) ApproveWavePlan(ctx context.Context, tenantID, projectID, planID string) error {
	if _, err := s.q.Exec(ctx, `
		UPDATE wave_plans SET status = 'SUPERSEDED'
		WHERE tenant_id = $1 AND project_id = $2 AND status = 'APPROVED' AND id <> $3`,
		tenantID, projectID, planID); err != nil {
		return err
	}
	tag, err := s.q.Exec(ctx, `
		UPDATE wave_plans SET status = 'APPROVED'
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3`, tenantID, projectID, planID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if _, err := s.q.Exec(ctx, `
		UPDATE projects SET approved_wave_plan_id = $3, project_version = project_version + 1, updated_at = now()
		WHERE tenant_id = $1 AND id = $2`, tenantID, projectID, planID); err != nil {
		return err
	}
	if _, err := s.q.Exec(ctx, `
		UPDATE project_vms pv
		SET wave_id = wv.wave_id
		FROM wave_vms wv
		JOIN waves w ON w.id = wv.wave_id
		WHERE w.wave_plan_id = $3 AND pv.id = wv.project_vm_id AND pv.tenant_id = $1 AND pv.project_id = $2`,
		tenantID, projectID, planID); err != nil {
		return err
	}
	// Mark the first PLANNED wave in sequence as READY.
	_, err = s.q.Exec(ctx, `
		UPDATE waves SET state = 'READY', updated_at = now()
		WHERE id = (
			SELECT id FROM waves
			WHERE tenant_id = $1 AND project_id = $2 AND wave_plan_id = $3 AND state = 'PLANNED'
			ORDER BY sequence ASC LIMIT 1
		)`, tenantID, projectID, planID)
	return err
}

// ListWaves returns waves for a specific plan ordered by sequence.
func (s *Store) ListWaves(ctx context.Context, tenantID, projectID, planID string) ([]Wave, error) {
	rows, err := s.q.Query(ctx, `
		SELECT id, tenant_id, project_id, wave_plan_id, name, sequence, state,
		       window_start, window_end, concurrency, created_at, updated_at
		FROM waves
		WHERE tenant_id = $1 AND project_id = $2 AND wave_plan_id = $3
		ORDER BY sequence ASC`, tenantID, projectID, planID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Wave
	for rows.Next() {
		var w Wave
		if err := rows.Scan(
			&w.ID, &w.TenantID, &w.ProjectID, &w.WavePlanID, &w.Name, &w.Sequence, &w.State,
			&w.WindowStart, &w.WindowEnd, &w.Concurrency, &w.CreatedAt, &w.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// GetWave loads one wave by ID.
func (s *Store) GetWave(ctx context.Context, tenantID, projectID, waveID string) (Wave, error) {
	var w Wave
	err := s.q.QueryRow(ctx, `
		SELECT id, tenant_id, project_id, wave_plan_id, name, sequence, state,
		       window_start, window_end, concurrency, created_at, updated_at
		FROM waves
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3`, tenantID, projectID, waveID).Scan(
		&w.ID, &w.TenantID, &w.ProjectID, &w.WavePlanID, &w.Name, &w.Sequence, &w.State,
		&w.WindowStart, &w.WindowEnd, &w.Concurrency, &w.CreatedAt, &w.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Wave{}, ErrNotFound
	}
	return w, err
}

// UpdateWaveState transitions a wave's state and optionally snapshots concurrency.
func (s *Store) UpdateWaveState(ctx context.Context, tenantID, projectID, waveID, state string, concurrency int) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE waves
		SET state = $4,
		    concurrency = CASE WHEN $5 > 0 THEN $5 ELSE concurrency END,
		    updated_at = now()
		WHERE tenant_id = $1 AND project_id = $2 AND id = $3`,
		tenantID, projectID, waveID, state, concurrency)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListWaveVMs returns all VM memberships for one wave.
func (s *Store) ListWaveVMs(ctx context.Context, tenantID, projectID, waveID string) ([]WaveVM, error) {
	rows, err := s.q.Query(ctx, `
		SELECT wave_id, project_vm_id, tenant_id, project_id, source_vm_id, membership_status
		FROM wave_vms
		WHERE tenant_id = $1 AND project_id = $2 AND wave_id = $3
		ORDER BY source_vm_id ASC`, tenantID, projectID, waveID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WaveVM
	for rows.Next() {
		var m WaveVM
		if err := rows.Scan(&m.WaveID, &m.ProjectVMID, &m.TenantID, &m.ProjectID, &m.SourceVMID, &m.MembershipStatus); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// LockCompletedWaveVM marks a VM membership as LOCKED_COMPLETED so revisions cannot move it.
func (s *Store) LockCompletedWaveVM(ctx context.Context, tenantID, projectID, sourceVMID string) error {
	_, err := s.q.Exec(ctx, `
		UPDATE wave_vms
		SET membership_status = 'LOCKED_COMPLETED'
		WHERE tenant_id = $1 AND project_id = $2 AND source_vm_id = $3`,
		tenantID, projectID, sourceVMID)
	return err
}

// HasRunningWave reports whether any wave in the project is currently RUNNING.
func (s *Store) HasRunningWave(ctx context.Context, tenantID, projectID, excludeWaveID string) (bool, error) {
	var exists bool
	err := s.q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM waves
			WHERE tenant_id = $1 AND project_id = $2 AND state = 'RUNNING' AND id::text <> $3
		)`, tenantID, projectID, excludeWaveID).Scan(&exists)
	return exists, err
}
