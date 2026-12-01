// Package tools composes read-only Eino tools over a caller-supplied inventory reader.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

const maxInventoryPageSize = 20

// Safe tool errors exclude raw reader errors and argument content.
var (
	ErrInvalidArguments    = errors.New("invalid inventory tool arguments")
	ErrSnapshotUnavailable = errors.New("inventory snapshot unavailable")
	ErrResourceNotFound    = errors.New("resource not found in inventory snapshot")
)

// InventoryReader supplies facts within the current invocation's scope.
// It must respect cancellation and must not retrieve credentials.
type InventoryReader interface {
	Inventory(context.Context) (classic.Inventory, error)
}

type listInput struct {
	Kind   string `json:"kind"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

type inventoryPage struct {
	Resources []classic.Resource `json:"resources"`
	Total     int                `json:"total"`
}

// NewInventoryTool constructs list_inventory without accessing the reader yet.
func NewInventoryTool(reader InventoryReader) (tool.InvokableTool, error) {
	if reader == nil {
		return nil, ErrSnapshotUnavailable
	}
	return utils.InferTool("list_inventory", "Read one page from this snapshot only. Kinds: vm, hardware, vlan, storage, router, gateway, firewall, adc, load_balancer, managed_service. Limit: 1–20.",
		func(ctx context.Context, input listInput) (inventoryPage, error) {
			inventory, err := readInventory(ctx, reader)
			if err != nil {
				return inventoryPage{}, err
			}
			page := inventoryPage{Resources: []classic.Resource{}}
			for _, resource := range inventory.Resources {
				if resource.Kind == input.Kind {
					if page.Total >= input.Offset && len(page.Resources) < input.Limit {
						page.Resources = append(page.Resources, resource)
					}
					page.Total++
				}
			}
			return page, nil
		}, utils.WithUnmarshalArguments(decodeListInput))
}

func decodeListInput(ctx context.Context, args string) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var input listInput
	if decodeArguments(args, &input) != nil || !validKind(input.Kind) || input.Offset < 0 || input.Limit < 1 || input.Limit > maxInventoryPageSize {
		return nil, ErrInvalidArguments
	}
	return input, nil
}

func decodeArguments(args string, out any) error {
	if len(args) > 2048 {
		return ErrInvalidArguments
	}
	decoder := json.NewDecoder(strings.NewReader(args))
	decoder.DisallowUnknownFields()
	if decoder.Decode(out) != nil || decoder.Decode(new(any)) != io.EOF {
		return ErrInvalidArguments
	}
	return nil
}

func readInventory(ctx context.Context, reader InventoryReader) (classic.Inventory, error) {
	if err := ctx.Err(); err != nil {
		return classic.Inventory{}, err
	}
	inventory, err := reader.Inventory(ctx)
	if ctx.Err() != nil {
		return classic.Inventory{}, ctx.Err()
	}
	if err != nil {
		return classic.Inventory{}, ErrSnapshotUnavailable
	}
	return inventory, nil
}

func validKind(kind string) bool {
	switch kind {
	case "subnet":
		return true
	default:
		return classic.IsInventoryKind(kind)
	}
}
