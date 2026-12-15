package reporting

import (
	"strings"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

func sampleSnapshot() Snapshot {
	plan := ArtifactRef{ID: "plan-1", Kind: "terraform-plan", Version: 1, SHA256: "abc"}
	apply := ArtifactRef{ID: "apply-1", Kind: "terraform-apply-result", Version: 1, SHA256: "def"}
	ready := ArtifactRef{ID: "ready-1", Kind: "readiness-report", Version: 1, SHA256: "ghi"}
	cut := ArtifactRef{ID: "cut-1", Kind: "cutover-outcome", Version: 1, SHA256: "jkl"}
	out := ArtifactRef{ID: "disc-1", Kind: "discovery-output", Version: 1, SHA256: "mno"}
	arts := []ArtifactRef{plan, apply, ready, cut, out}
	return Snapshot{
		SchemaVersion: SchemaVersion, GeneratedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		ProjectID: "p1", TenantID: "t1", ProjectName: "demo", ProjectStatus: "COMPLETED",
		ExecutionMode: "AUTONOMOUS", ProjectVersion: 1,
		VMs: []VMSummary{{
			SourceVMID: "vm-111", TargetVSIID: "vsi-1", LifecycleState: "PROVISIONED",
			RsyncStage: "final-delta", RsyncStatus: "SUCCEEDED", RsyncCutoverConfirmed: true, Readiness: "READY",
			ReadinessReportRef: "ready-1",
		}},
		Stages: []StageSummary{{Stage: "DISCOVERY", State: "COMPLETED", Output: "disc-1"}},
		Executions: []ExecutionSummary{{
			Stage: "DISCOVERY", ExecutionID: "ex-1", AttemptNo: 1, Outcome: "SUCCEEDED",
			OutputArtifactID: "disc-1", ValidationVerdict: "ACCEPTED",
		}},
		Validations: []ValidationSummary{{Stage: "DISCOVERY", ExecutionID: "ex-1", Verdict: "ACCEPTED", Acceptance: "SYSTEM"}},
		HandoffCount: 4,
		Approvals: []ApprovalSummary{{
			ID: "ap-1", ApprovalType: "ACTION", Action: "terraform_apply", ArtifactID: "plan-1", SHA256: "abc", Status: "GRANTED",
		}},
		Audit:      []AuditSummary{{ID: "au-1", Actor: "op", Action: "REPORT_CREATED"}},
		Artifacts:  arts,
		TerraformPlan:  PickArtifact(arts, "terraform-plan"),
		TerraformApply: PickArtifact(arts, "terraform-apply-result"),
		ReadinessRefs:  CollectKindIDs(arts, "readiness-report"),
		CutoverRefs:    CollectKindIDs(arts, "cutover-outcome"),
	}
}

func TestAssembleIncludesRequiredSections(t *testing.T) {
	outID := "disc-1"
	in := AssembleInput{
		Project: store.Project{
			ID: "p1", TenantID: "t1", Name: "demo", Status: "COMPLETED",
			ExecutionMode: "AUTONOMOUS", ProjectVersion: 1,
		},
		VMs: []store.VM{{
			SourceVMID: "vm-111", LifecycleState: "PROVISIONED", Readiness: "READY",
			RsyncCutoverConfirmed: true, ReadinessReportRef: "ready-1",
		}},
		Stages: []store.Stage{{
			StageType: "DISCOVERY", State: "COMPLETED", AcceptedOutputArtifactID: &outID,
		}},
		Executions: []StageExecutions{{
			Stage: "DISCOVERY",
			Execs: []store.Execution{{ID: "ex-1", AttemptNo: 1}},
		}},
		Validations: []StageValidation{{
			Stage: "DISCOVERY", V: store.Validation{ExecutionID: "ex-1", Verdict: "ACCEPTED", Acceptance: "SYSTEM"},
		}},
		Handoffs:  []store.Handoff{{ID: "h1"}, {ID: "h2"}},
		Approvals: []store.Approval{{ID: "ap-1", ApprovalType: "ACTION", Action: "terraform_apply", Status: "GRANTED"}},
		Audit:     []store.AuditEvent{{ID: "au-1", Actor: "op", Action: "STAGE_COMPLETED"}},
		Artifacts: []store.Artifact{
			{ID: "plan-1", Kind: "terraform-plan", Version: 1, SHA256: "abc"},
			{ID: "apply-1", Kind: "terraform-apply-result", Version: 1, SHA256: "def"},
			{ID: "ready-1", Kind: "readiness-report", Version: 1, SHA256: "ghi"},
			{ID: outID, Kind: "discovery-output", Version: 1, SHA256: "mno"},
		},
		Migrations: []store.MigrationRecord{{
			SourceVMID: "vm-111", CurrentStage: "final-delta", Status: "SUCCEEDED", Readiness: "READY",
			RsyncCutoverConfirmed: true,
		}},
		GeneratedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	snap := Assemble(in)
	if snap.SchemaVersion != SchemaVersion {
		t.Fatalf("schema = %s", snap.SchemaVersion)
	}
	if len(snap.Stages) != 1 || snap.Stages[0].Output != outID {
		t.Fatalf("stages = %+v", snap.Stages)
	}
	if snap.TerraformPlan == nil || snap.TerraformApply == nil {
		t.Fatal("missing terraform refs")
	}
	if len(snap.ReadinessRefs) != 1 || len(snap.Approvals) != 1 || snap.HandoffCount != 2 {
		t.Fatalf("snap incomplete: %+v", snap)
	}
	if len(snap.Validations) != 1 || snap.Validations[0].Verdict != "ACCEPTED" {
		t.Fatalf("validations = %+v", snap.Validations)
	}
}

func TestRenderJSONAndPDFShareSnapshotContent(t *testing.T) {
	snap := sampleSnapshot()
	jsonBytes, jsonSHA, err := RenderJSON(snap)
	if err != nil {
		t.Fatal(err)
	}
	pdfBytes, pdfSHA, err := RenderPDF(snap)
	if err != nil {
		t.Fatal(err)
	}
	if jsonSHA == "" || pdfSHA == "" || jsonSHA == pdfSHA {
		t.Fatalf("sha json=%s pdf=%s", jsonSHA, pdfSHA)
	}
	if !strings.Contains(string(jsonBytes), "project-report-snapshot.v1") {
		t.Fatal("json missing schema")
	}
	if !strings.HasPrefix(string(pdfBytes), "%PDF") {
		t.Fatal("pdf missing header")
	}
	if !strings.Contains(string(pdfBytes), "vm-111") {
		t.Fatal("pdf missing vm summary")
	}
	dig, err := SnapshotDigest(snap)
	if err != nil || dig != jsonSHA {
		t.Fatalf("digest = %s err=%v", dig, err)
	}
}

func TestContainsSecretRejectsCredentialMaterial(t *testing.T) {
	if !ContainsSecret([]byte(`{"ibm_api_key":"x"}`)) {
		t.Fatal("expected secret detection")
	}
	snap := sampleSnapshot()
	raw, _, err := RenderJSON(snap)
	if err != nil {
		t.Fatal(err)
	}
	if ContainsSecret(raw) {
		t.Fatal("clean snapshot flagged")
	}
	bad := snap
	bad.ProjectName = "contains ibm_api_key material"
	if _, _, err := RenderJSON(bad); err == nil {
		t.Fatal("expected secret rejection")
	}
}

func TestPickArtifactLatestVersion(t *testing.T) {
	arts := []ArtifactRef{
		{ID: "a1", Kind: "terraform-plan", Version: 1, SHA256: "1"},
		{ID: "a2", Kind: "terraform-plan", Version: 3, SHA256: "3"},
		{ID: "a3", Kind: "terraform-plan", Version: 2, SHA256: "2"},
	}
	got := PickArtifact(arts, "terraform-plan")
	if got == nil || got.ID != "a2" || got.Version != 3 {
		t.Fatalf("got = %+v", got)
	}
	if PickArtifact(arts, "missing") != nil {
		t.Fatal("expected nil")
	}
}
