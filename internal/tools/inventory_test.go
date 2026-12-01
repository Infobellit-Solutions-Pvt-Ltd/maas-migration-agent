package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/tools"
)

type readerFunc func(context.Context) (classic.Inventory, error)

func (f readerFunc) Inventory(ctx context.Context) (classic.Inventory, error) { return f(ctx) }

func TestSnapshotToolsValidateBeforeReading(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, args string }{
		{"list", `{"kind":"vm","offset":0,"limit":21}`},
		{"list", `{"kind":"vm","offset":0,"limit":1,"account_id":99}`},
		{"list", `{"kind":"vm","offset":-1,"limit":1}`},
		{"list", `{"kind":"vm","offset":0,"limit":1} {}`},
		{"list", `null`},
		{"details", `{"kind":"credential","resource_id":"1"}`},
		{"details", `{"kind":"vm","resource_id":"1","connection_id":"other"}`},
		{"details", `{"kind":"vm","resource_id":""}`},
	} {
		t.Run(tc.name+tc.args, func(t *testing.T) {
			t.Parallel()
			reader := readerFunc(func(context.Context) (classic.Inventory, error) {
				t.Error("invalid arguments accessed reader")
				return classic.Inventory{}, nil
			})
			var item tool.InvokableTool
			var err error
			if tc.name == "list" {
				item, err = tools.NewInventoryTool(reader)
			} else {
				item, err = tools.NewResourceDetailsTool(reader)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := item.InvokableRun(t.Context(), tc.args); !errors.Is(err, tools.ErrInvalidArguments) {
				t.Fatalf("invalid arguments=%v", err)
			}
		})
	}
}

func TestSnapshotToolsPaginationAndLookup(t *testing.T) {
	t.Parallel()
	reader := readerFunc(func(context.Context) (classic.Inventory, error) {
		return classic.Inventory{Resources: []classic.Resource{{ID: "1", Kind: "vm"}, {ID: "2", Kind: "vm"}, {ID: "11", Kind: "vlan"}}}, nil
	})
	list, err := tools.NewInventoryTool(reader)
	if err != nil {
		t.Fatal(err)
	}
	body, err := list.InvokableRun(t.Context(), `{"kind":"vm","offset":1,"limit":1}`)
	var page struct {
		Resources []classic.Resource
		Total     int
	}
	if err != nil || json.Unmarshal([]byte(body), &page) != nil || page.Total != 2 || len(page.Resources) != 1 || page.Resources[0].ID != "2" {
		t.Fatal("inventory pagination lost scope or totals")
	}
	details, err := tools.NewResourceDetailsTool(reader)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := details.InvokableRun(t.Context(), `{"kind":"vm","resource_id":"11"}`); !errors.Is(err, tools.ErrResourceNotFound) {
		t.Fatal("lookup crossed resource kind")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := list.InvokableRun(ctx, `{"kind":"vm","offset":0,"limit":1}`); !errors.Is(err, context.Canceled) {
		t.Fatal("tool lost caller cancellation")
	}
}

func TestReaderErrorIsSanitized(t *testing.T) {
	t.Parallel()
	list, err := tools.NewInventoryTool(readerFunc(func(context.Context) (classic.Inventory, error) {
		return classic.Inventory{}, errors.New("private-credential")
	}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = list.InvokableRun(t.Context(), `{"kind":"vm","offset":0,"limit":1}`)
	if !errors.Is(err, tools.ErrSnapshotUnavailable) || strings.Contains(err.Error(), "private-credential") {
		t.Fatal("tool leaked the reader's raw failure")
	}
}
