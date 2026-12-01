package rmm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
)

type jobLogRequest struct {
	Command string          `json:"cmd"`
	Args    jobLogArguments `json:"args"`
}

type jobLogArguments struct {
	JobID string `json:"--jobid"`
}

// JobLogResponse is transport evidence, not a migration completion decision.
// Body is vendor JSON and must pass through RedactedBody before diagnostic output.
type JobLogResponse struct {
	JobID      uint64
	HTTPStatus int
	Body       json.RawMessage `json:"-"`
	secrets    []string
}

// FetchJobLog reads one existing job log. It never starts or retries a migration.
// Authentication may precede the single log request; no request is replayed.
func (c *Client) FetchJobLog(ctx context.Context, jobID uint64) (*JobLogResponse, error) {
	request, err := buildJobLogRequest(jobID)
	if err != nil {
		return nil, err
	}
	token, err := c.sessionToken(ctx)
	if err != nil {
		return nil, err
	}
	body, status, err := c.postJSON(ctx, request, token, maxResponseBytes, normalizeJobLogResponse)
	if status == http.StatusUnauthorized {
		c.invalidateToken(token)
	}
	if err != nil {
		return nil, err
	}
	return &JobLogResponse{JobID: jobID, HTTPStatus: status, Body: body,
		secrets: []string{c.username, c.password, token}}, nil
}

// RedactedBody returns a new diagnostic copy with credentials and tokens removed.
// It does not mutate the original vendor response or interpret its status.
func (r *JobLogResponse) RedactedBody() (json.RawMessage, error) {
	if r == nil {
		return nil, ErrInvalidResponse
	}
	return redactJobLogResponse(r.Body, r.secrets...)
}

func buildJobLogRequest(jobID uint64) (jobLogRequest, error) {
	if jobID == 0 {
		return jobLogRequest{}, ErrInvalidRequest
	}
	return jobLogRequest{Command: "log show", Args: jobLogArguments{JobID: strconv.FormatUint(jobID, 10)}}, nil
}

func normalizeJobLogResponse(body []byte) ([]byte, error) {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || !json.Valid(body) {
		return nil, ErrInvalidResponse
	}
	// Preserve plain JSON log strings; unwrap strings only when they contain JSON.
	if body[0] == '"' {
		var wrapped string
		if json.Unmarshal(body, &wrapped) != nil {
			return nil, ErrInvalidResponse
		}
		decoded := bytes.TrimSpace([]byte(wrapped))
		if json.Valid(decoded) {
			body = decoded
		}
	}
	return body, nil
}
