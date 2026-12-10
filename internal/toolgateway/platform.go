package toolgateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// RegisterPlatformTools registers context.get, artifact.read, artifact.write.
func RegisterPlatformTools(g *Gateway, s store.Store) {
	g.Register(ToolSpec{
		Name: "context.get", SideEffect: SideEffectReadOnly,
		Profiles: []string{stageagent.ProfilePlatformStage},
		Agents:   []string{stageagent.AgentDiscovery, stageagent.AgentSourceDesign, stageagent.AgentProfileMapping},
		MaxRuntime: 5 * time.Second, MaxOutputBytes: 1 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				ProjectID string `json:"project_id"`
			}
			if err := json.Unmarshal(req.Arguments, &args); err != nil {
				return nil, ErrInvalidArgs
			}
			p, err := s.GetProject(ctx, req.TenantID, req.ProjectID)
			if err != nil {
				return nil, err
			}
			vms, err := s.ListProjectVMs(ctx, req.TenantID, req.ProjectID)
			if err != nil {
				return nil, err
			}
			ids := make([]string, 0, len(vms))
			for _, v := range vms {
				ids = append(ids, v.SourceVMID)
			}
			return map[string]any{
				"project_id":     p.ID,
				"tenant_id":      p.TenantID,
				"execution_mode": p.ExecutionMode,
				"account_ref":    p.AccountRef,
				"account_id":     p.AccountID,
				"source_vm_ids":  ids,
				"status":         p.Status,
			}, nil
		},
	})

	g.Register(ToolSpec{
		Name: "artifact.read", SideEffect: SideEffectReadOnly,
		Profiles: []string{stageagent.ProfilePlatformStage},
		Agents:   []string{stageagent.AgentDiscovery, stageagent.AgentSourceDesign, stageagent.AgentProfileMapping},
		MaxRuntime: 10 * time.Second, MaxOutputBytes: 64 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				ArtifactID string `json:"artifact_id"`
				Kind       string `json:"kind"`
				Version    int    `json:"version"`
			}
			if err := json.Unmarshal(req.Arguments, &args); err != nil {
				return nil, ErrInvalidArgs
			}
			var a store.Artifact
			var err error
			if args.ArtifactID != "" {
				a, err = s.GetArtifact(ctx, req.TenantID, args.ArtifactID)
			} else if args.Kind != "" && args.Version > 0 {
				a, err = s.GetArtifactByKindVersion(ctx, req.TenantID, req.ProjectID, args.Kind, args.Version)
			} else {
				return nil, ErrInvalidArgs
			}
			if err != nil {
				return nil, err
			}
			if a.ProjectID != req.ProjectID {
				return nil, ErrRejected
			}
			out := map[string]any{
				"artifact_id": a.ID,
				"kind":        a.Kind,
				"version":     a.Version,
				"sha256":      a.SHA256,
				"schema_name": a.SchemaName,
				"sensitivity": a.Sensitivity,
				"content_type": a.ContentType,
			}
			if len(a.PayloadJSON) > 0 {
				out["payload"] = json.RawMessage(a.PayloadJSON)
			}
			if len(a.PayloadBytes) > 0 {
				out["payload_text"] = string(a.PayloadBytes)
			}
			return out, nil
		},
	})

	g.Register(ToolSpec{
		Name: "artifact.write", SideEffect: SideEffectDBWriteScoped,
		Profiles: []string{stageagent.ProfilePlatformStage},
		Agents:   []string{stageagent.AgentDiscovery, stageagent.AgentSourceDesign, stageagent.AgentProfileMapping},
		MaxRuntime: 15 * time.Second, MaxOutputBytes: 1 << 20,
		Handler: func(ctx context.Context, req Request) (any, error) {
			var args struct {
				Kind         string          `json:"kind"`
				SchemaName   string          `json:"schema_name"`
				Sensitivity  string          `json:"sensitivity"`
				Origin       string          `json:"origin"`
				ContentType  string          `json:"content_type"`
				Payload      json.RawMessage `json:"payload"`
				PayloadText  string          `json:"payload_text"`
			}
			if err := json.Unmarshal(req.Arguments, &args); err != nil || args.Kind == "" {
				return nil, ErrInvalidArgs
			}
			if len(args.Payload) == 0 && args.PayloadText == "" {
				return nil, ErrInvalidArgs
			}
			if args.Sensitivity == "" {
				args.Sensitivity = "restricted"
			}
			if args.Origin == "" {
				args.Origin = store.OriginAgent
			}
			var digest []byte
			var payloadJSON json.RawMessage
			var payloadBytes []byte
			contentType := args.ContentType
			if args.PayloadText != "" {
				payloadBytes = []byte(args.PayloadText)
				digest = payloadBytes
				if contentType == "" {
					contentType = "application/xml"
				}
			} else {
				payloadJSON = args.Payload
				digest = args.Payload
				if contentType == "" {
					contentType = "application/json"
				}
			}
			sum := sha256.Sum256(digest)
			sha := hex.EncodeToString(sum[:])
			ver, err := s.NextArtifactVersion(ctx, req.ProjectID, args.Kind)
			if err != nil {
				return nil, err
			}
			id := uuid.NewString()
			a := store.Artifact{
				ID:                   id,
				TenantID:             req.TenantID,
				ProjectID:            req.ProjectID,
				Kind:                 args.Kind,
				Version:              ver,
				ContentType:          contentType,
				SHA256:               sha,
				SchemaName:           args.SchemaName,
				PayloadJSON:          payloadJSON,
				PayloadBytes:         payloadBytes,
				Sensitivity:          args.Sensitivity,
				Origin:               args.Origin,
				CreatedByExecutionID: req.ExecutionID,
			}
			if err := s.CreateArtifact(ctx, a); err != nil {
				return nil, err
			}
			return map[string]any{
				"artifact_id": id,
				"version":     ver,
				"sha256":      sha,
				"kind":        args.Kind,
			}, nil
		},
	})
}
