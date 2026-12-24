package stageagent

import (
	"encoding/json"
	"testing"
)

func FuzzEnvelopeDecode(f *testing.F) {
	f.Add([]byte(`{"execution_id":"e1","stage":"DISCOVERY","outcome":"SUCCEEDED"}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`not-json`))
	f.Fuzz(func(_ *testing.T, data []byte) {
		var execEnv ExecutionEnvelope
		_ = json.Unmarshal(data, &execEnv)
		var resEnv ResultEnvelope
		_ = json.Unmarshal(data, &resEnv)
	})
}
