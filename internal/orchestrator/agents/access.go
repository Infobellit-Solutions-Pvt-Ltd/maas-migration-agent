package agents

import "context"

// Access is the artifact surface the Orchestrator provides to contract agents.
type Access interface {
	ReadArtifact(ctx context.Context, tenantID, projectID, artifactID string) (payload []byte, schema string, sha256 string, err error)
	WriteJSONArtifact(ctx context.Context, tenantID, projectID, executionID, kind, schema string, payload []byte) (id string, version int, sha256 string, err error)
}
