// Package real adapts the real Stages 1-4 agents (internal/discovery,
// internal/sourcedesign, internal/profilemapping, internal/targetdesign)
// behind internal/orchestrator/contract.StageAgent using internal/toolgateway.
package real

import (
	"context"
	"errors"

	"github.com/google/uuid"

	orchstore "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
)

// storeBridge adapts *orchstore.Store to the subset of internal/store.Store
// invoked by internal/toolgateway (platform tools + gateway audit/freeze checks).
type storeBridge struct {
	store.Store
	s *orchstore.Store
}

func newStoreBridge(s *orchstore.Store) store.Store {
	return &storeBridge{s: s}
}

func (b *storeBridge) EnsureNotFrozen(ctx context.Context, tenantID string) error {
	t, err := b.s.GetTenant(ctx, tenantID)
	if err != nil {
		if errors.Is(err, orchstore.ErrNotFound) {
			return nil
		}
		return err
	}
	if t.Status == "FROZEN" {
		return store.ErrTenantFrozen
	}
	return nil
}

func (b *storeBridge) GetProject(ctx context.Context, tenantID, projectID string) (store.Project, error) {
	p, err := b.s.GetProject(ctx, tenantID, projectID)
	if err != nil {
		if errors.Is(err, orchstore.ErrNotFound) {
			return store.Project{}, store.ErrNotFound
		}
		return store.Project{}, err
	}
	return store.Project{
		ID:            p.ID,
		TenantID:      p.TenantID,
		Name:          p.Name,
		Status:        p.Status,
		ExecutionMode: p.ExecutionMode,
		AccountRef:    p.AccountRef,
		CreatedBy:     p.CreatedBy,
		CreatedAt:     p.CreatedAt,
		UpdatedAt:     p.UpdatedAt,
	}, nil
}

func (b *storeBridge) ListProjectVMs(ctx context.Context, tenantID, projectID string) ([]store.ProjectVM, error) {
	vms, err := b.s.ListVMs(ctx, tenantID, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]store.ProjectVM, 0, len(vms))
	for _, vm := range vms {
		target := ""
		if vm.TargetVSIID != nil {
			target = *vm.TargetVSIID
		}
		out = append(out, store.ProjectVM{
			ID:             vm.ID,
			TenantID:       vm.TenantID,
			ProjectID:      vm.ProjectID,
			SourceVMID:     vm.SourceVMID,
			TargetVSIID:    target,
			LifecycleState: vm.LifecycleState,
		})
	}
	return out, nil
}

func (b *storeBridge) GetArtifact(ctx context.Context, tenantID, artifactID string) (store.Artifact, error) {
	a, err := b.s.GetArtifactByID(ctx, tenantID, artifactID)
	if err != nil {
		if errors.Is(err, orchstore.ErrNotFound) {
			return store.Artifact{}, store.ErrNotFound
		}
		return store.Artifact{}, err
	}
	return mapArtifactFromOrch(a), nil
}

func (b *storeBridge) GetArtifactByKindVersion(ctx context.Context, tenantID, projectID, kind string, version int) (store.Artifact, error) {
	a, err := b.s.GetArtifactByKindVersion(ctx, tenantID, projectID, kind, version)
	if err != nil {
		if errors.Is(err, orchstore.ErrNotFound) {
			return store.Artifact{}, store.ErrNotFound
		}
		return store.Artifact{}, err
	}
	return mapArtifactFromOrch(a), nil
}

func (b *storeBridge) NextArtifactVersion(ctx context.Context, projectID, kind string) (int, error) {
	return b.s.NextArtifactVersion(ctx, projectID, kind)
}

func (b *storeBridge) CreateArtifact(ctx context.Context, a store.Artifact) error {
	var execID *string
	if a.CreatedByExecutionID != "" {
		v := a.CreatedByExecutionID
		execID = &v
	}
	var parentID *string
	if a.ParentArtifactID != "" {
		v := a.ParentArtifactID
		parentID = &v
	}
	return b.s.InsertArtifactWithID(ctx, orchstore.Artifact{
		ID:                   a.ID,
		TenantID:             a.TenantID,
		ProjectID:            a.ProjectID,
		Kind:                 a.Kind,
		Version:              a.Version,
		ContentType:          a.ContentType,
		SHA256:               a.SHA256,
		SchemaName:           a.SchemaName,
		PayloadJSON:          a.PayloadJSON,
		PayloadBytes:         a.PayloadBytes,
		Sensitivity:          a.Sensitivity,
		Origin:               a.Origin,
		ParentArtifactID:     parentID,
		CreatedByExecutionID: execID,
	})
}

func (b *storeBridge) CreateToolInvocation(_ context.Context, _ store.ToolInvocation) error {
	// Tool invocation telemetry is handled by orchestrator observability/audit.
	return nil
}

func (b *storeBridge) AppendAudit(ctx context.Context, e store.AuditEvent) error {
	id := e.ID
	if id == "" {
		id = uuid.NewString()
	}
	var pid *string
	if e.ProjectID != "" {
		v := e.ProjectID
		pid = &v
	}
	actor := e.ActorID
	if actor == "" {
		actor = "toolgateway"
	}
	action := e.EventType
	if action == "" {
		action = "TOOL_EVENT"
	}
	return b.s.InsertAudit(ctx, orchstore.AuditEvent{
		ID:        id,
		TenantID:  e.TenantID,
		ProjectID: pid,
		Actor:     actor,
		Action:    action,
		Checksums: e.Payload,
	})
}

func mapArtifactFromOrch(a orchstore.Artifact) store.Artifact {
	execID := ""
	if a.CreatedByExecutionID != nil {
		execID = *a.CreatedByExecutionID
	}
	parentID := ""
	if a.ParentArtifactID != nil {
		parentID = *a.ParentArtifactID
	}
	return store.Artifact{
		ID:                   a.ID,
		TenantID:             a.TenantID,
		ProjectID:            a.ProjectID,
		Kind:                 a.Kind,
		Version:              a.Version,
		ContentType:          a.ContentType,
		SHA256:               a.SHA256,
		SchemaName:           a.SchemaName,
		PayloadJSON:          a.PayloadJSON,
		PayloadBytes:         a.PayloadBytes,
		Sensitivity:          a.Sensitivity,
		Origin:               a.Origin,
		ParentArtifactID:     parentID,
		CreatedByExecutionID: execID,
		CreatedAt:            a.CreatedAt,
	}
}
