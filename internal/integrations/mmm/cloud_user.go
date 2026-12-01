package mmm

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/integrations"
)

// ShowCloudUser reads the complete list using the captured command contract,
// then matches the name locally. This read operation retries once after a 400
// or 401 because legacy MMM appliances can report expired sessions as 400.
func (c *Client) ShowCloudUser(ctx context.Context, name string) (Observation, error) {
	if !validName(name) {
		return Observation{}, ErrInvalidRequest
	}
	body, _, err := c.showCloudUsers(ctx)
	if err != nil {
		return Observation{}, registrationError(err)
	}
	observation, err := parseCloudUserObservation(body, name)
	if err != nil {
		return Observation{}, integrations.ErrDependency
	}
	return observation, nil
}

// showCloudUsers owns the shared bounded, read-only lookup and authentication retry.
func (c *Client) showCloudUsers(ctx context.Context) ([]byte, int, error) {
	for attempt := 0; attempt < 2; attempt++ {
		token, err := c.sessionToken(ctx)
		if err != nil {
			return nil, 0, err
		}
		body, status, err := c.post(ctx, command{Command: "clouduser show"}, token)
		if status == http.StatusBadRequest || status == http.StatusUnauthorized {
			c.invalidateToken(token)
			if attempt == 0 {
				continue
			}
		}
		return body, status, err
	}
	return nil, http.StatusUnauthorized, &RequestError{Reason: ErrHTTPStatus, StatusCode: http.StatusUnauthorized}
}

func parseCloudUserObservation(body []byte, name string) (Observation, error) {
	// RawMessage is used only for the small selected scalar fields. Unknown
	// properties (including apikey and cloud) are skipped by encoding/json.
	type row struct {
		Name     string          `json:"name"`
		Provider json.RawMessage `json:"provider"`
		Region   json.RawMessage `json:"datacenter"`
		State    json.RawMessage `json:"state"`
	}
	var response struct {
		MessageID string `json:"msgid"`
		Payload   struct {
			Info *[]row `json:"info"`
		} `json:"payload"`
	}
	if json.Unmarshal(body, &response) != nil || response.MessageID != "NTC_CLOUDUSER_SHOWN" || response.Payload.Info == nil {
		return Observation{}, ErrInvalidResponse
	}
	var found Observation
	for _, item := range *response.Payload.Info {
		if item.Name != name {
			continue
		}
		if found.Found {
			return Observation{}, ErrInvalidResponse
		}
		found.Found, found.Name = true, item.Name
		for _, field := range []struct {
			raw         json.RawMessage
			destination *string
		}{
			{raw: item.Provider, destination: &found.Provider},
			{raw: item.Region, destination: &found.Region},
			{raw: item.State, destination: &found.State},
		} {
			if json.Unmarshal(field.raw, field.destination) != nil || strings.TrimSpace(*field.destination) == "" {
				return Observation{}, ErrInvalidResponse
			}
		}
	}
	return found, nil
}
