package store_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

func TestPostgresDurableExecutionAndArtifact(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := t.Context()
	pg, err := store.OpenPostgres(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pg.Close()
	if err := pg.Migrate(ctx); err != nil {
		t.Fatal(err)
	}

	tenantID, userID, projectID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	stageID := uuid.NewString()
	if err := pg.CreateTenant(ctx, store.Tenant{ID: tenantID, Status: store.TenantActive}); err != nil {
		t.Fatal(err)
	}
	if err := pg.CreateUser(ctx, store.User{ID: userID, Subject: userID}); err != nil {
		t.Fatal(err)
	}
	if err := pg.CreateMembership(ctx, store.Membership{ID: uuid.NewString(), TenantID: tenantID, UserID: userID, Role: store.RoleOperator}); err != nil {
		t.Fatal(err)
	}
	err = pg.CreateProject(ctx, store.Project{
		ID: projectID, TenantID: tenantID, Name: "pg-test", Status: store.ProjectCreated,
		ExecutionMode: "GUIDED", AccountRef: "ref", AccountID: 77, CreatedBy: userID,
		SourceScope: store.MarshalScope(store.SourceScope{SourceVMIDs: []string{"a", "b"}}),
	}, []store.ProjectVM{
		{ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, SourceVMID: "a", LifecycleState: "SELECTED"},
		{ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, SourceVMID: "b", LifecycleState: "SELECTED"},
	}, []store.Stage{
		{ID: stageID, StageType: "DISCOVERY", State: store.StageReady, StateVersion: 1},
	})
	if err != nil {
		t.Fatal(err)
	}

	artID := uuid.NewString()
	ver, err := pg.NextArtifactVersion(ctx, projectID, "discovery-output")
	if err != nil {
		t.Fatal(err)
	}
	// Non-canonical key order / spacing so JSONB would rewrite bytes if we relied on payload_json alone.
	payload := []byte(`{ "ok": true, "schema_version" : "discovery-output.v1", "z_last": 1, "a_first": 2 }`)
	sum := sha256.Sum256(payload)
	sha := hex.EncodeToString(sum[:])
	if err := pg.CreateArtifact(ctx, store.Artifact{
		ID: artID, TenantID: tenantID, ProjectID: projectID, Kind: "discovery-output", Version: ver,
		SHA256: sha, SchemaName: "discovery-output.v1", PayloadJSON: payload,
		Sensitivity: "restricted", Origin: store.OriginAgent,
	}); err != nil {
		t.Fatal(err)
	}

	attempt, err := pg.NextAttemptNo(ctx, stageID)
	if err != nil {
		t.Fatal(err)
	}
	execID := uuid.NewString()
	if err := pg.CreateExecution(ctx, store.AgentExecution{
		ID: execID, TenantID: tenantID, ProjectID: projectID, StageID: stageID,
		AgentID: "discovery-agent", AttemptNo: attempt, State: store.ExecRunning, Trigger: "INITIAL",
		FencingToken: 1, StartedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	done := time.Now().UTC()
	if err := pg.UpdateExecution(ctx, store.AgentExecution{
		ID: execID, TenantID: tenantID, ProjectID: projectID, StageID: stageID,
		AgentID: "discovery-agent", AttemptNo: attempt, State: store.ExecCompleted, Trigger: "INITIAL",
		Outcome: "SUCCEEDED", OutputArtifactID: artID, OutputSHA256: sha, ValidationVerdict: "ACCEPTED",
		FencingToken: 1, StartedAt: done.Add(-time.Second), CompletedAt: done,
		Blockers: []byte(`[]`), Warnings: []byte(`[]`), InputRefs: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}

	// Re-open pool to prove durability beyond the first connection.
	pg.Close()
	pg2, err := store.OpenPostgres(ctx, dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pg2.Close()

	got, err := pg2.GetExecution(ctx, tenantID, execID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Outcome != "SUCCEEDED" || got.OutputArtifactID != artID {
		t.Fatalf("%+v", got)
	}
	art, err := pg2.GetArtifact(ctx, tenantID, artID)
	if err != nil {
		t.Fatal(err)
	}
	if string(art.PayloadJSON) == "" || art.Version != ver {
		t.Fatalf("%+v", art)
	}
	gotSum := sha256.Sum256(art.PayloadJSON)
	if hex.EncodeToString(gotSum[:]) != art.SHA256 || art.SHA256 != sha {
		t.Fatalf("integrity broken: stored=%s read_hash=%s want=%s payload=%q",
			art.SHA256, hex.EncodeToString(gotSum[:]), sha, art.PayloadJSON)
	}
	if string(art.PayloadJSON) != string(payload) {
		t.Fatalf("payload bytes mutated: got=%q want=%q", art.PayloadJSON, payload)
	}
}
