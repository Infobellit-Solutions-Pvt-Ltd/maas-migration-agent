package tools

import (
	"context"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations/classic"
)

type detailInput struct {
	Kind       string `json:"kind"`
	ResourceID string `json:"resource_id"`
}

// NewResourceDetailsTool constructs get_resource_details over a scoped reader.
func NewResourceDetailsTool(reader InventoryReader) (tool.InvokableTool, error) {
	if reader == nil {
		return nil, ErrSnapshotUnavailable
	}
	return utils.InferTool("get_resource_details", "Read one resource by kind and resource_id from this snapshot only.",
		func(ctx context.Context, input detailInput) (classic.Resource, error) {
			inventory, err := readInventory(ctx, reader)
			if err != nil {
				return classic.Resource{}, err
			}
			for _, resource := range inventory.Resources {
				if resource.Kind == input.Kind && resource.ID == input.ResourceID {
					return resource, nil
				}
			}
			return classic.Resource{}, ErrResourceNotFound
		}, utils.WithUnmarshalArguments(decodeDetailInput))
}

func decodeDetailInput(ctx context.Context, args string) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var input detailInput
	if decodeArguments(args, &input) != nil || !validKind(input.Kind) || input.ResourceID == "" || len(input.ResourceID) > 64 {
		return nil, ErrInvalidArguments
	}
	return input, nil
}
