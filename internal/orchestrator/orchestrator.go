package orchestrator

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/gateway"
	mearsync "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/rsync"
	meatf "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/terraform"
	meaval "github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/mea/validation"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/agents"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/notify"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/observability"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// Orchestrator keeps two-VM project context, saves stage history, and hands work
// between the five agents.
type Orchestrator struct {
	store     *store.Store
	agents    map[string]StageAgent
	gateway   *gateway.Gateway
	engine    *meatf.Engine
	rsync     *mearsync.Engine
	now       func() time.Time
	jwtSecret string
	obs       *observability.Telemetry
	notify    *notify.Service
}

// New constructs an Orchestrator. agents may be nil to use the contract registry.
func New(st *store.Store, registry map[string]StageAgent) (*Orchestrator, error) {
	if st == nil {
		return nil, errors.New("store is required")
	}
	engine := meatf.NewEngine(meatf.Config{})
	rsyncEng := mearsync.NewEngine(mearsync.Config{})
	gw := gateway.NewWithRsync(engine, rsyncEng, meaval.New(), approvalBridge{store: st})
	merged := agents.Registry(artifactBridge{store: st}, plannerBridge{gw: gw})
	if registry != nil {
		for stage, agent := range registry {
			if stage == stageMigration {
				// Keep MEA bound to this store's Tool Gateway planner.
				continue
			}
			merged[stage] = agent
		}
	}
	for _, stage := range stageOrder {
		agent, ok := merged[stage]
		if !ok || agent == nil || agent.Stage() != stage || agent.AgentID() != stageAgentID[stage] {
			return nil, fmt.Errorf("stage agent for %s is required", stage)
		}
	}
	return &Orchestrator{
		store: st, agents: merged, gateway: gw, engine: engine, rsync: rsyncEng,
		now: func() time.Time { return time.Now().UTC() },
	}, nil
}

// SetTelemetry attaches best-effort observability. Nil disables emission.
func (o *Orchestrator) SetTelemetry(tel *observability.Telemetry) {
	if o != nil {
		o.obs = tel
	}
}

// Telemetry returns the attached telemetry bundle (may be nil).
func (o *Orchestrator) Telemetry() *observability.Telemetry {
	if o == nil {
		return nil
	}
	return o.obs
}

// AgentRegistry returns a shallow copy of the stage agent map for tests.
func (o *Orchestrator) AgentRegistry() map[string]StageAgent {
	out := make(map[string]StageAgent, len(o.agents))
	for k, v := range o.agents {
		out[k] = v
	}
	return out
}

// PingDB checks PostgreSQL connectivity for /healthz.
func (o *Orchestrator) PingDB(ctx context.Context) error {
	if o == nil || o.store == nil {
		return errors.New("orchestrator is closed")
	}
	return o.store.Ping(ctx)
}

type artifactBridge struct{ store *store.Store }

func (b artifactBridge) ReadArtifact(ctx context.Context, tenantID, projectID, artifactID string) ([]byte, string, string, error) {
	a, err := b.store.GetArtifact(ctx, tenantID, projectID, artifactID)
	if err != nil {
		return nil, "", "", err
	}
	return a.PayloadBytes, a.SchemaName, a.SHA256, nil
}

func (b artifactBridge) WriteJSONArtifact(ctx context.Context, tenantID, projectID, executionID, kind, schema string, payload []byte) (string, int, string, error) {
	if containsSecret(payload) {
		return "", 0, "", errors.New("secret material is not allowed in artifacts")
	}
	execID := executionID
	a, err := b.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID:             tenantID,
		ProjectID:            projectID,
		Kind:                 kind,
		SchemaName:           schema,
		Payload:              payload,
		Sensitivity:          sensitivityFor(kind),
		Origin:               "AGENT",
		CreatedByExecutionID: &execID,
	})
	if err != nil {
		return "", 0, "", err
	}
	return a.ID, a.Version, a.SHA256, nil
}

func sensitivityFor(kind string) string {
	switch kind {
	case "discovery-output", "source-design-diagram", "target-design-diagram":
		return "restricted"
	default:
		return "normal"
	}
}

// CreateProject stores two-VM context and the five stages.
func (o *Orchestrator) CreateProject(ctx context.Context, actor Actor, req CreateProjectRequest) (ProjectView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ProjectView{}, err
	}
	if err := requireOperate(actor); err != nil {
		return ProjectView{}, err
	}
	req.Name = strings.TrimSpace(req.Name)
	req.TargetRegion = strings.TrimSpace(req.TargetRegion)
	req.TargetZone = strings.TrimSpace(req.TargetZone)
	if req.Name == "" {
		return ProjectView{}, errValidation("name is required", ErrorDetail{Field: "name", Issue: "required"})
	}
	if req.ExecutionMode != modeGuided && req.ExecutionMode != modeAutonomous {
		return ProjectView{}, errValidation("execution_mode must be GUIDED or AUTONOMOUS", ErrorDetail{Field: "execution_mode", Issue: "unsupported"})
	}
	if len(req.SourceVMIDs) != 2 {
		return ProjectView{}, errValidation("exactly two source VMs are required", ErrorDetail{Field: "source_vm_ids", Issue: "must contain exactly two ids"})
	}
	seen := map[string]struct{}{}
	for _, id := range req.SourceVMIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			return ProjectView{}, errValidation("source VM ids must be non-empty", ErrorDetail{Field: "source_vm_ids", Issue: "empty id"})
		}
		if _, ok := seen[id]; ok {
			return ProjectView{}, errValidation("source VM ids must be unique", ErrorDetail{Field: "source_vm_ids", Issue: "duplicate id"})
		}
		seen[id] = struct{}{}
	}
	if req.TargetRegion == "" || req.TargetZone == "" {
		return ProjectView{}, errValidation("target region and zone are required")
	}

	var view ProjectView
	err = o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.EnsureTenant(ctx, actor.TenantID); err != nil {
			return err
		}
		if err := o.requireMutable(ctx, tx, actor); err != nil {
			return err
		}
		project := store.Project{
			ID:             uuid.NewString(),
			TenantID:       actor.TenantID,
			Name:           req.Name,
			Status:         statusCreated,
			ExecutionMode:  req.ExecutionMode,
			ProjectVersion: 1,
			SourceVMIDs:    []string{strings.TrimSpace(req.SourceVMIDs[0]), strings.TrimSpace(req.SourceVMIDs[1])},
			TargetRegion:   req.TargetRegion,
			TargetZone:     req.TargetZone,
			AccountRef:     uuid.NewString(),
			CreatedBy:      actor.UserID,
		}
		vms := []store.VM{
			{ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID, SourceVMID: project.SourceVMIDs[0], LifecycleState: "SELECTED"},
			{ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID, SourceVMID: project.SourceVMIDs[1], LifecycleState: "SELECTED"},
		}
		stages := make([]store.Stage, 0, len(stageOrder))
		for i, stageType := range stageOrder {
			state := stateNotStarted
			if i == 0 {
				state = stateReady
			}
			stages = append(stages, store.Stage{
				ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID,
				StageType: stageType, State: state, StateVersion: 1,
			})
		}
		if err := tx.InsertProject(ctx, project, vms, stages); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "duplicate") || strings.Contains(err.Error(), "unique") {
				return errConflict("tenant already has a project", ErrorDetail{Field: "tenant_id", Issue: "one project per tenant"})
			}
			return err
		}
		if _, err := o.writeContextSnapshot(ctx, tx, actor, project, vms, nil); err != nil {
			return err
		}
		if err := o.audit(ctx, tx, actor, project.ID, "PROJECT_CREATED", project.ID, "CREATED", nil); err != nil {
			return err
		}
		view = projectView(project, vms, stageDiscovery)
		return nil
	})
	return view, err
}

func (o *Orchestrator) writeContextSnapshot(ctx context.Context, st *store.Store, actor Actor, project store.Project, vms []store.VM, executionID *string) (store.Artifact, error) {
	payload, err := json.Marshal(map[string]any{
		"schema_version": "context-snapshot.v1",
		"project_id":     project.ID,
		"tenant_id":      project.TenantID,
		"execution_mode": project.ExecutionMode,
		"source_vm_ids":  project.SourceVMIDs,
		"target_region":  project.TargetRegion,
		"target_zone":    project.TargetZone,
		"account_ref":    project.AccountRef,
		"vms":            vms,
	})
	if err != nil {
		return store.Artifact{}, err
	}
	return st.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: "context-snapshot",
		SchemaName: "context-snapshot.v1", Payload: payload, Origin: "ORCHESTRATOR",
		CreatedByExecutionID: executionID,
	})
}

// GetProject returns status, mode, current stage, and VM selection.
func (o *Orchestrator) GetProject(ctx context.Context, actor Actor, projectID string) (ProjectView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return ProjectView{}, err
	}
	if err := requireRead(actor); err != nil {
		return ProjectView{}, err
	}
	if err := o.reconcileInterrupted(ctx, actor, projectID); err != nil {
		return ProjectView{}, err
	}
	project, vms, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return ProjectView{}, err
	}
	return projectView(project, vms, currentStage(stages)), nil
}

// ListVMs returns per-VM status. Migration Execution later fills readiness.
func (o *Orchestrator) ListVMs(ctx context.Context, actor Actor, projectID string) ([]VMView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return nil, err
	}
	if err := requireRead(actor); err != nil {
		return nil, err
	}
	_, vms, _, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]VMView, 0, len(vms))
	for _, vm := range vms {
		out = append(out, vmView(vm))
	}
	return out, nil
}

// ListStages returns the five stages.
func (o *Orchestrator) ListStages(ctx context.Context, actor Actor, projectID string) ([]StageView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return nil, err
	}
	if err := requireRead(actor); err != nil {
		return nil, err
	}
	_, _, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return nil, err
	}
	return stageViews(stages), nil
}

// ListExecutions returns execution history for one stage.
func (o *Orchestrator) ListExecutions(ctx context.Context, actor Actor, projectID, stagePath string) ([]ExecutionView, error) {
	stageType, err := parseStage(stagePath)
	if err != nil {
		return nil, err
	}
	actor, err = bindActor(actor)
	if err != nil {
		return nil, err
	}
	if err := requireRead(actor); err != nil {
		return nil, err
	}
	if _, _, _, err := o.loadContext(ctx, actor, projectID); err != nil {
		return nil, err
	}
	st, err := o.store.GetStage(ctx, actor.TenantID, projectID, stageType)
	if err != nil {
		return nil, wrapStore(err)
	}
	execs, err := o.store.ListExecutions(ctx, actor.TenantID, st.ID)
	if err != nil {
		return nil, err
	}
	out := make([]ExecutionView, 0, len(execs))
	for _, e := range execs {
		out = append(out, o.executionView(ctx, actor, projectID, stageType, e))
	}
	return out, nil
}

// ListHandoffs returns the handoff history.
func (o *Orchestrator) ListHandoffs(ctx context.Context, actor Actor, projectID string) ([]HandoffView, error) {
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
	rows, err := o.store.ListHandoffs(ctx, actor.TenantID, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]HandoffView, 0, len(rows))
	for _, h := range rows {
		out = append(out, handoffView(h))
	}
	return out, nil
}

// History returns stages, executions, handoffs, approvals, and audit.
func (o *Orchestrator) History(ctx context.Context, actor Actor, projectID string) (HistoryView, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return HistoryView{}, err
	}
	if err := requireRead(actor); err != nil {
		return HistoryView{}, err
	}
	project, vms, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return HistoryView{}, err
	}
	view := HistoryView{Project: projectView(project, vms, currentStage(stages)), Stages: stageViews(stages)}
	for _, st := range orderedStages(stages) {
		execs, err := o.store.ListExecutions(ctx, actor.TenantID, st.ID)
		if err != nil {
			return HistoryView{}, err
		}
		for _, e := range execs {
			view.Executions = append(view.Executions, o.executionView(ctx, actor, projectID, st.StageType, e))
		}
	}
	handoffs, err := o.store.ListHandoffs(ctx, actor.TenantID, projectID)
	if err != nil {
		return HistoryView{}, err
	}
	for _, h := range handoffs {
		view.Handoffs = append(view.Handoffs, handoffView(h))
	}
	approvals, err := o.store.ListApprovals(ctx, actor.TenantID, projectID)
	if err != nil {
		return HistoryView{}, err
	}
	for _, a := range approvals {
		view.Approvals = append(view.Approvals, ApprovalView{
			ID: a.ID, ApprovalType: a.ApprovalType, Stage: a.StageType, Action: a.Action,
			ResourceScope: a.ResourceScope, ArtifactID: a.ArtifactID,
			PayloadVersion: a.PayloadVersion, PayloadSHA256: a.PayloadSHA256, Status: a.Status, CreatedAt: a.CreatedAt,
		})
	}
	audit, err := o.store.ListAudit(ctx, actor.TenantID, projectID)
	if err != nil {
		return HistoryView{}, err
	}
	for _, e := range audit {
		view.Audit = append(view.Audit, AuditView{
			ID: e.ID, Actor: e.Actor, Action: e.Action, Target: e.Target, Decision: e.Decision,
			Checksums: e.Checksums, CreatedAt: e.CreatedAt,
		})
	}
	return view, nil
}

// StartStage runs one READY stage and, in Autonomous mode, continues the chain.
func (o *Orchestrator) StartStage(ctx context.Context, actor Actor, projectID, stagePath, traceID string) (StartResult, error) {
	stageType, err := parseStage(stagePath)
	if err != nil {
		return StartResult{}, err
	}
	actor, err = bindActor(actor)
	if err != nil {
		return StartResult{}, err
	}
	if err := requireOperate(actor); err != nil {
		return StartResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return StartResult{}, err
	}
	if err := o.reconcileInterrupted(ctx, actor, projectID); err != nil {
		return StartResult{}, err
	}
	return o.startStage(ctx, actor, projectID, stageType, traceID, true, triggerInitial)
}

func (o *Orchestrator) startStage(ctx context.Context, actor Actor, projectID, stageType, traceID string, allowAdvance bool, trigger string) (StartResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return StartResult{}, err
	}
	if trigger == "" {
		trigger = triggerInitial
	}
	project, _, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return StartResult{}, err
	}
	st := stageByType(stages, stageType)
	if st.ID == "" {
		return StartResult{}, errNotFound("stage not found")
	}
	if err := o.requireStartEligible(ctx, actor, project, stages, st, stageType); err != nil {
		return StartResult{}, err
	}

	agent := o.agents[stageType]
	now := o.now()
	attempt, err := o.store.NextAttempt(ctx, st.ID)
	if err != nil {
		return StartResult{}, err
	}
	executionID := uuid.NewString()
	fencing := int64(attempt)
	inputRefs, contextRef, err := o.prepareInputs(ctx, actor, project, stages, stageType, executionID)
	if err != nil {
		return StartResult{}, err
	}
	exec := store.Execution{
		ID: executionID, TenantID: actor.TenantID, ProjectID: project.ID, StageID: st.ID,
		AgentID: agent.AgentID(), WorkflowType: "STAGE", AttemptNo: attempt, Trigger: trigger,
		State: stateRunning, InputRefs: inputRefs, FencingToken: fencing, StartedAt: now,
	}
	st.State = stateRunning
	st.CurrentExecutionID = &executionID
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.InsertExecution(ctx, exec); err != nil {
			return err
		}
		if err := tx.UpdateStage(ctx, st); err != nil {
			return errConflict("stage_version_mismatch", ErrorDetail{Field: "state_version", Issue: "stage_version_mismatch"})
		}
		if project.Status == statusCreated {
			if err := tx.UpdateProjectStatus(ctx, actor.TenantID, project.ID, statusInProgress); err != nil {
				return err
			}
		}
		return o.audit(ctx, tx, actor, project.ID, "EXECUTION_STARTED", executionID, stageType, nil)
	}); err != nil {
		return StartResult{}, err
	}

	if traceID == "" {
		traceID = uuid.NewString()
	}
	reqID := observability.RequestIDFrom(ctx)
	ctx = observability.WithTraceID(ctx, traceID)
	var span *observability.Span
	if o.obs != nil && o.obs.Tracer != nil {
		ctx, span = o.obs.Tracer.Start(ctx, "stage "+stageType, map[string]string{
			"stage": stageType, "workflow_type": "STAGE",
		})
	}
	o.obs.StageStarted(ctx, actor.TenantID, project.ID, stageType, executionID, traceID, reqID, attempt)
	env := ExecutionEnvelope{
		SchemaVersion: schemaExecution, ExecutionID: executionID, ProjectID: project.ID, TenantID: actor.TenantID,
		Stage: stageType, AgentID: agent.AgentID(), WorkflowType: "STAGE", Attempt: attempt,
		ExecutionMode: project.ExecutionMode, InputArtifactRefs: inputRefs, ContextRef: contextRef,
		AllowedToolProfile: agent.ToolProfile(), Deadline: now.Add(stageDeadline(stageType)), TraceID: traceID,
		Trigger: trigger, FencingToken: fencing,
	}
	if err := o.verifyEnvelope(ctx, actor, project, stageType, agent, env); err != nil {
		result, finishErr := o.finishExecution(ctx, actor, project, stageType, exec, ResultEnvelope{}, err, false)
		if span != nil {
			span.End(err)
		}
		o.obs.StageFinished(ctx, actor.TenantID, project.ID, stageType, executionID, traceID, reqID, result.State, attempt, o.now().Sub(now))
		return result, finishErr
	}
	result, runErr := agent.Run(ctx, env)
	out, finishErr := o.finishExecution(ctx, actor, project, stageType, exec, result, runErr, allowAdvance)
	if span != nil {
		span.End(runErr)
	}
	o.obs.StageFinished(ctx, actor.TenantID, project.ID, stageType, executionID, traceID, reqID, out.State, attempt, o.now().Sub(now))
	return out, finishErr
}

func (o *Orchestrator) finishExecution(ctx context.Context, actor Actor, project store.Project, stageType string, exec store.Execution, result ResultEnvelope, runErr error, allowAdvance bool) (StartResult, error) {
	st, err := o.store.GetStage(ctx, actor.TenantID, project.ID, stageType)
	if err != nil {
		return StartResult{}, wrapStore(err)
	}
	completed := o.now()
	exec.CompletedAt = &completed
	if runErr != nil || result.Status == "FAILED" || result.OutputArtifactRef == "" {
		msg := "agent execution failed"
		if runErr != nil {
			msg = "agent execution failed"
		}
		category := "ANALYSIS"
		exec.State = stateFailed
		outcome := outcomeFailed
		exec.Outcome = &outcome
		exec.FailureCategory = &category
		raw, _ := json.Marshal(map[string]string{"message": msg})
		exec.Error = raw
		st.State = stateFailed
		if err := o.store.InTx(ctx, func(tx *store.Store) error {
			if err := tx.UpdateExecution(ctx, exec); err != nil {
				return err
			}
			if err := tx.UpdateStage(ctx, st); err != nil {
				return err
			}
			if err := tx.UpdateProjectStatus(ctx, actor.TenantID, project.ID, statusFailed); err != nil {
				return err
			}
			if err := o.audit(ctx, tx, actor, project.ID, "EXECUTION_FAILED", exec.ID, stageType, nil); err != nil {
				return err
			}
			if err := o.audit(ctx, tx, actor, project.ID, "FAILURE_DIAGNOSED", exec.ID, category, nil); err != nil {
				return err
			}
			o.enqueueStageFailed(ctx, tx, project, stageType, exec, errorSummaryFromExec(exec))
			return nil
		}); err != nil {
			return StartResult{}, err
		}
		return StartResult{ExecutionID: exec.ID, AttemptNo: exec.AttemptNo, Stage: stageType, State: st.State}, nil
	}

	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, result.OutputArtifactRef)
	if err != nil {
		return StartResult{}, wrapStore(err)
	}
	report := validateOutput(stageType, project.ExecutionMode, exec.ID, artifact.ID, artifact.Version, artifact.SHA256, artifact.PayloadBytes, project.SourceVMIDs, result)
	report.ValidationID = uuid.NewString()
	reportBytes, _ := json.Marshal(report)
	verdict := report.Verdict
	exec.OutputArtifactID = &artifact.ID
	exec.OutputSHA256 = &artifact.SHA256
	schema := artifact.SchemaName
	exec.OutputSchema = &schema
	summary := result.Summary
	exec.Summary = &summary
	exec.Blockers = result.Blockers
	exec.Warnings = result.Warnings
	exec.ValidationVerdict = &verdict
	outcome := outcomeSucceeded
	if result.Status != "COMPLETED" {
		outcome = outcomeFailed
	}
	exec.Outcome = &outcome
	exec.State = "COMPLETED"

	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateExecution(ctx, exec); err != nil {
			return err
		}
		if err := tx.InsertValidation(ctx, store.Validation{
			ID: report.ValidationID, TenantID: actor.TenantID, ProjectID: project.ID, StageID: st.ID,
			ExecutionID: exec.ID, ArtifactID: artifact.ID, ArtifactSHA256: artifact.SHA256,
			ValidatorVersion: report.ValidatorVersion, PolicyVersion: report.PolicyVersion,
			Verdict: report.Verdict, Acceptance: report.Acceptance, Report: reportBytes,
		}); err != nil {
			return err
		}
		if err := o.audit(ctx, tx, actor, project.ID, "OUTPUT_SUBMITTED", exec.ID, stageType, checksum(artifact)); err != nil {
			return err
		}
		return o.audit(ctx, tx, actor, project.ID, "VALIDATION_RECORDED", report.ValidationID, report.Verdict, checksum(artifact))
	}); err != nil {
		return StartResult{}, err
	}

	st, err = o.store.GetStage(ctx, actor.TenantID, project.ID, stageType)
	if err != nil {
		return StartResult{}, wrapStore(err)
	}
	if report.Verdict == verdictUnsupported {
		return o.referUnsupported(ctx, actor, project, st, exec, artifact, report, result)
	}
	if report.Verdict != verdictAccepted {
		st.State = stateValidationFailed
		reason := "validation rejected"
		for _, level := range report.Levels {
			if level.Reason != "" {
				reason = level.Reason
				break
			}
		}
		if err := o.store.InTx(ctx, func(tx *store.Store) error {
			if err := tx.UpdateStage(ctx, st); err != nil {
				return err
			}
			if err := o.audit(ctx, tx, actor, project.ID, "FAILURE_DIAGNOSED", exec.ID, "VALIDATION", nil); err != nil {
				return err
			}
			o.enqueueValidationFailed(ctx, tx, project, stageType, exec, reason)
			return nil
		}); err != nil {
			return StartResult{}, err
		}
		return StartResult{ExecutionID: exec.ID, AttemptNo: exec.AttemptNo, Stage: stageType, State: st.State}, nil
	}

	if project.ExecutionMode == modeGuided {
		st.State = stateAwaitingApproval
		if err := o.store.InTx(ctx, func(tx *store.Store) error {
			if err := tx.UpdateStage(ctx, st); err != nil {
				return err
			}
			if err := o.audit(ctx, tx, actor, project.ID, "OUTPUT_SUBMITTED", artifact.ID, stateAwaitingApproval, checksum(artifact)); err != nil {
				return err
			}
			o.enqueueGuidedApproval(ctx, tx, project, stageType, exec)
			return nil
		}); err != nil {
			return StartResult{}, err
		}
		return StartResult{ExecutionID: exec.ID, AttemptNo: exec.AttemptNo, Stage: stageType, State: stateAwaitingApproval}, nil
	}

	if err := o.acceptAndHandoff(ctx, actor, project, st, exec, artifact, nil); err != nil {
		return StartResult{}, err
	}
	if allowAdvance {
		if next := nextStage[stageType]; next != "" {
			if err := o.advanceIfReady(ctx, actor, project.ID, next); err != nil {
				return StartResult{}, err
			}
		}
	}
	return StartResult{ExecutionID: exec.ID, AttemptNo: exec.AttemptNo, Stage: stageType, State: stateCompleted}, nil
}

// Approve records a Guided stage approval and starts the next eligible stage.
func (o *Orchestrator) Approve(ctx context.Context, actor Actor, projectID, stagePath string, req ApproveRequest) (StartResult, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return StartResult{}, err
	}
	if err := requireApprove(actor); err != nil {
		return StartResult{}, err
	}
	if err := o.requireMutable(ctx, o.store, actor); err != nil {
		return StartResult{}, err
	}
	stageType, err := parseStage(stagePath)
	if err != nil {
		return StartResult{}, err
	}
	project, _, stages, err := o.loadContext(ctx, actor, projectID)
	if err != nil {
		return StartResult{}, err
	}
	if project.ExecutionMode != modeGuided {
		return StartResult{}, errConflict("stage approval is not used in autonomous mode", ErrorDetail{Field: "execution_mode", Issue: "not_applicable_in_autonomous_mode"})
	}
	st := stageByType(stages, stageType)
	if st.State != stateAwaitingApproval {
		return StartResult{}, errConflict("stage is not awaiting approval", ErrorDetail{Field: "stage", Issue: st.State})
	}
	if st.CurrentExecutionID == nil {
		return StartResult{}, errConflict("stage has no execution")
	}
	exec, err := o.store.GetExecution(ctx, actor.TenantID, *st.CurrentExecutionID)
	if err != nil {
		return StartResult{}, wrapStore(err)
	}
	if exec.OutputArtifactID == nil || exec.OutputSHA256 == nil {
		return StartResult{}, errConflict("stage has no output artifact")
	}
	artifact, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, *exec.OutputArtifactID)
	if err != nil {
		return StartResult{}, wrapStore(err)
	}
	if req.ArtifactID != artifact.ID || req.ArtifactVersion != artifact.Version || !strings.EqualFold(req.ArtifactSHA256, artifact.SHA256) {
		return StartResult{}, errConflict("approval must pin the exact artifact version and sha256", ErrorDetail{Field: "artifact_sha256", Issue: "pin_mismatch"})
	}
	validation, err := o.store.LatestValidation(ctx, actor.TenantID, exec.ID)
	if err != nil || validation.Verdict != verdictAccepted {
		return StartResult{}, errConflict("latest validation verdict is not ACCEPTED")
	}
	approvalID := uuid.NewString()
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.InsertApproval(ctx, store.Approval{
			ID: approvalID, TenantID: actor.TenantID, ProjectID: project.ID, ApprovalType: "STAGE",
			StageType: stageType, PayloadVersion: artifact.Version, PayloadSHA256: artifact.SHA256,
			ArtifactID: artifact.ID, ApproverUserID: actor.UserID, Status: "GRANTED",
		}); err != nil {
			return err
		}
		return o.audit(ctx, tx, actor, project.ID, "STAGE_APPROVED", artifact.ID, "GRANTED", checksum(artifact))
	}); err != nil {
		return StartResult{}, err
	}
	o.obs.ApprovalLogged(ctx, actor.TenantID, project.ID, stageType, observability.RequestIDFrom(ctx))
	st, err = o.store.GetStage(ctx, actor.TenantID, project.ID, stageType)
	if err != nil {
		return StartResult{}, wrapStore(err)
	}
	if err := o.acceptAndHandoff(ctx, actor, project, st, exec, artifact, &approvalID); err != nil {
		return StartResult{}, err
	}
	if next := nextStage[stageType]; next != "" {
		if err := o.advanceIfReady(ctx, actor, project.ID, next); err != nil {
			return StartResult{}, err
		}
	}
	st, err = o.store.GetStage(ctx, actor.TenantID, project.ID, stageType)
	if err != nil {
		return StartResult{}, wrapStore(err)
	}
	return StartResult{ExecutionID: exec.ID, AttemptNo: exec.AttemptNo, Stage: stageType, State: st.State}, nil
}

func (o *Orchestrator) acceptAndHandoff(ctx context.Context, actor Actor, project store.Project, st store.Stage, exec store.Execution, artifact store.Artifact, approvalID *string) error {
	if project.ExecutionMode == modeGuided && (approvalID == nil || *approvalID == "") {
		return errApprovalRequired()
	}
	if project.ExecutionMode == modeAutonomous && approvalID != nil {
		return errConflict("stage approval is not used in autonomous mode", ErrorDetail{Field: "execution_mode", Issue: "not_applicable_in_autonomous_mode"})
	}
	st.State = stateCompleted
	st.AcceptedOutputArtifactID = &artifact.ID
	if err := o.store.InTx(ctx, func(tx *store.Store) error {
		if err := tx.UpdateStage(ctx, st); err != nil {
			return err
		}
		if project.ExecutionMode == modeAutonomous {
			if err := o.audit(ctx, tx, actor, project.ID, "STAGE_AUTO_ACCEPTED", artifact.ID, stateCompleted, checksum(artifact)); err != nil {
				return err
			}
		}
		for _, consumer := range stageConsumers[st.StageType] {
			h := store.Handoff{
				ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: project.ID,
				FromStage: st.StageType, ToStage: consumer, SourceExecutionID: exec.ID,
				ArtifactID: artifact.ID, ArtifactVersion: artifact.Version, ArtifactSHA256: artifact.SHA256,
				ContractSchema: artifact.SchemaName, ValidationStatus: "VALID", StageApprovalID: approvalID,
				Status: "ACTIVE",
			}
			if err := tx.InsertHandoff(ctx, h); err != nil {
				return err
			}
			if err := o.audit(ctx, tx, actor, project.ID, "HANDOFF_CREATED", h.ID, consumer, checksum(artifact)); err != nil {
				return err
			}
			o.obs.HandoffLogged(ctx, actor.TenantID, project.ID, st.StageType, consumer, observability.RequestIDFrom(ctx))
		}
		return nil
	}); err != nil {
		return err
	}
	return o.markReadyConsumers(ctx, actor, project.ID)
}

func (o *Orchestrator) markReadyConsumers(ctx context.Context, actor Actor, projectID string) error {
	stages, err := o.store.ListStages(ctx, actor.TenantID, projectID)
	if err != nil {
		return err
	}
	for _, st := range stages {
		if st.State != stateNotStarted {
			continue
		}
		if upstreamComplete(stages, st.StageType) {
			st.State = stateReady
			if err := o.store.UpdateStage(ctx, st); err != nil {
				return err
			}
		}
	}
	return nil
}

func (o *Orchestrator) advanceIfReady(ctx context.Context, actor Actor, projectID, stageType string) error {
	st, err := o.store.GetStage(ctx, actor.TenantID, projectID, stageType)
	if err != nil {
		return wrapStore(err)
	}
	if st.State != stateReady {
		return nil
	}
	_, err = o.startStage(ctx, actor, projectID, stageType, uuid.NewString(), true, triggerInitial)
	return err
}

func (o *Orchestrator) prepareInputs(ctx context.Context, actor Actor, project store.Project, stages []store.Stage, stageType, executionID string) ([]string, string, error) {
	vms, err := o.store.ListVMs(ctx, actor.TenantID, project.ID)
	if err != nil {
		return nil, "", err
	}
	snapshot, err := o.writeContextSnapshot(ctx, o.store, actor, project, vms, &executionID)
	if err != nil {
		return nil, "", err
	}
	inputPayload, err := o.stageInputPayload(ctx, actor, project, stages, stageType)
	if err != nil {
		return nil, "", err
	}
	input, err := o.store.InsertArtifact(ctx, store.WriteArtifact{
		TenantID: actor.TenantID, ProjectID: project.ID, Kind: stageInputKind[stageType],
		SchemaName: stageInputSchema[stageType], Payload: inputPayload, Origin: "ORCHESTRATOR",
		CreatedByExecutionID: &executionID,
	})
	if err != nil {
		return nil, "", err
	}
	refs := []string{input.ID}
	handoffs, err := o.store.ActiveHandoffsTo(ctx, actor.TenantID, project.ID, stageType)
	if err != nil {
		return nil, "", err
	}
	seen := map[string]struct{}{input.ID: {}}
	for _, h := range handoffs {
		if _, ok := seen[h.ArtifactID]; ok {
			continue
		}
		seen[h.ArtifactID] = struct{}{}
		refs = append(refs, h.ArtifactID)
	}
	return refs, snapshot.ID, nil
}

func (o *Orchestrator) stageInputPayload(ctx context.Context, actor Actor, project store.Project, stages []store.Stage, stageType string) ([]byte, error) {
	ref := func(stage string) map[string]any {
		st := stageByType(stages, stage)
		if st.AcceptedOutputArtifactID == nil {
			return nil
		}
		a, err := o.store.GetArtifact(ctx, actor.TenantID, project.ID, *st.AcceptedOutputArtifactID)
		if err != nil {
			return nil
		}
		return map[string]any{"artifact_id": a.ID, "version": a.Version, "sha256": a.SHA256}
	}
	switch stageType {
	case stageDiscovery:
		return json.Marshal(map[string]any{
			"schema_version": "discovery-input.v1", "project_id": project.ID, "account_ref": project.AccountRef,
			"source_vm_ids": project.SourceVMIDs, "collection_mode": "LIVE", "inventory_import_ref": nil,
			"collection":           map[string]any{"include_subnets": true, "timeout_seconds": 600, "provider_timeout_seconds": 30},
			"communication_inputs": []any{}, "no_communication_confirmed": false,
			"review_mode": strings.ToLower(project.ExecutionMode),
		})
	case stageSource:
		return json.Marshal(map[string]any{
			"schema_version": "source-design-input.v1", "discovery_ref": ref(stageDiscovery),
			"selected_vm_ids": project.SourceVMIDs,
			"limits":          map[string]int{"max_resources": 5000, "max_xml_bytes": 10485760, "timeout_seconds": 30},
			"allow_partial":   false, "overlay": map[string]any{"added_components": []any{}, "corrections": []any{}},
		})
	case stageMapping:
		return json.Marshal(map[string]any{
			"schema_version": "profile-mapping-input.v1", "source_design_ref": ref(stageSource),
			"account_id": 1, "selected_vm_ids": project.SourceVMIDs, "facts": []any{}, "choices": []any{},
		})
	case stageTarget:
		return json.Marshal(map[string]any{
			"schema_version":    "target-design-input.v1",
			"source_design_ref": ref(stageSource), "profile_mapping_ref": ref(stageMapping), "discovery_ref": ref(stageDiscovery),
			"requirements": map[string]any{
				"name": project.Name, "access": "outbound_only",
				"placement":      map[string]string{"classic_datacenter": "dal10", "region": project.TargetRegion, "zone": project.TargetZone},
				"address_prefix": "10.240.0.0/24", "subnet_cidr": "10.240.0.0/26",
				"classic_cidrs": []string{"10.10.0.0/16"}, "on_prem_cidrs": []string{},
				"ranges_reviewed": true, "public_workloads": []string{}, "controls": "SG_ONLY",
				"ip_overrides": []any{}, "accepted_untranslated": []any{},
			},
		})
	default:
		return json.Marshal(map[string]any{
			"schema_version":    "migration-execution-input.v1",
			"target_design_ref": ref(stageTarget), "selected_vm_ids": project.SourceVMIDs,
			"target_region": project.TargetRegion, "target_zone": project.TargetZone,
		})
	}
}

func (o *Orchestrator) loadContext(ctx context.Context, actor Actor, projectID string) (store.Project, []store.VM, []store.Stage, error) {
	actor, err := bindActor(actor)
	if err != nil {
		return store.Project{}, nil, nil, err
	}
	project, err := o.store.GetProject(ctx, actor.TenantID, projectID)
	if err != nil {
		return store.Project{}, nil, nil, wrapStore(err)
	}
	vms, err := o.store.ListVMs(ctx, actor.TenantID, projectID)
	if err != nil {
		return store.Project{}, nil, nil, err
	}
	stages, err := o.store.ListStages(ctx, actor.TenantID, projectID)
	if err != nil {
		return store.Project{}, nil, nil, err
	}
	return project, vms, stages, nil
}

func (o *Orchestrator) audit(ctx context.Context, st *store.Store, actor Actor, projectID, action, target, decision string, checksums json.RawMessage) error {
	if containsSecret([]byte(action)) || containsSecret([]byte(target)) || containsSecret([]byte(decision)) || containsSecret(checksums) {
		return errOutOfScope("audit event contains secret material")
	}
	pid := projectID
	tgt := target
	dec := decision
	return st.InsertAudit(ctx, store.AuditEvent{
		ID: uuid.NewString(), TenantID: actor.TenantID, ProjectID: &pid, Actor: actor.UserID,
		Action: action, Target: &tgt, Decision: &dec, Checksums: checksums,
	})
}

func bindActor(actor Actor) (Actor, error) {
	return normalizeActor(actor)
}

func normalizeActor(actor Actor) (Actor, error) {
	if strings.TrimSpace(actor.TenantID) == "" {
		return Actor{}, errUnauthorized()
	}
	if strings.TrimSpace(actor.UserID) == "" {
		actor.UserID = "local-operator"
	}
	if _, err := uuid.Parse(actor.TenantID); err != nil {
		return Actor{}, errValidation("tenant id must be a UUID", ErrorDetail{Field: "tenant_id", Issue: "invalid uuid"})
	}
	roles, err := normalizeRoles(actor.Roles)
	if err != nil {
		return Actor{}, err
	}
	actor.Roles = roles
	return actor, nil
}

func (o *Orchestrator) requireMutable(ctx context.Context, st *store.Store, actor Actor) error {
	tenant, err := st.GetTenant(ctx, actor.TenantID)
	if err != nil {
		return wrapStore(err)
	}
	if tenant.Status == "FROZEN" {
		return errForbidden("tenant is frozen")
	}
	return nil
}

func parseStage(path string) (string, error) {
	stage, ok := pathToStage[path]
	if !ok {
		return "", errValidation("unknown stage", ErrorDetail{Field: "stage", Issue: path})
	}
	return stage, nil
}

func stageDeadline(stage string) time.Duration {
	if stage == stageDiscovery {
		return 10 * time.Minute
	}
	return 30 * time.Second
}

func projectView(p store.Project, vms []store.VM, current string) ProjectView {
	view := ProjectView{
		ID: p.ID, TenantID: p.TenantID, Name: p.Name, Status: p.Status, ExecutionMode: p.ExecutionMode,
		ProjectVersion: p.ProjectVersion, CurrentStage: current,
	}
	for _, vm := range vms {
		view.VMs = append(view.VMs, vmView(vm))
	}
	return view
}

// vmView maps a stored project VM including Rsync / readiness denorm fields.
func vmView(vm store.VM) VMView {
	mig := "NOT_STARTED"
	if vm.RsyncStatus != "" {
		mig = vm.RsyncStatus
	} else if vm.TargetVSIID != nil && *vm.TargetVSIID != "" {
		mig = "PROVISIONED"
	}
	mon := vm.MonitoringStatus
	if mon == "" {
		mon = "UNKNOWN"
	}
	ready := vm.Readiness
	if ready == "" {
		ready = "NOT_STARTED"
	}
	return VMView{
		ID: vm.ID, SourceVMID: vm.SourceVMID, TargetVSIID: vm.TargetVSIID, State: vm.LifecycleState,
		MigrationStatus: mig, MonitoringStatus: mon, Readiness: ready,
		RsyncWorkloadID: vm.RsyncWorkloadID, RsyncStage: vm.RsyncStage,
		RsyncCutoverConfirmed: vm.RsyncCutoverConfirmed,
		LastDiagnosisRef: vm.LastDiagnosisRef, ReadinessReportRef: vm.ReadinessReportRef,
	}
}

func stageViews(stages []store.Stage) []StageView {
	ordered := orderedStages(stages)
	out := make([]StageView, 0, len(ordered))
	for _, st := range ordered {
		out = append(out, StageView{
			Stage: st.StageType, State: st.State, StateVersion: st.StateVersion,
			CurrentExecutionID: st.CurrentExecutionID, AcceptedOutputArtifactID: st.AcceptedOutputArtifactID,
		})
	}
	return out
}

func orderedStages(stages []store.Stage) []store.Stage {
	byType := map[string]store.Stage{}
	for _, st := range stages {
		byType[st.StageType] = st
	}
	out := make([]store.Stage, 0, len(stageOrder))
	for _, name := range stageOrder {
		if st, ok := byType[name]; ok {
			out = append(out, st)
		}
	}
	return out
}

func stageByType(stages []store.Stage, stageType string) store.Stage {
	for _, st := range stages {
		if st.StageType == stageType {
			return st
		}
	}
	return store.Stage{}
}

func currentStage(stages []store.Stage) string {
	for _, st := range orderedStages(stages) {
		if st.State != stateCompleted {
			return st.StageType
		}
	}
	return stageMigration
}

func upstreamComplete(stages []store.Stage, stageType string) bool {
	for _, up := range stageUpstream[stageType] {
		if stageByType(stages, up).State != stateCompleted {
			return false
		}
	}
	return true
}

func (o *Orchestrator) executionView(ctx context.Context, actor Actor, projectID, stage string, e store.Execution) ExecutionView {
	view := ExecutionView{
		ID: e.ID, Stage: stage, AgentID: e.AgentID, AttemptNo: e.AttemptNo, Trigger: e.Trigger,
		State: e.State, Outcome: e.Outcome, ValidationVerdict: e.ValidationVerdict,
		OutputArtifactID: e.OutputArtifactID, OutputSHA256: e.OutputSHA256, OutputSchema: e.OutputSchema,
		Summary: e.Summary, StartedAt: e.StartedAt, CompletedAt: e.CompletedAt,
	}
	rec := map[string]any{
		"schema_version": schemaStageOut, "execution_id": e.ID, "stage": stage, "agent_id": e.AgentID,
		"attempt_no": e.AttemptNo, "trigger": e.Trigger, "outcome": e.Outcome, "failure_category": e.FailureCategory,
		"summary": e.Summary, "blockers": json.RawMessage(jsonOrEmpty(e.Blockers)), "warnings": json.RawMessage(jsonOrEmpty(e.Warnings)),
		"output_schema": e.OutputSchema, "output_artifact_ref": e.OutputArtifactID, "output_sha256": e.OutputSHA256,
		"validation_verdict": e.ValidationVerdict, "started_at": e.StartedAt, "completed_at": e.CompletedAt,
	}
	if e.OutputArtifactID != nil {
		if art, err := o.store.GetArtifact(ctx, actor.TenantID, projectID, *e.OutputArtifactID); err == nil {
			version := art.Version
			view.OutputArtifactVersion = &version
			if hidesRestrictedPayload(actor) && art.Sensitivity == "restricted" {
				view.StageOutput = nil
				return view
			}
			var payload map[string]any
			if json.Unmarshal(art.PayloadBytes, &payload) == nil {
				rec["payload"] = payload
				if plan, ok := payload["terraform_plan"]; ok {
					rec["terraform_plan"] = plan
				}
				if status, ok := payload["terraform_status"]; ok {
					rec["terraform_status"] = status
				}
			}
		}
	}
	view.StageOutput, _ = json.Marshal(rec)
	return view
}

func handoffView(h store.Handoff) HandoffView {
	return HandoffView{
		SchemaVersion: schemaHandoff, HandoffID: h.ID, ProjectID: h.ProjectID, FromStage: h.FromStage, ToStage: h.ToStage,
		SourceExecutionID: h.SourceExecutionID, SourceOutputArtifactID: h.ArtifactID, SourceOutputVersion: h.ArtifactVersion,
		SourceOutputSHA256: h.ArtifactSHA256, ContractSchema: h.ContractSchema, ValidationStatus: h.ValidationStatus,
		StageApprovalID: h.StageApprovalID, Status: h.Status, CreatedAt: h.CreatedAt,
	}
}

func checksum(a store.Artifact) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"artifact_id": a.ID, "sha256": a.SHA256, "version": a.Version})
	return b
}

func jsonOrEmpty(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte("[]")
	}
	return raw
}

// HashPayload is the sha256 hex digest used for artifact pins.
func HashPayload(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// Store exposes the backing store for tests that assert immutability.
func (o *Orchestrator) Store() *store.Store { return o.store }
