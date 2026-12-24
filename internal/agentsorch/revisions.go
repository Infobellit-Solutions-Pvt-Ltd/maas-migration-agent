package agentsorch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/failurerouter"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/revision"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

var revisionMu sync.Mutex

// RevisionRequest creates a plan revision.
type RevisionRequest struct {
	ParentRevisionID string   `json:"parent_revision_id,omitempty"`
	Stage            string   `json:"stage"`
	ChangeType       string   `json:"change_type,omitempty"`
	Reason           string   `json:"reason"`
	EntityIDs        []string `json:"changed_entity_ids,omitempty"`
	DependencyKeys   []string `json:"dependency_keys,omitempty"`
	ArtifactID       string   `json:"artifact_id,omitempty"`
	ArtifactSHA256   string   `json:"artifact_sha256,omitempty"`
	VisualOnly       bool     `json:"visual_only,omitempty"`
}

func (o *Orchestrator) listRevisionArtifacts(ctx context.Context, tenantID, projectID, kind string) ([]store.Artifact, error) {
	list, err := o.Store.ListArtifacts(ctx, tenantID, projectID, kind)
	if err != nil {
		return nil, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Version < list[j].Version })
	return list, nil
}

// ListRevisions returns immutable plan revisions in creation order.
func (o *Orchestrator) ListRevisions(ctx context.Context, tenantID, projectID string) ([]revision.Revision, error) {
	if _, err := o.Store.GetProject(ctx, tenantID, projectID); err != nil {
		return nil, err
	}
	arts, err := o.listRevisionArtifacts(ctx, tenantID, projectID, revision.KindPlanRevision)
	if err != nil {
		return nil, err
	}
	out := make([]revision.Revision, 0, len(arts))
	for _, a := range arts {
		var r revision.Revision
		if json.Unmarshal(a.PayloadJSON, &r) == nil && r.RevisionID != "" {
			out = append(out, r)
		}
	}
	return out, nil
}

func (o *Orchestrator) writeJSONArtifact(ctx context.Context, tenantID, projectID, kind, schema, parent string, payload any) (store.Artifact, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return store.Artifact{}, err
	}
	sum := sha256.Sum256(body)
	ver, err := o.Store.NextArtifactVersion(ctx, projectID, kind)
	if err != nil {
		return store.Artifact{}, err
	}
	a := store.Artifact{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		Kind: kind, Version: ver, SchemaName: schema, SHA256: hex.EncodeToString(sum[:]),
		PayloadJSON: body, Sensitivity: "normal", Origin: store.OriginSystem,
		ParentArtifactID: parent, ContentType: "application/json",
	}
	if err := o.Store.CreateArtifact(ctx, a); err != nil {
		return store.Artifact{}, err
	}
	return a, nil
}

// CreateRevision records a plan change, invalidates impacted approvals, and supersedes impacted handoffs.
func (o *Orchestrator) CreateRevision(ctx context.Context, tenantID, projectID, actorID string, req RevisionRequest) (revision.Revision, error) {
	revisionMu.Lock()
	defer revisionMu.Unlock()

	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return revision.Revision{}, err
	}
	if _, err := o.Store.GetProject(ctx, tenantID, projectID); err != nil {
		return revision.Revision{}, err
	}
	if strings.TrimSpace(req.Reason) == "" || strings.TrimSpace(req.Stage) == "" {
		return revision.Revision{}, fmt.Errorf("%w: revision requires stage and reason", store.ErrInvalid)
	}
	existing, err := o.ListRevisions(ctx, tenantID, projectID)
	if err != nil {
		return revision.Revision{}, err
	}
	parent := ""
	if len(existing) > 0 {
		parent = existing[len(existing)-1].RevisionID
	}
	if req.ParentRevisionID != "" && req.ParentRevisionID != parent {
		return revision.Revision{}, fmt.Errorf("%w: parent revision %s is not the latest revision %s", store.ErrConflict, req.ParentRevisionID, parent)
	}

	change := revision.Change{
		Stage: req.Stage, Reason: req.Reason, ChangeType: req.ChangeType,
		EntityIDs: req.EntityIDs, DependencyKeys: req.DependencyKeys,
		ArtifactID: req.ArtifactID, ArtifactSHA256: req.ArtifactSHA256, VisualOnly: req.VisualOnly,
	}
	impacted, preserved := revision.Impact(change)
	rev := revision.Revision{
		SchemaVersion:      "plan-revision.v1",
		ProjectID:          projectID,
		RevisionID:         uuid.NewString(),
		Number:             len(existing) + 1,
		ParentRevisionID:   parent,
		ChangedStage:       req.Stage,
		ChangeType:         req.ChangeType,
		Reason:             req.Reason,
		ChangedEntityIDs:   append([]string{}, req.EntityIDs...),
		DependencyKeys:     append([]string{}, req.DependencyKeys...),
		ArtifactID:         req.ArtifactID,
		ArtifactSHA256:     req.ArtifactSHA256,
		ImpactedStages:     impacted,
		PreservedStages:    preserved,
		ApprovalStatus:     revision.ApprovalReRequested,
		SupersededRevision: parent,
		Actor:              actorID,
		CreatedAt:          o.now(),
	}
	if req.VisualOnly {
		rev.ApprovalStatus = "RECORDED"
	}
	for _, stage := range impacted {
		status := revision.ApprovalInvalidated
		if stage == req.Stage {
			status = revision.ApprovalReRequested
		}
		if req.VisualOnly && stage == req.Stage {
			status = revision.ApprovalReRequested
		}
		rev.ApprovalImpacts = append(rev.ApprovalImpacts, revision.ApprovalImpact{
			Stage: stage, Status: status, DependencyKeys: req.DependencyKeys, RevisionID: rev.RevisionID,
		})
	}
	for _, stage := range preserved {
		rev.ApprovalImpacts = append(rev.ApprovalImpacts, revision.ApprovalImpact{Stage: stage, Status: revision.ApprovalGranted})
	}

	if _, err := o.writeJSONArtifact(ctx, tenantID, projectID, revision.KindPlanRevision, "plan-revision.v1", "", rev); err != nil {
		return revision.Revision{}, err
	}

	if !req.VisualOnly {
		for _, stage := range impacted {
			if stage == req.Stage {
				continue
			}
			_ = o.Store.SupersedeHandoffsFrom(ctx, tenantID, projectID, stage)
			st, err := o.Store.GetStage(ctx, tenantID, projectID, stage)
			if err != nil {
				continue
			}
			if st.State == store.StageNotStarted && st.AcceptedOutputArtifactID == "" {
				continue
			}
			st.AcceptedOutputArtifactID = ""
			switch st.State {
			case store.StageCompleted, store.StageAwaitingApproval, store.StageApproved:
				st.State = store.StageReady
				st.PauseReason = "REAPPROVAL_REQUIRED"
			}
			_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
			_ = o.audit(ctx, tenantID, projectID, actorID, "APPROVAL_INVALIDATED", map[string]any{
				"stage": stage, "revision_id": rev.RevisionID, "dependency_keys": req.DependencyKeys,
			})
		}
		if st, err := o.Store.GetStage(ctx, tenantID, projectID, req.Stage); err == nil {
			if st.State == store.StageCompleted || st.State == store.StageApproved {
				st.PauseReason = "REAPPROVAL_REQUIRED"
				_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
			}
		}
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "PLAN_REVISION_CREATED", map[string]any{
		"revision_id": rev.RevisionID, "number": rev.Number, "parent_revision_id": parent,
		"changed_stage": req.Stage, "reason": req.Reason, "impacted_stages": impacted,
		"preserved_stages": preserved, "changed_entity_ids": req.EntityIDs, "dependency_keys": req.DependencyKeys,
	})
	return rev, nil
}

// CompareRevisions diffs two revisions of a project.
func (o *Orchestrator) CompareRevisions(ctx context.Context, tenantID, projectID, a, b string) (revision.Comparison, error) {
	list, err := o.ListRevisions(ctx, tenantID, projectID)
	if err != nil {
		return revision.Comparison{}, err
	}
	var ra, rb *revision.Revision
	for i := range list {
		if list[i].RevisionID == a || fmt.Sprint(list[i].Number) == a {
			ra = &list[i]
		}
		if list[i].RevisionID == b || fmt.Sprint(list[i].Number) == b {
			rb = &list[i]
		}
	}
	if ra == nil || rb == nil {
		return revision.Comparison{}, store.ErrNotFound
	}
	return revision.Compare(*ra, *rb), nil
}

// InvalidateApproval records selective invalidation of an approval.
func (o *Orchestrator) InvalidateApproval(ctx context.Context, tenantID, projectID, approvalID, stage, reason, actorID string) (revision.Revision, error) {
	appr, err := o.Store.GetApproval(ctx, tenantID, approvalID)
	if err != nil {
		return revision.Revision{}, err
	}
	if appr.ProjectID != projectID {
		return revision.Revision{}, store.ErrNotFound
	}
	if stage == "" {
		stage = stageagent.StageTargetDesign
	}
	if reason == "" {
		reason = "approval invalidated"
	}
	rev, err := o.CreateRevision(ctx, tenantID, projectID, actorID, RevisionRequest{
		Stage: stage, ChangeType: "approval_invalidation", Reason: reason,
		EntityIDs: []string{approvalID},
	})
	if err != nil {
		return revision.Revision{}, err
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "APPROVAL_INVALIDATED", map[string]any{
		"approval_id": approvalID, "stage": stage, "revision_id": rev.RevisionID, "previous_status": appr.Status,
	})
	return rev, nil
}

// FailureRoute is a persisted routing decision for a failed check.
type FailureRoute struct {
	SchemaVersion      string   `json:"schema_version"`
	ID                 string   `json:"id"`
	FailureID          string   `json:"failure_id"`
	ProjectID          string   `json:"project_id"`
	SourceStage        string   `json:"source_stage,omitempty"`
	ResponsibleStage   string   `json:"responsible_stage"`
	AffectedEntityIDs  []string `json:"affected_entity_ids"`
	FindingCategory    string   `json:"finding_category,omitempty"`
	EvidenceRefs       []string `json:"evidence_refs"`
	RequiredCorrection string   `json:"required_correction"`
	SuggestedAction    string   `json:"suggested_action"`
	HumanInputRequired bool     `json:"human_input_required"`
	Escalate           bool     `json:"escalate"`
	CreatedAt          string   `json:"created_at"`
}

// RouteFailureRequest is the body of a failure routing request.
type RouteFailureRequest struct {
	SourceStage       string   `json:"source_stage,omitempty"`
	Codes             []string `json:"codes,omitempty"`
	Category          string   `json:"category,omitempty"`
	AffectedEntityIDs []string `json:"affected_entity_ids,omitempty"`
	EvidenceRefs      []string `json:"evidence_refs,omitempty"`
	Message           string   `json:"message,omitempty"`
}

// RouteFailure diagnoses a failed check and records the responsible stage without rerunning it.
func (o *Orchestrator) RouteFailure(ctx context.Context, tenantID, projectID, failureID, actorID string, req RouteFailureRequest) (FailureRoute, error) {
	if err := o.Store.EnsureNotFrozen(ctx, tenantID); err != nil {
		return FailureRoute{}, err
	}
	if _, err := o.Store.GetProject(ctx, tenantID, projectID); err != nil {
		return FailureRoute{}, err
	}
	route := failurerouter.Route(failurerouter.RouteInput{
		FailureID: failureID, SourceStage: req.SourceStage, Codes: req.Codes, Category: req.Category,
		AffectedEntityIDs: req.AffectedEntityIDs, EvidenceRefs: req.EvidenceRefs, Message: req.Message,
	})
	rec := FailureRoute{
		SchemaVersion: "failure-route.v1", ID: uuid.NewString(), FailureID: failureID, ProjectID: projectID,
		SourceStage: req.SourceStage, ResponsibleStage: route.ResponsibleStage,
		AffectedEntityIDs: route.AffectedEntityIDs, FindingCategory: route.FindingCategory,
		EvidenceRefs: route.EvidenceRefs, RequiredCorrection: route.RequiredCorrection,
		SuggestedAction: route.SuggestedAction, HumanInputRequired: route.HumanInputRequired,
		Escalate: route.Escalate, CreatedAt: o.now().Format("2006-01-02T15:04:05Z07:00"),
	}
	if _, err := o.writeJSONArtifact(ctx, tenantID, projectID, revision.KindFailureRoute, "failure-route.v1", "", rec); err != nil {
		return FailureRoute{}, err
	}
	if route.Escalate {
		esc := store.EngineeringEscalation{
			ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, SourceStage: firstNonEmptyStage(req.SourceStage),
			Category: "UNSUPPORTED", Description: route.RequiredCorrection, AssignedEngineeringRole: store.RoleEngineer,
			Status: "OPEN", AffectedResourceIDs: store.MustJSON(route.AffectedEntityIDs), EvidenceRefs: store.MustJSON(route.EvidenceRefs),
		}
		_ = o.Store.CreateEscalation(ctx, esc)
	} else if st, err := o.Store.GetStage(ctx, tenantID, projectID, route.ResponsibleStage); err == nil {
		if _, revErr := o.CreateRevision(ctx, tenantID, projectID, actorID, RevisionRequest{
			Stage: route.ResponsibleStage, ChangeType: "failed_check", Reason: route.RequiredCorrection,
			EntityIDs: route.AffectedEntityIDs, DependencyKeys: []string{"check:" + failureID},
		}); revErr != nil {
			return FailureRoute{}, revErr
		}
		st, err = o.Store.GetStage(ctx, tenantID, projectID, route.ResponsibleStage)
		if err == nil && st.State != store.StageRunning {
			st.PauseReason = "REAPPROVAL_REQUIRED"
			if st.State == store.StageCompleted || st.State == store.StageApproved {
				st.State = store.StageAwaitingInput
			}
			_ = o.Store.UpdateStage(ctx, tenantID, st, st.StateVersion)
		}
	}
	_ = o.audit(ctx, tenantID, projectID, actorID, "FAILURE_ROUTED", map[string]any{
		"failure_id": failureID, "route_id": rec.ID, "source_stage": req.SourceStage,
		"responsible_stage": route.ResponsibleStage, "affected_entity_ids": route.AffectedEntityIDs,
		"required_correction": route.RequiredCorrection, "human_input_required": route.HumanInputRequired,
	})
	return rec, nil
}

func firstNonEmptyStage(s string) string {
	if s == "" {
		return stageagent.StageTargetDesign
	}
	return s
}

// ListFailureRoutes returns recorded failure routing decisions.
func (o *Orchestrator) ListFailureRoutes(ctx context.Context, tenantID, projectID string) ([]FailureRoute, error) {
	arts, err := o.listRevisionArtifacts(ctx, tenantID, projectID, revision.KindFailureRoute)
	if err != nil {
		return nil, err
	}
	out := make([]FailureRoute, 0, len(arts))
	for _, a := range arts {
		var r FailureRoute
		if json.Unmarshal(a.PayloadJSON, &r) == nil && r.ID != "" {
			out = append(out, r)
		}
	}
	return out, nil
}

func (o *Orchestrator) recordOverlayRevision(ctx context.Context, tenantID, projectID, actorID, reason string, overlay stageagent.Overlay, artifactID string) error {
	fields := []revision.OverlayField{}
	entities := []string{}
	for _, c := range overlay.Corrections {
		fields = append(fields, revision.OverlayField{ResourceKey: c.ResourceKey, Field: c.Field, Kind: "correction"})
		entities = append(entities, c.ResourceKey)
	}
	for _, c := range overlay.AddedComponents {
		fields = append(fields, revision.OverlayField{ResourceKey: c.Kind + ":" + c.ID, Kind: "component"})
		entities = append(entities, c.Kind+":"+c.ID)
	}
	if len(fields) == 0 {
		return nil
	}
	if reason == "" {
		reason = "source design overlay edit"
	}
	_, err := o.CreateRevision(ctx, tenantID, projectID, actorID, RevisionRequest{
		Stage: revision.StageSourceDesign, ChangeType: "overlay", Reason: reason,
		EntityIDs: entities, DependencyKeys: revision.DependencyKeysFromOverlay(fields), ArtifactID: artifactID,
	})
	return err
}
