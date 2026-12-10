package store

import (
	"context"
	"encoding/json"
	"sync"
	"time"
)

// Memory is an in-process Store for tests and local runs without Postgres.
type Memory struct {
	mu sync.Mutex

	tenants      map[string]Tenant
	users        map[string]User
	memberships  []Membership
	projects     map[string]Project
	vms          map[string][]ProjectVM
	stages       map[string]Stage // key tenant|project|type
	executions   map[string]AgentExecution
	artifacts    map[string]Artifact
	artVersions  map[string]int // project|kind -> next version-1 max
	handoffs     map[string]Handoff
	approvals    map[string]Approval
	validations  map[string]StageValidation
	decisions    map[string]StageDecision
	tools        []ToolInvocation
	audits       []AuditEvent
	escalations  map[string]EngineeringEscalation
	tasks        map[string]Task
	attemptSeq   map[string]int
}

// NewMemory returns an empty memory store.
func NewMemory() *Memory {
	return &Memory{
		tenants:     map[string]Tenant{},
		users:       map[string]User{},
		projects:    map[string]Project{},
		vms:         map[string][]ProjectVM{},
		stages:      map[string]Stage{},
		executions:  map[string]AgentExecution{},
		artifacts:   map[string]Artifact{},
		artVersions: map[string]int{},
		handoffs:    map[string]Handoff{},
		approvals:   map[string]Approval{},
		validations: map[string]StageValidation{},
		decisions:   map[string]StageDecision{},
		escalations: map[string]EngineeringEscalation{},
		tasks:       map[string]Task{},
		attemptSeq:  map[string]int{},
	}
}

func stageKey(tenantID, projectID, stageType string) string {
	return tenantID + "|" + projectID + "|" + stageType
}

func artKey(projectID, kind string) string { return projectID + "|" + kind }

func (m *Memory) EnsureNotFrozen(_ context.Context, tenantID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tenants[tenantID]
	if !ok {
		return ErrNotFound
	}
	if t.Status == TenantFrozen {
		return ErrTenantFrozen
	}
	return nil
}

func (m *Memory) CreateTenant(_ context.Context, t Tenant) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tenants[t.ID]; ok {
		return ErrConflict
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	if t.Status == "" {
		t.Status = TenantActive
	}
	m.tenants[t.ID] = t
	return nil
}

func (m *Memory) GetTenant(_ context.Context, id string) (Tenant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tenants[id]
	if !ok {
		return Tenant{}, ErrNotFound
	}
	return t, nil
}

func (m *Memory) FreezeTenant(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tenants[id]
	if !ok {
		return ErrNotFound
	}
	t.Status = TenantFrozen
	m.tenants[id] = t
	return nil
}

func (m *Memory) CreateUser(_ context.Context, u User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.users[u.ID]; ok {
		return ErrConflict
	}
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}
	m.users[u.ID] = u
	return nil
}

func (m *Memory) CreateMembership(_ context.Context, mem Membership) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.memberships = append(m.memberships, mem)
	return nil
}

func (m *Memory) RoleFor(_ context.Context, tenantID, userID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mem := range m.memberships {
		if mem.TenantID == tenantID && mem.UserID == userID {
			return mem.Role, nil
		}
	}
	return "", ErrNotFound
}

func (m *Memory) HasRole(_ context.Context, tenantID, userID string, roles ...string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	want := map[string]bool{}
	for _, r := range roles {
		want[r] = true
	}
	for _, mem := range m.memberships {
		if mem.TenantID == tenantID && mem.UserID == userID && want[mem.Role] {
			return true
		}
	}
	return false
}

func (m *Memory) CreateProject(_ context.Context, p Project, vms []ProjectVM, stages []Stage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.projects[p.ID]; ok {
		return ErrConflict
	}
	now := time.Now().UTC()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if p.ProjectVersion == 0 {
		p.ProjectVersion = 1
	}
	if p.Status == "" {
		p.Status = ProjectCreated
	}
	m.projects[p.ID] = p
	m.vms[p.ID] = append([]ProjectVM(nil), vms...)
	for _, s := range stages {
		if s.State == "" {
			s.State = StageReady
		}
		if s.StateVersion == 0 {
			s.StateVersion = 1
		}
		s.TenantID = p.TenantID
		s.ProjectID = p.ID
		s.CreatedAt = now
		s.UpdatedAt = now
		m.stages[stageKey(p.TenantID, p.ID, s.StageType)] = s
	}
	return nil
}

func (m *Memory) GetProject(_ context.Context, tenantID, projectID string) (Project, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[projectID]
	if !ok || p.TenantID != tenantID {
		return Project{}, ErrNotFound
	}
	return p, nil
}

func (m *Memory) UpdateProjectStatus(_ context.Context, tenantID, projectID, status string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[projectID]
	if !ok || p.TenantID != tenantID {
		return ErrNotFound
	}
	p.Status = status
	p.UpdatedAt = time.Now().UTC()
	p.ProjectVersion++
	m.projects[projectID] = p
	return nil
}

func (m *Memory) ListProjectVMs(_ context.Context, tenantID, projectID string) ([]ProjectVM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.projects[projectID]
	if !ok || p.TenantID != tenantID {
		return nil, ErrNotFound
	}
	return append([]ProjectVM(nil), m.vms[projectID]...), nil
}

func (m *Memory) GetStage(_ context.Context, tenantID, projectID, stageType string) (Stage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.stages[stageKey(tenantID, projectID, stageType)]
	if !ok {
		return Stage{}, ErrNotFound
	}
	return s, nil
}

func (m *Memory) UpdateStage(_ context.Context, tenantID string, stage Stage, expectedVersion int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := stageKey(tenantID, stage.ProjectID, stage.StageType)
	cur, ok := m.stages[key]
	if !ok {
		return ErrNotFound
	}
	if cur.StateVersion != expectedVersion {
		return ErrStageVersionMismatch
	}
	stage.StateVersion = expectedVersion + 1
	stage.UpdatedAt = time.Now().UTC()
	stage.TenantID = tenantID
	m.stages[key] = stage
	return nil
}

func (m *Memory) NextAttemptNo(_ context.Context, stageID string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.attemptSeq[stageID]++
	return m.attemptSeq[stageID], nil
}

func (m *Memory) CreateExecution(_ context.Context, e AgentExecution) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.executions[e.ID]; ok {
		return ErrConflict
	}
	for _, other := range m.executions {
		if other.StageID == e.StageID && other.State == ExecRunning {
			return ErrConflict
		}
	}
	if e.StartedAt.IsZero() {
		e.StartedAt = time.Now().UTC()
	}
	m.executions[e.ID] = e
	return nil
}

func (m *Memory) UpdateExecution(_ context.Context, e AgentExecution) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.executions[e.ID]; !ok {
		return ErrNotFound
	}
	m.executions[e.ID] = e
	return nil
}

func (m *Memory) GetExecution(_ context.Context, tenantID, executionID string) (AgentExecution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.executions[executionID]
	if !ok || e.TenantID != tenantID {
		return AgentExecution{}, ErrNotFound
	}
	return e, nil
}

func (m *Memory) ListExecutions(_ context.Context, tenantID, stageID string) ([]AgentExecution, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []AgentExecution{}
	for _, e := range m.executions {
		if e.TenantID == tenantID && e.StageID == stageID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *Memory) NextArtifactVersion(_ context.Context, projectID, kind string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.artVersions[artKey(projectID, kind)]++
	return m.artVersions[artKey(projectID, kind)], nil
}

func (m *Memory) CreateArtifact(_ context.Context, a Artifact) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.artifacts[a.ID]; ok {
		return ErrConflict
	}
	for _, other := range m.artifacts {
		if other.ProjectID == a.ProjectID && other.Kind == a.Kind && other.Version == a.Version {
			return ErrConflict
		}
	}
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	if a.ContentType == "" {
		a.ContentType = "application/json"
	}
	if len(a.PayloadJSON) > 0 && len(a.PayloadBytes) == 0 {
		a.PayloadBytes = append([]byte(nil), a.PayloadJSON...)
	}
	m.artifacts[a.ID] = a
	if m.artVersions[artKey(a.ProjectID, a.Kind)] < a.Version {
		m.artVersions[artKey(a.ProjectID, a.Kind)] = a.Version
	}
	return nil
}

func (m *Memory) GetArtifact(_ context.Context, tenantID, artifactID string) (Artifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.artifacts[artifactID]
	if !ok || a.TenantID != tenantID {
		return Artifact{}, ErrNotFound
	}
	return a, nil
}

func (m *Memory) GetArtifactByKindVersion(_ context.Context, tenantID, projectID, kind string, version int) (Artifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.artifacts {
		if a.TenantID == tenantID && a.ProjectID == projectID && a.Kind == kind && a.Version == version {
			return a, nil
		}
	}
	return Artifact{}, ErrNotFound
}

func (m *Memory) ListArtifacts(_ context.Context, tenantID, projectID, kind string) ([]Artifact, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Artifact{}
	for _, a := range m.artifacts {
		if a.TenantID == tenantID && a.ProjectID == projectID && (kind == "" || a.Kind == kind) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (m *Memory) CreateHandoff(_ context.Context, h Handoff) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, other := range m.handoffs {
		if other.ProjectID == h.ProjectID && other.FromStage == h.FromStage && other.ToStage == h.ToStage && other.Status == HandoffActive {
			return ErrConflict
		}
	}
	if h.CreatedAt.IsZero() {
		h.CreatedAt = time.Now().UTC()
	}
	if h.Status == "" {
		h.Status = HandoffActive
	}
	m.handoffs[h.ID] = h
	return nil
}

func (m *Memory) SupersedeHandoffsFrom(_ context.Context, tenantID, projectID, fromStage string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, h := range m.handoffs {
		if h.TenantID == tenantID && h.ProjectID == projectID && h.FromStage == fromStage && h.Status == HandoffActive {
			h.Status = HandoffSuperseded
			m.handoffs[id] = h
		}
	}
	return nil
}

func (m *Memory) ListHandoffs(_ context.Context, tenantID, projectID string) ([]Handoff, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Handoff{}
	for _, h := range m.handoffs {
		if h.TenantID == tenantID && h.ProjectID == projectID {
			out = append(out, h)
		}
	}
	return out, nil
}

func (m *Memory) CreateApproval(_ context.Context, a Approval) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now().UTC()
	}
	m.approvals[a.ID] = a
	return nil
}

func (m *Memory) GetApproval(_ context.Context, tenantID, approvalID string) (Approval, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.approvals[approvalID]
	if !ok || a.TenantID != tenantID {
		return Approval{}, ErrNotFound
	}
	return a, nil
}

func (m *Memory) CreateValidation(_ context.Context, v StageValidation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v.CreatedAt.IsZero() {
		v.CreatedAt = time.Now().UTC()
	}
	m.validations[v.ID] = v
	return nil
}

func (m *Memory) LatestValidation(_ context.Context, tenantID, stageID string) (StageValidation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best StageValidation
	found := false
	for _, v := range m.validations {
		if v.TenantID == tenantID && v.StageID == stageID {
			if !found || v.CreatedAt.After(best.CreatedAt) || (v.CreatedAt.Equal(best.CreatedAt) && v.ID > best.ID) {
				best = v
				found = true
			}
		}
	}
	if !found {
		return StageValidation{}, ErrNotFound
	}
	return best, nil
}

func (m *Memory) GetValidationByExecution(_ context.Context, tenantID, executionID string) (StageValidation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.validations {
		if v.TenantID == tenantID && v.ExecutionID == executionID {
			return v, nil
		}
	}
	return StageValidation{}, ErrNotFound
}

func (m *Memory) CreateDecision(_ context.Context, d StageDecision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	if d.Status == "" {
		d.Status = DecisionOpen
	}
	m.decisions[d.ID] = d
	return nil
}

func (m *Memory) ListDecisions(_ context.Context, tenantID, projectID, status string) ([]StageDecision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []StageDecision{}
	for _, d := range m.decisions {
		if d.TenantID == tenantID && d.ProjectID == projectID && (status == "" || d.Status == status) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *Memory) GetDecision(_ context.Context, tenantID, decisionID string) (StageDecision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.decisions[decisionID]
	if !ok || d.TenantID != tenantID {
		return StageDecision{}, ErrNotFound
	}
	return d, nil
}

func (m *Memory) UpdateDecision(_ context.Context, d StageDecision) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.decisions[d.ID]; !ok {
		return ErrNotFound
	}
	m.decisions[d.ID] = d
	return nil
}

func (m *Memory) CreateToolInvocation(_ context.Context, t ToolInvocation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.StartedAt.IsZero() {
		t.StartedAt = time.Now().UTC()
	}
	m.tools = append(m.tools, t)
	return nil
}

func (m *Memory) ListToolInvocations(_ context.Context, tenantID, projectID, executionID string) ([]ToolInvocation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []ToolInvocation{}
	for _, t := range m.tools {
		if t.TenantID != tenantID || t.ProjectID != projectID {
			continue
		}
		if executionID != "" && t.ExecutionID != executionID {
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

func (m *Memory) AppendAudit(_ context.Context, e AuditEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	m.audits = append(m.audits, e)
	return nil
}

func (m *Memory) ListAudit(_ context.Context, tenantID, projectID string) ([]AuditEvent, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []AuditEvent{}
	for _, e := range m.audits {
		if e.TenantID == tenantID && e.ProjectID == projectID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *Memory) CreateEscalation(_ context.Context, e EngineeringEscalation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	if e.Status == "" {
		e.Status = EscalationOpen
	}
	m.escalations[e.ID] = e
	return nil
}

func (m *Memory) GetEscalation(_ context.Context, tenantID, escalationID string) (EngineeringEscalation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.escalations[escalationID]
	if !ok || e.TenantID != tenantID {
		return EngineeringEscalation{}, ErrNotFound
	}
	return e, nil
}

func (m *Memory) ListEscalations(_ context.Context, tenantID, projectID string) ([]EngineeringEscalation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []EngineeringEscalation{}
	for _, e := range m.escalations {
		if e.TenantID == tenantID && e.ProjectID == projectID {
			out = append(out, e)
		}
	}
	return out, nil
}

func (m *Memory) UpdateEscalation(_ context.Context, e EngineeringEscalation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.escalations[e.ID]
	if !ok || cur.TenantID != e.TenantID {
		return ErrNotFound
	}
	m.escalations[e.ID] = e
	return nil
}

func (m *Memory) CreateTask(_ context.Context, t Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now().UTC()
	}
	m.tasks[t.ID] = t
	return nil
}

func (m *Memory) UpdateTask(_ context.Context, t Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.tasks[t.ID]; !ok {
		return ErrNotFound
	}
	m.tasks[t.ID] = t
	return nil
}

func (m *Memory) GetTaskByStage(_ context.Context, tenantID, projectID, stageID string) (Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best Task
	found := false
	for _, t := range m.tasks {
		if t.TenantID == tenantID && t.ProjectID == projectID && t.StageID == stageID {
			if !found || t.CreatedAt.After(best.CreatedAt) {
				best = t
				found = true
			}
		}
	}
	if !found {
		return Task{}, ErrNotFound
	}
	return best, nil
}

func (m *Memory) ListExpiredLeases(_ context.Context, now time.Time) ([]Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Task{}
	for _, t := range m.tasks {
		if t.State == TaskRunning && t.LeaseExpiresAt != nil && t.LeaseExpiresAt.Before(now) {
			out = append(out, t)
		}
	}
	return out, nil
}

// MustJSON is a test helper.
func MustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
