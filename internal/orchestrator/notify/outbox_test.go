package notify_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/notify"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/store"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	url := os.Getenv("MAAS_TEST_DATABASE_URL")
	if url == "" {
		url = os.Getenv("MAAS_DATABASE_URL")
	}
	if url == "" {
		t.Skip("MAAS_TEST_DATABASE_URL or MAAS_DATABASE_URL required")
	}
	st, err := store.Open(context.Background(), url)
	if err != nil {
		t.Skipf("database unavailable: %v", err)
	}
	t.Cleanup(st.Close)
	return st
}

func seedProject(t *testing.T, st *store.Store) (tenantID, projectID string) {
	t.Helper()
	ctx := context.Background()
	tenantID = uuid.NewString()
	projectID = uuid.NewString()
	if err := st.EnsureTenant(ctx, tenantID); err != nil {
		t.Fatalf("tenant: %v", err)
	}
	vms := []store.VM{
		{ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, SourceVMID: "1", LifecycleState: "SELECTED"},
		{ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, SourceVMID: "2", LifecycleState: "SELECTED"},
	}
	stages := []store.Stage{
		{ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID, StageType: "DISCOVERY", State: "READY", StateVersion: 1},
	}
	if err := st.InsertProject(ctx, store.Project{
		ID: projectID, TenantID: tenantID, Name: "notify-test", Status: "IN_PROGRESS",
		ExecutionMode: "GUIDED", ProjectVersion: 1, SourceVMIDs: []string{"1", "2"},
		TargetRegion: "us-south", TargetZone: "us-south-1", AccountRef: uuid.NewString(), CreatedBy: "test",
	}, vms, stages); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return tenantID, projectID
}

func TestOutboxClaimFenceReclaimAndConfigPause(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	tenantID, projectID := seedProject(t, st)

	payload, _ := json.Marshal(notify.Payload{
		SchemaVersion: "maas-notification.v1",
		EventType:     notify.EventStageExecutionFailed,
		Severity:      "high",
		TenantID:      tenantID,
		ProjectID:     projectID,
		OccurredAt:    time.Now().UTC(),
	})
	key := tenantID + ":TEAMS_WORKFLOWS:STAGE_EXECUTION_FAILED:" + uuid.NewString()
	execID := uuid.NewString()
	inserted, err := st.InsertNotificationOutbox(ctx, store.NotificationOutbox{
		ID: uuid.NewString(), TenantID: tenantID, ProjectID: projectID,
		ExecutionID: &execID, EventType: string(notify.EventStageExecutionFailed),
		Severity: "high", Provider: notify.ProviderTeamsWorkflows, IdempotencyKey: key,
		Payload: payload, Status: notify.StatusPending, NextAttemptAt: time.Now().UTC(),
	})
	if err != nil || !inserted {
		t.Fatalf("insert: inserted=%v err=%v", inserted, err)
	}

	cfg := notify.Config{
		Enabled: true, WebhookURL: "https://example.invalid/hook",
		HTTPTimeout: 2 * time.Second, MaxDeliveryAttempts: 3,
		BatchSize: 5, DeliveryConcurrency: 2, LeaseDurationMin: time.Minute,
		ProcessingSlack: time.Second, BackoffBase: time.Second, BackoffMax: time.Minute,
		ConsoleBaseURL: "http://127.0.0.1:3000",
	}
	var calls int
	provider := mockSend(func(ctx context.Context, body []byte) (notify.WorkflowAcceptedAck, error) {
		calls++
		return notify.WorkflowAcceptedAck{StatusCode: 202, AcceptedAt: time.Now().UTC()}, nil
	})
	svc := notify.NewService(st, cfg, provider, nil)

	// Config pause: enabled but invalid URL host still "ready" if https - use empty URL
	cfg.WebhookURL = ""
	svc.SetConfig(cfg)
	w := notify.NewWorker(svc, st, cfg, nil)
	w.TickOnce(ctx)
	if calls != 0 {
		t.Fatal("expected config pause to skip delivery")
	}

	cfg.WebhookURL = "https://example.invalid/hook"
	svc.SetConfig(cfg)
	svc.SetProvider(provider)
	w = notify.NewWorker(svc, st, cfg, nil)

	claimed, err := st.ClaimNotificationOutbox(ctx, "owner-a", time.Minute, 10)
	if err != nil || len(claimed) == 0 {
		t.Fatalf("claim: %v len=%d", err, len(claimed))
	}
	row := claimed[0]
	oldToken := *row.LeaseToken

	// Expire lease and reclaim
	if err := st.ExecSQL(ctx, `UPDATE notification_outbox SET lease_until = now() - interval '1 second' WHERE id = $1`, row.ID); err != nil {
		t.Fatal(err)
	}
	n, err := st.ReclaimExpiredNotificationLeases(ctx)
	if err != nil || n < 1 {
		t.Fatalf("reclaim n=%d err=%v", n, err)
	}

	claimed2, err := st.ClaimNotificationOutbox(ctx, "owner-a", time.Minute, 10)
	if err != nil || len(claimed2) == 0 {
		t.Fatalf("reclaim claim: %v", err)
	}
	newToken := *claimed2[0].LeaseToken
	if newToken == oldToken {
		t.Fatal("expected new lease_token after reclaim")
	}

	// Stale fencing: old token must not complete
	ok, err := st.CompleteNotificationOutbox(ctx, row.ID, oldToken, notify.StatusDelivered, nil, nil)
	if err != nil || ok {
		t.Fatalf("stale complete should fail: ok=%v err=%v", ok, err)
	}
	if err := svc.DeliverOne(ctx, claimed2[0]); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls=%d", calls)
	}
	got, err := st.GetNotificationOutboxByID(ctx, row.ID)
	if err != nil || got.Status != notify.StatusDelivered {
		t.Fatalf("status=%s err=%v", got.Status, err)
	}

	// Retention must not delete in-flight; delivered with future retention stays
	deleted, err := st.DeleteExpiredNotifications(ctx, 24*time.Hour, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 0 {
		t.Fatalf("unexpected delete count %d", deleted)
	}
}

type mockSendFunc func(ctx context.Context, body []byte) (notify.WorkflowAcceptedAck, error)

func mockSend(fn mockSendFunc) notify.Provider {
	return mockProvider{fn: fn}
}

type mockProvider struct {
	fn mockSendFunc
}

func (m mockProvider) Send(ctx context.Context, body []byte) (notify.WorkflowAcceptedAck, error) {
	return m.fn(ctx, body)
}
