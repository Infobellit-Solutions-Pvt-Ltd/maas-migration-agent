package reporting

import (
	"context"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

// BuildSnapshot loads one consistent project evidence package from the store.
func BuildSnapshot(ctx context.Context, st *store.Store, tenantID, projectID string) (Snapshot, error) {
	project, err := st.GetProject(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	vms, err := st.ListVMs(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	stages, err := st.ListStages(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	handoffs, err := st.ListHandoffs(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	approvals, err := st.ListApprovals(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	audit, err := st.ListAudit(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	escalations, err := st.ListEscalations(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	arts, err := st.ListArtifacts(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}
	migrations, err := st.ListMigrationRecords(ctx, tenantID, projectID)
	if err != nil {
		return Snapshot{}, err
	}

	in := AssembleInput{
		Project:     project,
		VMs:         vms,
		Stages:      stages,
		Handoffs:    handoffs,
		Approvals:   approvals,
		Audit:       audit,
		Escalations: escalations,
		Artifacts:   arts,
		Migrations:  migrations,
		GeneratedAt: time.Now().UTC(),
	}

	for _, stg := range stages {
		execs, err := st.ListExecutions(ctx, tenantID, stg.ID)
		if err != nil {
			return Snapshot{}, err
		}
		in.Executions = append(in.Executions, StageExecutions{Stage: stg.StageType, Execs: execs})
		vals, err := st.ListValidationsForStage(ctx, tenantID, stg.ID)
		if err != nil {
			return Snapshot{}, err
		}
		for _, v := range vals {
			in.Validations = append(in.Validations, StageValidation{Stage: stg.StageType, V: v})
		}
	}

	for _, rec := range migrations {
		obs, err := st.ListMigrationObservations(ctx, tenantID, rec.ID, 20)
		if err != nil {
			return Snapshot{}, err
		}
		for _, o := range obs {
			in.Observations = append(in.Observations, StageObservation{
				SourceVMID: rec.SourceVMID,
				O:          o,
			})
		}
	}

	return Assemble(in), nil
}

// StageExecutions groups executions under a stage type.
type StageExecutions struct {
	Stage string
	Execs []store.Execution
}

// StageValidation is a validation with its stage type.
type StageValidation struct {
	Stage string
	V     store.Validation
}

// StageObservation is an Echo observation with source VM.
type StageObservation struct {
	SourceVMID string
	O          store.MigrationObservation
}

// AssembleInput is the store-backed material for one snapshot.
type AssembleInput struct {
	Project      store.Project
	VMs          []store.VM
	Stages       []store.Stage
	Executions   []StageExecutions
	Validations  []StageValidation
	Handoffs     []store.Handoff
	Approvals    []store.Approval
	Audit        []store.AuditEvent
	Escalations  []store.Escalation
	Artifacts    []store.Artifact
	Migrations   []store.MigrationRecord
	Observations []StageObservation
	GeneratedAt  time.Time
}

// Assemble maps store rows into a redaction-ready Snapshot (no secret bodies).
func Assemble(in AssembleInput) Snapshot {
	gen := in.GeneratedAt
	if gen.IsZero() {
		gen = time.Now().UTC()
	}
	snap := Snapshot{
		SchemaVersion:  SchemaVersion,
		GeneratedAt:    gen,
		ProjectID:      in.Project.ID,
		TenantID:       in.Project.TenantID,
		ProjectName:    in.Project.Name,
		ProjectStatus:  in.Project.Status,
		ExecutionMode:  in.Project.ExecutionMode,
		ProjectVersion: in.Project.ProjectVersion,
		HandoffCount:   len(in.Handoffs),
	}
	for _, vm := range in.VMs {
		target := ""
		if vm.TargetVSIID != nil {
			target = *vm.TargetVSIID
		}
		snap.VMs = append(snap.VMs, VMSummary{
			SourceVMID: vm.SourceVMID, TargetVSIID: target, LifecycleState: vm.LifecycleState,
			RsyncWorkloadID: vm.RsyncWorkloadID, RsyncStage: vm.RsyncStage, RsyncStatus: vm.RsyncStatus,
			RsyncCutoverConfirmed: vm.RsyncCutoverConfirmed, MonitoringStatus: vm.MonitoringStatus,
			Readiness: vm.Readiness, LastDiagnosisRef: vm.LastDiagnosisRef, ReadinessReportRef: vm.ReadinessReportRef,
		})
	}
	for _, st := range in.Stages {
		out := ""
		if st.AcceptedOutputArtifactID != nil {
			out = *st.AcceptedOutputArtifactID
		}
		snap.Stages = append(snap.Stages, StageSummary{Stage: st.StageType, State: st.State, Output: out})
	}
	for _, ep := range in.Executions {
		for _, e := range ep.Execs {
			es := ExecutionSummary{
				Stage: ep.Stage, ExecutionID: e.ID, AttemptNo: e.AttemptNo,
			}
			if e.Outcome != nil {
				es.Outcome = *e.Outcome
			}
			if e.OutputArtifactID != nil {
				es.OutputArtifactID = *e.OutputArtifactID
			}
			if e.ValidationVerdict != nil {
				es.ValidationVerdict = *e.ValidationVerdict
			}
			snap.Executions = append(snap.Executions, es)
		}
	}
	for _, vp := range in.Validations {
		snap.Validations = append(snap.Validations, ValidationSummary{
			Stage: vp.Stage, ExecutionID: vp.V.ExecutionID, Verdict: vp.V.Verdict, Acceptance: vp.V.Acceptance,
		})
	}
	for _, a := range in.Approvals {
		snap.Approvals = append(snap.Approvals, ApprovalSummary{
			ID: a.ID, ApprovalType: a.ApprovalType, Action: a.Action, Stage: a.StageType,
			ArtifactID: a.ArtifactID, SHA256: a.PayloadSHA256, Status: a.Status,
		})
	}
	for _, e := range in.Audit {
		target := ""
		if e.Target != nil {
			target = *e.Target
		}
		snap.Audit = append(snap.Audit, AuditSummary{ID: e.ID, Actor: e.Actor, Action: e.Action, Target: target})
	}
	for _, e := range in.Escalations {
		snap.Escalations = append(snap.Escalations, EscalationSummary{
			ID: e.ID, Status: e.Status, Stage: e.SourceStage,
		})
	}
	for _, m := range in.Migrations {
		snap.Migrations = append(snap.Migrations, MigrationSummary{
			SourceVMID: m.SourceVMID, WorkloadID: m.RsyncWorkloadID, CurrentStage: m.CurrentStage,
			Status: m.Status, CutoverConfirmed: m.RsyncCutoverConfirmed, Readiness: m.Readiness,
		})
	}
	for _, o := range in.Observations {
		snap.Observations = append(snap.Observations, ObservationSummary{
			SourceVMID: o.SourceVMID, Stage: o.O.Stage, Status: o.O.NormalizedStatus, Monitoring: o.O.MonitoringStatus,
		})
	}
	for _, a := range in.Artifacts {
		snap.Artifacts = append(snap.Artifacts, ArtifactRef{
			ID: a.ID, Kind: a.Kind, Version: a.Version, SHA256: a.SHA256, Schema: a.SchemaName,
		})
	}
	snap.TerraformPlan = PickArtifact(snap.Artifacts, "terraform-plan")
	snap.TerraformApply = PickArtifact(snap.Artifacts, "terraform-apply-result")
	snap.ReadinessRefs = CollectKindIDs(snap.Artifacts, "readiness-report")
	snap.CutoverRefs = CollectKindIDs(snap.Artifacts, "cutover-outcome")
	snap.DiagnosisRefs = CollectKindIDs(snap.Artifacts, "diagnosis-report")
	return snap
}
