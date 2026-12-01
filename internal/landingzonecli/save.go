package landingzonecli

import (
	"context"
	"encoding/json"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/commandio"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/landingzone"
)

// Save creates a new private request file. Its parent must already exist.
func Save(ctx context.Context, path string, result landingzone.Result, maxBytes int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if maxBytes <= 0 {
		return landingzone.ErrLimit
	}
	if landingzone.ValidateResult(result) != nil {
		return ErrInput
	}
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return ErrInput
	}
	if len(data) >= maxBytes {
		return landingzone.ErrLimit
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if commandio.WriteNewFiles([]commandio.File{{Path: path, Data: append(data, '\n')}}) != nil {
		return ErrOutput
	}
	return nil
}
