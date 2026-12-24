package rsync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

const (
	ModeMock = "mock"
	ModeLive = "live"

	// DirectionPull runs rsync on the destination, fetching from the source.
	// MaaS always names direction explicitly on every stage start.
	DirectionPull = "pull"

	// WholeServerPath is the only path Echo accepts for whole-server copies.
	WholeServerPath = "/"

	// RemoteWritersStopped is the literal confirmation Echo requires to release
	// a held destination lock.
	RemoteWritersStopped = "remote-writers-stopped"
)

// Config controls mock/live Echo v1.2 access.
type Config struct {
	Mode        string // mock | live | empty=auto
	BaseURL     string
	BearerToken string
	HTTPClient  *http.Client
	Timeout     time.Duration
}

// HostEndpoint is one side of an rsync-over-SSH copy.
type HostEndpoint struct {
	IP   string `json:"ip"`
	User string `json:"user,omitempty"`
	Port int    `json:"port,omitempty"`
	Path string `json:"path"`
}

// SyncOptions carries per-workload Echo v1.2 overrides. Echo validates them on
// every stage start, so they must travel with every stage request.
type SyncOptions struct {
	Direction               string   `json:"direction,omitempty"`
	RsyncBandwidthLimitKbps int      `json:"rsync_bandwidth_limit_kbps,omitempty"`
	WholeServer             bool     `json:"whole_server,omitempty"`
	Exclude                 []string `json:"exclude,omitempty"`
	ExtraMounts             []string `json:"extra_mounts,omitempty"`
}

// StartRequest is the Echo v1.2 body for POST /migrations/{id}/stages/{stage}.
type StartRequest struct {
	WorkloadID      string       `json:"workload_id"`
	Source          HostEndpoint `json:"source"`
	Destination     HostEndpoint `json:"destination"`
	RecoveryEnabled bool         `json:"recovery_enabled"`
	SyncOptions     *SyncOptions `json:"sync_options,omitempty"`
}

// StartResponse is Echo's 202 response when a stage is accepted.
type StartResponse struct {
	TaskID       string          `json:"task_id,omitempty"`
	WorkloadID   string          `json:"workload_id,omitempty"`
	MigrationID  string          `json:"migration_id,omitempty"`
	WorkflowID   string          `json:"workflow_id,omitempty"`
	WorkflowType string          `json:"workflow_type,omitempty"`
	RunID        string          `json:"run_id,omitempty"`
	Status       string          `json:"status,omitempty"`
	Mode         string          `json:"mode,omitempty"`
	Stages       json.RawMessage `json:"stages,omitempty"`
	Warnings     []string        `json:"warnings,omitempty"`
}

// Progress is Echo's step counter object.
type Progress struct {
	Percent        int `json:"percent"`
	CompletedSteps int `json:"completed_steps"`
	TotalSteps     int `json:"total_steps"`
}

// PercentOrZero returns Percent or 0 when Progress is nil.
func (p *Progress) PercentOrZero() int {
	if p == nil {
		return 0
	}
	return p.Percent
}

// StageStatus is one stage entry in GET /migrations/{id}/status.
type StageStatus struct {
	Name          string    `json:"name,omitempty"`
	Stage         string    `json:"stage,omitempty"`
	Status        string    `json:"status"`
	Progress      *Progress `json:"progress,omitempty"`
	FailureReason string    `json:"failure_reason,omitempty"`
}

// StatusResponse is the body of GET /migrations/{id}/status.
type StatusResponse struct {
	OverallStatus string        `json:"overall_status"`
	CurrentStage  string        `json:"current_stage"`
	Progress      *Progress     `json:"progress,omitempty"`
	Stages        []StageStatus `json:"stages"`
	WorkloadID    string        `json:"workload_id,omitempty"`
	MigrationID   string        `json:"migration_id,omitempty"`
	FailureReason string        `json:"failure_reason,omitempty"`
}

// StageFailure is Echo's structured failure detail on a stage-failed event.
type StageFailure struct {
	What    string `json:"what,omitempty"`
	Why     string `json:"why,omitempty"`
	How     string `json:"how,omitempty"`
	Details string `json:"details,omitempty"`
}

// StageEvent is one entry from GET /migrations/{id}/stages/{stage}/events.
type StageEvent struct {
	Sequence     int64             `json:"sequence"`
	Stage        string            `json:"stage,omitempty"`
	OccurredAt   time.Time         `json:"occurred_at"`
	Type         string            `json:"type"`
	Status       string            `json:"status"`
	PublicStatus string            `json:"public_status"`
	Message      string            `json:"message,omitempty"`
	Outputs      map[string]string `json:"outputs,omitempty"`
	Failure      *StageFailure     `json:"failure,omitempty"`
}

// StageEventsResponse is the body of GET /migrations/{id}/stages/{stage}/events.
type StageEventsResponse struct {
	WorkloadID string       `json:"workload_id"`
	Stage      string       `json:"stage"`
	Since      int64        `json:"since"`
	Events     []StageEvent `json:"events"`
	Truncated  bool         `json:"truncated,omitempty"`
	NextSince  int64        `json:"next_since,omitempty"`
}

// ActionResponse is the body of pause, continue, cancel, and recover.
type ActionResponse struct {
	Status     string `json:"status,omitempty"`
	Message    string `json:"message,omitempty"`
	Error      string `json:"error,omitempty"`
	WorkloadID string `json:"workload_id,omitempty"`
}

// ActionInput carries parameters for pause/continue/cancel/recover.
type ActionInput struct {
	WorkloadID     string `json:"workload_id"`
	Action         string `json:"action"`
	Reason         string `json:"reason,omitempty"`
	Stage          string `json:"stage,omitempty"`
	Operation      string `json:"operation,omitempty"`
	ConfirmStopped bool   `json:"confirm_stopped,omitempty"`
}

// LockRecord is one destination lock from GET /locks.
type LockRecord struct {
	MigrationID string `json:"migration_id"`
	WorkflowID  string `json:"workflow_id"`
	DestHost    string `json:"dest_host"`
	AcquiredAt  string `json:"acquired_at"`
}

type locksResponse struct {
	Locks []LockRecord `json:"locks"`
}

// ReleaseLockResponse is the body of POST /migrations/{id}/release-lock.
type ReleaseLockResponse struct {
	Released  bool   `json:"released"`
	DestHost  string `json:"dest_host"`
	WasHeldBy string `json:"was_held_by"`
	Note      string `json:"note"`
}

// HealthResponse is the body of GET /health and GET /health/ready.
type HealthResponse struct {
	Status   string `json:"status"`
	Database string `json:"database,omitempty"`
	Temporal string `json:"temporal,omitempty"`
}

// APIError is a non-2xx response from Echo v1.2.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	if e.StatusCode == http.StatusBadRequest && strings.Contains(e.Message, "ECHO_ALLOW_WHOLE_SERVER") {
		return "whole-server migration is switched off on the migration service; enable ECHO_ALLOW_WHOLE_SERVER=1 on the Echo controller, or migrate folders instead"
	}
	if e.Message == "" {
		return fmt.Sprintf("echo api error (HTTP %d)", e.StatusCode)
	}
	return e.Message
}

// Workload is one per-VM Echo workload (no secrets).
type Workload struct {
	ID          string `json:"id"`
	SourceVMID  string `json:"source_vm_id"`
	TargetVSIID string `json:"target_vsi_id"`
	LastStage   string `json:"last_stage"`
	Status      string `json:"status"`
	CutoverDone bool   `json:"cutover_done"`
	Mode        string `json:"mode"`
}

// StartStageInput starts one Echo v1.2 stage.
type StartStageInput struct {
	WorkloadID         string
	Stage              string
	ApplicationStopped bool
	FinalDelta         bool
	SourceVMID         string
	TargetVSIID        string
	Source             HostEndpoint
	Destination        HostEndpoint
	RecoveryEnabled    *bool
	SyncOptions        *SyncOptions
}

// StageResult is returned after starting a stage (no secrets).
type StageResult struct {
	WorkloadID    string   `json:"workload_id"`
	Stage         string   `json:"stage"`
	Status        string   `json:"status"`
	Message       string   `json:"message,omitempty"`
	FailureReason string   `json:"failure_reason,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
	TaskID        string   `json:"task_id,omitempty"`
	WorkflowID    string   `json:"workflow_id,omitempty"`
	RunID         string   `json:"run_id,omitempty"`
	FinalDelta    bool     `json:"final_delta,omitempty"`
	Mode          string   `json:"mode"`
}

// PollResult is normalized status + monitoring health + raw Echo v1.2 status.
type PollResult struct {
	WorkloadID       string          `json:"workload_id"`
	Stage            string          `json:"stage"`
	Status           string          `json:"status"`
	MonitoringStatus string          `json:"monitoring_status"`
	ProgressPercent  int             `json:"progress_percent,omitempty"`
	FailureReason    string          `json:"failure_reason,omitempty"`
	Message          string          `json:"message,omitempty"`
	Mode             string          `json:"mode"`
	RawStatus        *StatusResponse `json:"raw_status,omitempty"`
}

type mockState struct {
	wl            Workload
	failNext      string
	holdLockOnErr bool
	destHost      string
	stageStates   map[string]string
	stageFailure  map[string]string
	stageEvents   map[string][]StageEvent
	events        []string
	nextSeq       int64
}

// Engine runs mock or live Echo v1.2 stage operations.
type Engine struct {
	cfg   Config
	mu    sync.Mutex
	mock  map[string]*mockState
	locks map[string]LockRecord // keyed by dest_host
}

// NewEngine resolves mode (mock when no Echo URL unless forced live).
func NewEngine(cfg Config) *Engine {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 60 * time.Second
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: cfg.Timeout}
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	if mode == "" {
		mode = strings.ToLower(strings.TrimSpace(os.Getenv("MAAS_RSYNC_MODE")))
	}
	base := strings.TrimSpace(cfg.BaseURL)
	if base == "" {
		base = strings.TrimSpace(os.Getenv("ECHO_BASE_URL"))
	}
	token := strings.TrimSpace(cfg.BearerToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("ECHO_BEARER_TOKEN"))
	}
	cfg.BaseURL = strings.TrimRight(base, "/")
	cfg.BearerToken = token
	if mode != ModeLive && mode != ModeMock {
		if cfg.BaseURL == "" {
			mode = ModeMock
		} else {
			mode = ModeLive
		}
	}
	if mode == ModeLive && cfg.BaseURL == "" {
		mode = ModeMock
	}
	cfg.Mode = mode
	return &Engine{
		cfg:   cfg,
		mock:  map[string]*mockState{},
		locks: map[string]LockRecord{},
	}
}

// Mode returns mock|live.
func (e *Engine) Mode() string {
	if e == nil {
		return ModeMock
	}
	return e.cfg.Mode
}

// FailNextStage injects a failure for the next StartStage of that name (mock only).
func (e *Engine) FailNextStage(workloadID, stage string) {
	if e == nil || e.cfg.Mode != ModeMock {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if st, ok := e.mock[workloadID]; ok {
		st.failNext = stage
	}
}

// FailNextStageWithLock injects a failure that leaves a held destination lock (mock only).
func (e *Engine) FailNextStageWithLock(workloadID, stage, destHost string) {
	if e == nil || e.cfg.Mode != ModeMock {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if st, ok := e.mock[workloadID]; ok {
		st.failNext = stage
		st.holdLockOnErr = true
		if strings.TrimSpace(destHost) != "" {
			st.destHost = strings.TrimSpace(destHost)
		}
	}
}

// Health checks Echo availability (GET /health).
func (e *Engine) Health(ctx context.Context) error {
	_, _, err := e.HealthDetail(ctx)
	return err
}

// HealthDetail queries GET /health and GET /health/ready.
func (e *Engine) HealthDetail(ctx context.Context) (HealthResponse, HealthResponse, error) {
	if e == nil {
		return HealthResponse{}, HealthResponse{}, errors.New("rsync engine unavailable")
	}
	if e.cfg.Mode == ModeMock {
		ok := HealthResponse{Status: "ok", Database: "ok", Temporal: "ok"}
		return ok, ok, nil
	}
	var health HealthResponse
	if err := e.do(ctx, http.MethodGet, "/health", nil, &health); err != nil {
		return HealthResponse{}, HealthResponse{}, err
	}
	var ready HealthResponse
	_ = e.do(ctx, http.MethodGet, "/health/ready", nil, &ready)
	return health, ready, nil
}

// StartWorkload allocates a non-prefix-overlapping Echo v1.2 workload ID.
// Echo v1.2 creates the workflow on the first POST /migrations/{id}/stages/precheck,
// so no outbound HTTP call is made here.
func (e *Engine) StartWorkload(_ context.Context, sourceVMID, targetVSIID string) (Workload, error) {
	if e == nil {
		return Workload{}, errors.New("rsync engine unavailable")
	}
	sourceVMID = strings.TrimSpace(sourceVMID)
	targetVSIID = strings.TrimSpace(targetVSIID)
	if sourceVMID == "" || targetVSIID == "" {
		return Workload{}, errors.New("source_vm_id and target_vsi_id are required")
	}
	id := NewWorkloadID(targetVSIID, sourceVMID)
	wl := Workload{
		ID: id, SourceVMID: sourceVMID, TargetVSIID: targetVSIID,
		LastStage: "", Status: StatusPending, Mode: e.cfg.Mode,
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		e.mock[id] = &mockState{
			wl:           wl,
			stageStates:  map[string]string{},
			stageFailure: map[string]string{},
			stageEvents:  map[string][]StageEvent{},
			events:       []string{"workload_created"},
		}
		e.mu.Unlock()
	}
	return wl, nil
}

// StartStage starts one Echo v1.2 stage.
func (e *Engine) StartStage(ctx context.Context, in StartStageInput) (StageResult, error) {
	if e == nil {
		return StageResult{}, errors.New("rsync engine unavailable")
	}
	in.Stage = strings.TrimSpace(in.Stage)
	in.WorkloadID = strings.TrimSpace(in.WorkloadID)
	if in.WorkloadID == "" || in.Stage == "" {
		return StageResult{}, errors.New("workload_id and stage are required")
	}
	if !KnownStage(in.Stage) {
		return StageResult{}, fmt.Errorf("unknown stage %q", in.Stage)
	}
	if e.cfg.Mode == ModeMock {
		return e.mockStartStage(in)
	}
	return e.liveStartStage(ctx, in)
}

func (e *Engine) mockStartStage(in StartStageInput) (StageResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, ok := e.mock[in.WorkloadID]
	if !ok {
		return StageResult{}, errors.New("workload not found")
	}
	destHost := strings.TrimSpace(in.Destination.IP)
	if destHost == "" {
		destHost = st.destHost
	}
	if destHost == "" {
		destHost = st.wl.TargetVSIID
	}
	st.destHost = destHost

	// Check destination lock before starting a stage.
	if lock, held := e.locks[destHost]; held {
		return StageResult{}, &APIError{
			StatusCode: http.StatusConflict,
			Message:    fmt.Sprintf("destination %s is locked by migration %s", destHost, lock.MigrationID),
		}
	}

	if in.FinalDelta && in.Stage == StageDeltaSync && !in.ApplicationStopped {
		return StageResult{}, fmt.Errorf("cannot start final delta-sync without application_stopped=true")
	}
	statusSnap := e.mockStatusLocked(st)
	// Allow re-running precheck when previous stage was empty or failed; also support
	// legacy CanStartStage behavior for tests that call StartStage in sequence.
	if err := CanStartStageFromStatus(statusSnap, in.Stage, st.wl.CutoverDone || (in.Stage == StagePostcheck && st.wl.LastStage == StageDeltaSync)); err != nil {
		// Allow idempotent precheck in mock if already passed? No — keep strict unless precheck was never passed.
		return StageResult{}, err
	}

	st.nextSeq++
	now := time.Now().UTC()
	if st.failNext == in.Stage {
		st.failNext = ""
		st.wl.Status = StatusFailed
		st.stageStates[in.Stage] = StatusFailed
		reason := "injected mock failure"
		if st.holdLockOnErr {
			st.holdLockOnErr = false
			reason = "injected mock failure. Destination lock: kept, remote rsync status unknown"
			e.locks[destHost] = LockRecord{
				MigrationID: in.WorkloadID,
				WorkflowID:  "wf-" + in.WorkloadID + "-" + in.Stage,
				DestHost:    destHost,
				AcquiredAt:  now.Format(time.RFC3339),
			}
		} else {
			reason = "injected mock failure. Destination lock: released automatically, no remote rsync process found"
		}
		st.stageFailure[in.Stage] = reason
		st.events = append(st.events, "stage_failed:"+in.Stage)
		st.stageEvents[in.Stage] = append(st.stageEvents[in.Stage], StageEvent{
			Sequence:     st.nextSeq,
			Stage:        in.Stage,
			OccurredAt:   now,
			Type:         "stage-failed",
			Status:       StatusFailed,
			PublicStatus: "FAILED",
			Message:      reason,
			Failure:      &StageFailure{What: in.Stage, Why: reason},
		})
		return StageResult{
			WorkloadID: in.WorkloadID, Stage: in.Stage, Status: StatusFailed,
			Message: reason, FailureReason: reason, FinalDelta: in.FinalDelta, Mode: ModeMock,
		}, nil
	}

	st.wl.LastStage = in.Stage
	st.wl.Status = StatusSucceeded
	st.stageStates[in.Stage] = "PASSED"
	delete(st.stageFailure, in.Stage)
	if in.FinalDelta && in.Stage == StageDeltaSync {
		st.wl.CutoverDone = true
	}
	st.events = append(st.events, "stage_ok:"+in.Stage)
	st.stageEvents[in.Stage] = append(st.stageEvents[in.Stage], StageEvent{
		Sequence:     st.nextSeq,
		Stage:        in.Stage,
		OccurredAt:   now,
		Type:         "stage-passed",
		Status:       "PASSED",
		PublicStatus: "PASSED",
		Message:      in.Stage + " passed",
		Outputs:      map[string]string{"percent": "100"},
	})
	return StageResult{
		WorkloadID: in.WorkloadID, Stage: in.Stage, Status: StatusSucceeded,
		FinalDelta: in.FinalDelta, Mode: ModeMock,
	}, nil
}

func (e *Engine) liveStartStage(ctx context.Context, in StartStageInput) (StageResult, error) {
	if e.cfg.BaseURL == "" {
		return StageResult{}, errors.New("ECHO_BASE_URL required for live mode")
	}
	recovery := true
	if in.RecoveryEnabled != nil {
		recovery = *in.RecoveryEnabled
	}
	opts := in.SyncOptions
	if opts == nil {
		opts = &SyncOptions{Direction: DirectionPull}
	} else {
		copied := *opts
		if strings.TrimSpace(copied.Direction) == "" {
			copied.Direction = DirectionPull
		}
		if !copied.WholeServer {
			copied.ExtraMounts = nil
		}
		copied.Exclude = TrimmedPaths(copied.Exclude)
		copied.ExtraMounts = TrimmedPaths(copied.ExtraMounts)
		opts = &copied
	}
	body := StartRequest{
		WorkloadID:      in.WorkloadID,
		Source:          in.Source,
		Destination:     in.Destination,
		RecoveryEnabled: recovery,
		SyncOptions:     opts,
	}
	var out StartResponse
	path := "/migrations/" + pathEscape(in.WorkloadID) + "/stages/" + pathEscape(in.Stage)
	if err := e.do(ctx, http.MethodPost, path, body, &out); err != nil {
		return StageResult{}, err
	}
	status := NormalizeStatus(out.Status)
	if status == StatusUnknown {
		status = StatusRunning
	}
	wlID := strings.TrimSpace(out.WorkloadID)
	if wlID == "" {
		wlID = in.WorkloadID
	}
	return StageResult{
		WorkloadID: wlID,
		Stage:      in.Stage,
		Status:     status,
		Warnings:   out.Warnings,
		TaskID:     out.TaskID,
		WorkflowID: out.WorkflowID,
		RunID:      out.RunID,
		FinalDelta: in.FinalDelta,
		Mode:       ModeLive,
	}, nil
}

func (e *Engine) mockStatusLocked(st *mockState) StatusResponse {
	stages := make([]StageStatus, 0, len(StageOrder))
	passed := 0
	failureReason := ""
	for _, s := range StageOrder {
		state := st.stageStates[s]
		if state == "" {
			state = StatusPending
		}
		pct := 0
		if isStagePassed(state) {
			passed++
			pct = 100
		}
		fr := st.stageFailure[s]
		if fr != "" && failureReason == "" {
			failureReason = fr
		}
		stages = append(stages, StageStatus{
			Name:          s,
			Stage:         s,
			Status:        state,
			Progress:      &Progress{Percent: pct, CompletedSteps: pct / 100, TotalSteps: 1},
			FailureReason: fr,
		})
	}
	overall := st.wl.Status
	if passed == len(StageOrder) && overall == StatusSucceeded {
		overall = "COMPLETED"
	}
	return StatusResponse{
		OverallStatus: overall,
		CurrentStage:  st.wl.LastStage,
		Progress:      &Progress{Percent: (passed * 100) / len(StageOrder), CompletedSteps: passed, TotalSteps: len(StageOrder)},
		Stages:        stages,
		WorkloadID:    st.wl.ID,
		MigrationID:   st.wl.ID,
		FailureReason: failureReason,
	}
}

// Status polls GET /migrations/{id}/status and returns normalized PollResult.
func (e *Engine) Status(ctx context.Context, workloadID string) (PollResult, error) {
	if e == nil {
		return PollResult{}, errors.New("rsync engine unavailable")
	}
	workloadID = strings.TrimSpace(workloadID)
	if workloadID == "" {
		return PollResult{}, errors.New("workload_id required")
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		defer e.mu.Unlock()
		st, ok := e.mock[workloadID]
		if !ok {
			return PollResult{}, errors.New("workload not found")
		}
		raw := e.mockStatusLocked(st)
		mon := "HEALTHY"
		if st.wl.Status == StatusFailed || st.wl.Status == StatusUnknown {
			mon = "DEGRADED"
		}
		return PollResult{
			WorkloadID:       workloadID,
			Stage:            st.wl.LastStage,
			Status:           st.wl.Status,
			MonitoringStatus: mon,
			ProgressPercent:  raw.Progress.PercentOrZero(),
			FailureReason:    raw.FailureReason,
			Mode:             ModeMock,
			RawStatus:        &raw,
		}, nil
	}
	var raw StatusResponse
	if err := e.do(ctx, http.MethodGet, "/migrations/"+pathEscape(workloadID)+"/status", nil, &raw); err != nil {
		return PollResult{
			WorkloadID: workloadID, Status: StatusUnknown, MonitoringStatus: "DEGRADED",
			Mode: ModeLive, Message: err.Error(),
		}, nil
	}
	if raw.WorkloadID == "" {
		raw.WorkloadID = workloadID
	}
	status := NormalizeStatus(raw.OverallStatus)
	failureReason := strings.TrimSpace(raw.FailureReason)
	if failureReason == "" {
		for _, s := range raw.Stages {
			if strings.TrimSpace(s.FailureReason) != "" {
				failureReason = strings.TrimSpace(s.FailureReason)
				break
			}
		}
	}
	mon := "HEALTHY"
	if status == StatusFailed || status == StatusUnknown || status == StatusRecoveryRequired {
		mon = "DEGRADED"
	}
	return PollResult{
		WorkloadID:       workloadID,
		Stage:            raw.CurrentStage,
		Status:           status,
		MonitoringStatus: mon,
		ProgressPercent:  raw.Progress.PercentOrZero(),
		FailureReason:    failureReason,
		Mode:             ModeLive,
		RawStatus:        &raw,
	}, nil
}

// StageReport calls GET /migrations/{id}/stages/{stage}.
func (e *Engine) StageReport(ctx context.Context, workloadID, stage string) (json.RawMessage, error) {
	if e == nil {
		return nil, errors.New("rsync engine unavailable")
	}
	workloadID = strings.TrimSpace(workloadID)
	stage = strings.TrimSpace(stage)
	if workloadID == "" || !KnownStage(stage) {
		return nil, errors.New("valid workload_id and stage are required")
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		defer e.mu.Unlock()
		st, ok := e.mock[workloadID]
		if !ok {
			return nil, errors.New("workload not found")
		}
		state := st.stageStates[stage]
		if state == "" {
			state = StatusPending
		}
		b, _ := json.Marshal(map[string]any{
			"workload_id":    workloadID,
			"stage":          stage,
			"status":         state,
			"failure_reason": st.stageFailure[stage],
			"mode":           ModeMock,
		})
		return b, nil
	}
	var out json.RawMessage
	if err := e.do(ctx, http.MethodGet, "/migrations/"+pathEscape(workloadID)+"/stages/"+pathEscape(stage), nil, &out); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		out = json.RawMessage("{}")
	}
	return out, nil
}

// StageEvents calls GET /migrations/{id}/stages/{stage}/events?since=&limit=.
func (e *Engine) StageEvents(ctx context.Context, workloadID, stage string, since int64, limit int) (StageEventsResponse, error) {
	if e == nil {
		return StageEventsResponse{}, errors.New("rsync engine unavailable")
	}
	workloadID = strings.TrimSpace(workloadID)
	stage = strings.TrimSpace(stage)
	if workloadID == "" || !KnownStage(stage) {
		return StageEventsResponse{}, errors.New("valid workload_id and stage are required")
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		defer e.mu.Unlock()
		st, ok := e.mock[workloadID]
		if !ok {
			return StageEventsResponse{}, errors.New("workload not found")
		}
		all := st.stageEvents[stage]
		filtered := make([]StageEvent, 0, len(all))
		for _, ev := range all {
			if ev.Sequence > since {
				filtered = append(filtered, ev)
			}
		}
		truncated := false
		if limit > 0 && len(filtered) > limit {
			filtered = filtered[:limit]
			truncated = true
		}
		nextSince := since
		if len(filtered) > 0 {
			nextSince = filtered[len(filtered)-1].Sequence
		}
		return StageEventsResponse{
			WorkloadID: workloadID, Stage: stage, Since: since,
			Events: filtered, Truncated: truncated, NextSince: nextSince,
		}, nil
	}
	path := "/migrations/" + pathEscape(workloadID) + "/stages/" + pathEscape(stage) + "/events?since=" + strconv.FormatInt(since, 10)
	if limit > 0 {
		path += "&limit=" + strconv.Itoa(limit)
	}
	var out StageEventsResponse
	err := e.do(ctx, http.MethodGet, path, nil, &out)
	if out.Events == nil {
		out.Events = []StageEvent{}
	}
	return out, err
}

// Events returns recent event labels (backwards-compatible helper).
func (e *Engine) Events(ctx context.Context, workloadID string) ([]string, error) {
	if e == nil {
		return nil, errors.New("rsync engine unavailable")
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		defer e.mu.Unlock()
		st, ok := e.mock[workloadID]
		if !ok {
			return nil, errors.New("workload not found")
		}
		return append([]string{}, st.events...), nil
	}
	poll, err := e.Status(ctx, workloadID)
	if err != nil {
		return nil, err
	}
	stage := poll.Stage
	if !KnownStage(stage) {
		stage = StagePrecheck
	}
	ev, err := e.StageEvents(ctx, workloadID, stage, 0, 50)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ev.Events))
	for _, item := range ev.Events {
		label := item.Type
		if item.Message != "" {
			label += ":" + item.Message
		}
		out = append(out, label)
	}
	return out, nil
}

// Locks calls GET /locks to inspect currently held destination locks.
func (e *Engine) Locks(ctx context.Context) ([]LockRecord, error) {
	if e == nil {
		return nil, errors.New("rsync engine unavailable")
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		defer e.mu.Unlock()
		out := make([]LockRecord, 0, len(e.locks))
		for _, rec := range e.locks {
			out = append(out, rec)
		}
		return out, nil
	}
	var out locksResponse
	if err := e.do(ctx, http.MethodGet, "/locks", nil, &out); err != nil {
		return nil, err
	}
	if out.Locks == nil {
		return []LockRecord{}, nil
	}
	return out.Locks, nil
}

// ReleaseLock calls POST /migrations/{id}/release-lock.
// confirm must be exact RemoteWritersStopped ("remote-writers-stopped").
func (e *Engine) ReleaseLock(ctx context.Context, workloadID, destHost, confirm string) (ReleaseLockResponse, error) {
	if e == nil {
		return ReleaseLockResponse{}, errors.New("rsync engine unavailable")
	}
	workloadID = strings.TrimSpace(workloadID)
	destHost = strings.TrimSpace(destHost)
	if workloadID == "" || destHost == "" {
		return ReleaseLockResponse{}, errors.New("workload_id and dest_host are required")
	}
	if strings.TrimSpace(confirm) != RemoteWritersStopped {
		return ReleaseLockResponse{}, fmt.Errorf("confirm must be %q", RemoteWritersStopped)
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		defer e.mu.Unlock()
		lock, held := e.locks[destHost]
		if !held {
			return ReleaseLockResponse{Released: false, DestHost: destHost, Note: "no lock held"}, nil
		}
		if lock.MigrationID != workloadID {
			return ReleaseLockResponse{}, &APIError{
				StatusCode: http.StatusConflict,
				Message:    fmt.Sprintf("lock on %s is held by %s, not %s", destHost, lock.MigrationID, workloadID),
			}
		}
		delete(e.locks, destHost)
		return ReleaseLockResponse{
			Released: true, DestHost: destHost, WasHeldBy: lock.MigrationID, Note: "lock released",
		}, nil
	}
	var out ReleaseLockResponse
	body := map[string]string{"dest_host": destHost, "confirm": confirm}
	err := e.do(ctx, http.MethodPost, "/migrations/"+pathEscape(workloadID)+"/release-lock", body, &out)
	return out, err
}

// WorkloadAction executes pause/continue/cancel/recover (simple form).
func (e *Engine) WorkloadAction(ctx context.Context, workloadID, action string) error {
	_, err := e.WorkloadActionWithOpts(ctx, ActionInput{WorkloadID: workloadID, Action: action})
	return err
}

// WorkloadActionWithOpts executes Echo v1.2 pause, continue, cancel, or recover.
func (e *Engine) WorkloadActionWithOpts(ctx context.Context, in ActionInput) (ActionResponse, error) {
	if e == nil {
		return ActionResponse{}, errors.New("rsync engine unavailable")
	}
	action := strings.ToLower(strings.TrimSpace(in.Action))
	workloadID := strings.TrimSpace(in.WorkloadID)
	if workloadID == "" {
		return ActionResponse{}, errors.New("workload_id is required")
	}
	switch action {
	case "pause", "continue", "cancel":
	case "recover":
		if strings.TrimSpace(in.Stage) == "" {
			return ActionResponse{}, errors.New("recover requires stage")
		}
		switch strings.TrimSpace(in.Operation) {
		case "resume", "retry", "restart", "abort":
		default:
			return ActionResponse{}, errors.New("recover operation must be resume, retry, restart, or abort")
		}
	default:
		return ActionResponse{}, fmt.Errorf("unsupported rsync action %q", action)
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		defer e.mu.Unlock()
		st, ok := e.mock[workloadID]
		if !ok {
			return ActionResponse{}, errors.New("workload not found")
		}
		st.events = append(st.events, "action:"+action)
		switch action {
		case "pause":
			st.wl.Status = StatusPaused
		case "continue":
			if st.wl.Status == StatusPaused {
				st.wl.Status = StatusRunning
			}
		case "cancel":
			st.wl.Status = StatusCancelled
		case "recover":
			st.wl.Status = StatusRunning
		}
		return ActionResponse{Status: st.wl.Status, WorkloadID: workloadID, Message: "ok"}, nil
	}
	var out ActionResponse
	var err error
	switch action {
	case "pause":
		body := map[string]string{}
		if strings.TrimSpace(in.Reason) != "" {
			body["reason"] = strings.TrimSpace(in.Reason)
		}
		err = e.do(ctx, http.MethodPost, "/migrations/"+pathEscape(workloadID)+"/pause", body, &out)
	case "continue":
		err = e.do(ctx, http.MethodPost, "/migrations/"+pathEscape(workloadID)+"/continue", map[string]any{}, &out)
	case "cancel":
		err = e.do(ctx, http.MethodPost, "/migrations/"+pathEscape(workloadID)+"/cancel", map[string]any{}, &out)
	case "recover":
		body := map[string]any{
			"operation":       strings.TrimSpace(in.Operation),
			"confirm_stopped": in.ConfirmStopped,
		}
		err = e.do(ctx, http.MethodPost, "/migrations/"+pathEscape(workloadID)+"/stages/"+pathEscape(in.Stage)+"/recover", body, &out)
	}
	return out, err
}

func (e *Engine) do(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, e.cfg.BaseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if e.cfg.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+e.cfg.BearerToken)
	}
	resp, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("echo request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		msg := strings.TrimSpace(string(raw))
		var envelope struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &envelope) == nil && envelope.Error != "" {
			msg = envelope.Error
		}
		if msg == "" {
			msg = fmt.Sprintf("echo api returned HTTP %d", resp.StatusCode)
		}
		return &APIError{StatusCode: resp.StatusCode, Message: msg}
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if rawOut, ok := out.(*json.RawMessage); ok {
		*rawOut = append(json.RawMessage(nil), raw...)
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode echo response: %w", err)
	}
	return nil
}

func pathEscape(value string) string {
	return strings.ReplaceAll(url.PathEscape(strings.TrimSpace(value)), "+", "%20")
}

var workloadSequence atomic.Uint64

func sanitizeIDPart(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 20 {
		out = strings.Trim(out[:20], "-")
	}
	if out == "" {
		return "x"
	}
	return out
}

// NewWorkloadID builds a non-prefix-overlapping Echo v1.2 workload ID.
func NewWorkloadID(scopeID, sourceID string) string {
	seq := workloadSequence.Add(1)
	return fmt.Sprintf("WL-%s-%s-%d-%08x", sanitizeIDPart(scopeID), sanitizeIDPart(sourceID), time.Now().UnixNano(), seq)
}

// NewRequestID returns a unique request id for artifacts.
func NewRequestID() string { return uuid.NewString() }
