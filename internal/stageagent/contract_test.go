package stageagent

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestEnvelopeJSONRoundTrip(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	execEnv := ExecutionEnvelope{
		ExecutionID:   "exec-1",
		ProjectID:     "proj-1",
		TenantID:      "tenant-1",
		StageID:       "stage-1",
		Stage:         StageDiscovery,
		AgentID:       "discovery-agent",
		AttemptNo:     1,
		Trigger:       TriggerInitial,
		ExecutionMode: ModeGuided,
		FencingToken:  1,
		InputRef:      ArtifactRef{ArtifactID: "art-in-1", Version: 1, SHA256: "abc123"},
		Deadline:      now.Add(time.Minute),
	}
	raw, err := json.Marshal(execEnv)
	require.NoError(t, err)
	var gotExec ExecutionEnvelope
	require.NoError(t, json.Unmarshal(raw, &gotExec))
	require.Empty(t, cmp.Diff(execEnv, gotExec))

	resEnv := ResultEnvelope{
		SchemaVersion:     "agent-result.v1",
		ExecutionID:       "exec-1",
		Stage:             StageDiscovery,
		AgentID:           "discovery-agent",
		AttemptNo:         1,
		Trigger:           TriggerInitial,
		Outcome:           OutcomeSucceeded,
		Summary:           "ok",
		Blockers:          []Blocker{},
		Warnings:          []Blocker{{Code: "inventory_imported", Severity: SeverityWarning, Category: CategoryMissingInfo, Message: "imported", ResolvableBy: ResolvableOperator}},
		OutputSchema:      SchemaDiscoveryOutput,
		OutputArtifactRef: "art-out-1",
		OutputSHA256:      "def456",
		StartedAt:         now,
		CompletedAt:       now.Add(time.Second),
	}
	raw, err = json.Marshal(resEnv)
	require.NoError(t, err)
	var gotRes ResultEnvelope
	require.NoError(t, json.Unmarshal(raw, &gotRes))
	require.Empty(t, cmp.Diff(resEnv, gotRes))
}

func TestMapFindingCategoryContract(t *testing.T) {
	cases := []struct {
		code     string
		category string
		by       string
	}{
		{"permission_denied", CategoryException, ResolvableEngineer},
		{"provider_timeout", CategoryException, ResolvableSystem},
		{"deadline_exceeded", CategoryException, ResolvableOperator},
		{"missing_vlan", CategoryEvidenceGap, ResolvableEngineer},
		{"invalid_inventory", CategoryUnsupported, ResolvableEngineer},
		{"boot_disk_unknown", CategoryMissingInfo, ResolvableOperator},
		{"os_unsupported", CategoryUnsupported, ResolvableEngineer},
	}
	for _, tc := range cases {
		cat, by := MapFindingCategory(tc.code)
		require.Equal(t, tc.category, cat, "code=%s", tc.code)
		require.Equal(t, tc.by, by, "code=%s", tc.code)
	}
}
