// Package toolgateway is the in-process policy registry for stage tool calls.
package toolgateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/stageagent"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/store"
	"github.com/google/uuid"
)

// Side-effect classes.
const (
	SideEffectReadOnly     = "READ_ONLY"
	SideEffectDBWriteScoped = "DB_WRITE_SCOPED"
)

// Call statuses.
const (
	StatusSucceeded = "SUCCEEDED"
	StatusFailed    = "FAILED"
	StatusRejected  = "REJECTED"
)

// Errors.
var (
	ErrRejected     = errors.New("tool_rejected")
	ErrUnknownTool  = errors.New("unknown_tool")
	ErrInvalidArgs  = errors.New("invalid_tool_args")
	ErrToolFailed   = errors.New("tool_failed")
)

// ToolSpec describes one registered tool.
type ToolSpec struct {
	Name           string
	SideEffect     string
	Profiles       []string
	Agents         []string
	InputSchema    string
	MaxRuntime     time.Duration
	MaxOutputBytes int
	Handler        Handler
}

// Handler executes a tool after policy checks.
type Handler func(ctx context.Context, req Request) (any, error)

// Request is a Gateway invoke request.
type Request struct {
	Name           string
	TenantID       string
	ProjectID      string
	ExecutionID    string
	AgentID        string
	Profile        string
	FencingToken   int64
	Arguments      json.RawMessage
	PayloadRef     string
	PayloadSHA256  string
}

// Response is a Gateway invoke result.
type Response struct {
	Result        any
	ResultRef     string
	PayloadSHA256 string
	Status        string
	ErrorCode     string
	DurationMS    int
}

// Scratch holds intermediate non-persisted refs for one execution.
type Scratch struct {
	mu   sync.Mutex
	data map[string]json.RawMessage
}

// NewScratch returns an empty scratch pad.
func NewScratch() *Scratch { return &Scratch{data: map[string]json.RawMessage{}} }

// Put stores a scratch blob and returns its ref.
func (s *Scratch) Put(prefix string, v any) (string, string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256(b)
	ref := prefix + ":" + hex.EncodeToString(sum[:8])
	s.mu.Lock()
	s.data[ref] = b
	s.mu.Unlock()
	return ref, hex.EncodeToString(sum[:]), nil
}

// Get loads a scratch blob.
func (s *Scratch) Get(ref string) (json.RawMessage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.data[ref]
	return b, ok
}

// Gateway dispatches allowlisted tools.
type Gateway struct {
	store    store.Store
	specs    map[string]ToolSpec
	scratch  map[string]*Scratch // execution_id -> scratch
	mu       sync.Mutex
}

// New builds a Gateway with no tools registered.
func New(s store.Store) *Gateway {
	return &Gateway{store: s, specs: map[string]ToolSpec{}, scratch: map[string]*Scratch{}}
}

// Register adds a tool. Later registrations overwrite the same name.
func (g *Gateway) Register(spec ToolSpec) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.specs[spec.Name] = spec
}

// ScratchFor returns (or creates) the execution scratch pad.
func (g *Gateway) ScratchFor(executionID string) *Scratch {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s, ok := g.scratch[executionID]; ok {
		return s
	}
	s := NewScratch()
	g.scratch[executionID] = s
	return s
}

// ClearScratch drops intermediate refs after a stage finishes.
func (g *Gateway) ClearScratch(executionID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.scratch, executionID)
}

// Invoke runs policy checks then the handler.
func (g *Gateway) Invoke(ctx context.Context, req Request) (Response, error) {
	start := time.Now()
	g.mu.Lock()
	spec, ok := g.specs[req.Name]
	g.mu.Unlock()
	if !ok {
		_ = g.record(ctx, req, StatusRejected, "", "unknown_tool", start)
		return Response{Status: StatusRejected, ErrorCode: "unknown_tool"}, ErrUnknownTool
	}
	if err := g.store.EnsureNotFrozen(ctx, req.TenantID); err != nil {
		_ = g.record(ctx, req, StatusRejected, "", "tenant_frozen", start)
		return Response{Status: StatusRejected, ErrorCode: "tenant_frozen"}, ErrRejected
	}
	if !profileAllows(spec, req.Profile) || !agentAllows(spec, req.AgentID) {
		_ = g.auditReject(ctx, req, "profile_or_agent")
		_ = g.record(ctx, req, StatusRejected, "", "not_allowed", start)
		return Response{Status: StatusRejected, ErrorCode: "not_allowed"}, ErrRejected
	}
	if req.PayloadSHA256 == "" && len(req.Arguments) > 0 {
		sum := sha256.Sum256(req.Arguments)
		req.PayloadSHA256 = hex.EncodeToString(sum[:])
	}
	runCtx := ctx
	var cancel context.CancelFunc
	if spec.MaxRuntime > 0 {
		runCtx, cancel = context.WithTimeout(ctx, spec.MaxRuntime)
		defer cancel()
	}
	result, err := spec.Handler(runCtx, req)
	if err != nil {
		code := "tool_failed"
		if errors.Is(err, ErrInvalidArgs) {
			code = "invalid_args"
		}
		_ = g.record(ctx, req, StatusFailed, "", code, start)
		return Response{Status: StatusFailed, ErrorCode: code, DurationMS: int(time.Since(start).Milliseconds())}, err
	}
	if spec.MaxOutputBytes > 0 {
		if b, e := json.Marshal(result); e == nil && len(b) > spec.MaxOutputBytes {
			_ = g.record(ctx, req, StatusFailed, "", "output_too_large", start)
			return Response{Status: StatusFailed, ErrorCode: "output_too_large"}, ErrToolFailed
		}
	}
	dur := int(time.Since(start).Milliseconds())
	_ = g.record(ctx, req, StatusSucceeded, "", "", start)
	return Response{Result: result, PayloadSHA256: req.PayloadSHA256, Status: StatusSucceeded, DurationMS: dur}, nil
}

// InvokeFromEnvelope fills identity fields from the execution envelope.
func (g *Gateway) InvokeFromEnvelope(ctx context.Context, env stageagent.ExecutionEnvelope, profile, name string, args any) (Response, error) {
	b, err := json.Marshal(args)
	if err != nil {
		return Response{}, ErrInvalidArgs
	}
	sum := sha256.Sum256(b)
	return g.Invoke(ctx, Request{
		Name:          name,
		TenantID:      env.TenantID,
		ProjectID:     env.ProjectID,
		ExecutionID:   env.ExecutionID,
		AgentID:       env.AgentID,
		Profile:       profile,
		FencingToken:  env.FencingToken,
		Arguments:     b,
		PayloadSHA256: hex.EncodeToString(sum[:]),
	})
}

func profileAllows(spec ToolSpec, profile string) bool {
	for _, p := range spec.Profiles {
		if p == profile || p == stageagent.ProfilePlatformStage || p == stageagent.ProfileDiscoveryReadonly {
			// Tool is allowed if caller's profile is in the tool's Profiles list,
			// or caller uses the union of discovery-readonly + platform-stage.
			_ = p
		}
	}
	for _, p := range spec.Profiles {
		if p == profile {
			return true
		}
	}
	// Stage agent ceilings are <stage>-readonly ∪ platform-stage.
	if profile == stageagent.ProfileDiscoveryReadonly || profile == stageagent.ProfileDesignReadonly {
		for _, p := range spec.Profiles {
			if p == profile || p == stageagent.ProfilePlatformStage {
				return true
			}
		}
	}
	return false
}

func agentAllows(spec ToolSpec, agentID string) bool {
	if len(spec.Agents) == 0 {
		return true
	}
	for _, a := range spec.Agents {
		if a == agentID {
			return true
		}
	}
	return false
}

func (g *Gateway) record(ctx context.Context, req Request, status, resultRef, errCode string, start time.Time) error {
	return g.store.CreateToolInvocation(ctx, store.ToolInvocation{
		ID:            uuid.NewString(),
		TenantID:      req.TenantID,
		ProjectID:     req.ProjectID,
		ExecutionID:   req.ExecutionID,
		AgentID:       req.AgentID,
		ToolName:      req.Name,
		Profile:       req.Profile,
		Status:        status,
		PayloadSHA256: req.PayloadSHA256,
		PayloadRef:    req.PayloadRef,
		ResultRef:     resultRef,
		ErrorCode:     errCode,
		DurationMS:    int(time.Since(start).Milliseconds()),
		StartedAt:     start,
	})
}

func (g *Gateway) auditReject(ctx context.Context, req Request, reason string) error {
	payload, _ := json.Marshal(map[string]string{"tool": req.Name, "reason": reason, "agent_id": req.AgentID})
	return g.store.AppendAudit(ctx, store.AuditEvent{
		ID:        uuid.NewString(),
		TenantID:  req.TenantID,
		ProjectID: req.ProjectID,
		EventType: "TOOL_REJECTED",
		Payload:   payload,
	})
}
