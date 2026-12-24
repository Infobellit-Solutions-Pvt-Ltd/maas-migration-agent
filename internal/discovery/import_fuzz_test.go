package discovery

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
)

func FuzzImportInventory(f *testing.F) {
	f.Add([]byte(`{"account_id":1,"resources":[]}`))
	f.Add([]byte(`{}`))
	f.Add([]byte(`invalid`))
	f.Fuzz(func(_ *testing.T, data []byte) {
		var imp stageagent.InventoryImport
		if json.Unmarshal(data, &imp) != nil {
			return
		}
		_, _ = ImportInventory(context.Background(), imp, 1)
	})
}
