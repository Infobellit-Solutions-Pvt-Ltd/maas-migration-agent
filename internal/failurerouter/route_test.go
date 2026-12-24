package failurerouter

import (
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"pgregory.net/rapid"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestClassifyTable(t *testing.T) {
	cases := []struct {
		name           string
		category       string
		verdict        string
		autoRetryCount int
		wantClass      string
		wantAction     string
		wantCode       string
	}{
		{"validation rejected", "provider_timeout", stageagent.VerdictRejected, 0, ClassInvalidOutput, ActionRetryApproval, "validation_rejected"},
		{"transient auto retry", "provider_timeout", "", 0, ClassTransient, ActionAutoRetry, "provider_timeout"},
		{"transient pause after cap", "provider_unavailable", "", 2, ClassTransient, ActionPause, "provider_unavailable"},
		{"access pause", "permission_denied", "", 0, ClassAccess, ActionPause, "permission_denied"},
		{"deadline pause", "deadline_exceeded", "", 0, ClassDeadline, ActionPause, "deadline_exceeded"},
		{"limit escalate", "collection_limit", "", 0, ClassLimit, ActionEscalate, "collection_limit"},
		{"invalid data escalate", "invalid_inventory", "", 0, ClassInvalidData, ActionEscalate, "invalid_inventory"},
		{"unknown category", "custom_err", "", 0, ClassAnalysis, ActionEscalate, "custom_err"},
		{"empty category", "", "", 0, ClassAnalysis, ActionEscalate, "analysis_failed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := Classify("exec-1", stageagent.StageDiscovery, tc.category, tc.verdict, 1, stageagent.TriggerInitial, tc.autoRetryCount)
			require.Equal(t, stageagent.SchemaFailureDiagnosis, d.SchemaVersion)
			require.Equal(t, tc.wantClass, d.FailureClass)
			require.Equal(t, tc.wantAction, d.RecommendedAction)
			require.Equal(t, []string{tc.wantCode}, d.Codes)
			require.Len(t, d.History, 1)
		})
	}
}

func TestClassifyProperties(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		cat := rapid.String().Draw(rt, "category")
		verdict := rapid.SampledFrom([]string{"", stageagent.VerdictAccepted, stageagent.VerdictRejected}).Draw(rt, "verdict")
		retries := rapid.IntRange(0, 5).Draw(rt, "retries")

		d := Classify("exec-p", stageagent.StageDiscovery, cat, verdict, 1, stageagent.TriggerInitial, retries)
		if d.FailureClass == "" || d.RecommendedAction == "" || len(d.Codes) == 0 {
			rt.Fatalf("incomplete diagnosis: %+v", d)
		}
		if verdict == stageagent.VerdictRejected && d.RecommendedAction != ActionRetryApproval {
			rt.Fatalf("rejected verdict must recommend RETRY_APPROVAL, got %s", d.RecommendedAction)
		}
	})
}
