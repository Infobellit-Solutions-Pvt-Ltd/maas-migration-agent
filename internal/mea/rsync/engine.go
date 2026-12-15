package rsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	ModeMock = "mock"
	ModeLive = "live"
)

// Config controls mock/live Echo access.
type Config struct {
	Mode       string // mock | live | empty=auto
	BaseURL    string
	BearerToken string
	HTTPClient *http.Client
	Timeout    time.Duration
}

// Workload is one per-VM Echo workload (no secrets).
type Workload struct {
	ID           string `json:"id"`
	SourceVMID   string `json:"source_vm_id"`
	TargetVSIID  string `json:"target_vsi_id"`
	LastStage    string `json:"last_stage"`
	Status       string `json:"status"`
	CutoverDone  bool   `json:"cutover_done"`
	Mode         string `json:"mode"`
}

// StartStageInput starts one Echo stage.
type StartStageInput struct {
	WorkloadID         string
	Stage              string
	ApplicationStopped bool
	FinalDelta         bool
	SourceVMID         string
	TargetVSIID        string
}

// StageResult is returned after start/poll (no secrets).
type StageResult struct {
	WorkloadID string `json:"workload_id"`
	Stage      string `json:"stage"`
	Status     string `json:"status"`
	Message    string `json:"message,omitempty"`
	FinalDelta bool   `json:"final_delta,omitempty"`
	Mode       string `json:"mode"`
}

// PollResult is status + monitoring health.
type PollResult struct {
	WorkloadID       string `json:"workload_id"`
	Stage            string `json:"stage"`
	Status           string `json:"status"`
	MonitoringStatus string `json:"monitoring_status"`
	Message          string `json:"message,omitempty"`
	Mode             string `json:"mode"`
}

type mockState struct {
	wl      Workload
	failNext string // stage name to fail on next start
	events  []string
}

// Engine runs mock or live Echo stage operations.
type Engine struct {
	cfg   Config
	mu    sync.Mutex
	mock  map[string]*mockState
}

// NewEngine resolves mode (mock when no Echo URL unless forced live).
func NewEngine(cfg Config) *Engine {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30 * time.Second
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
	return &Engine{cfg: cfg, mock: map[string]*mockState{}}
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

// Health checks Echo availability.
func (e *Engine) Health(ctx context.Context) error {
	if e == nil {
		return errors.New("rsync engine unavailable")
	}
	if e.cfg.Mode == ModeMock {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.cfg.BaseURL+"/health", nil)
	if err != nil {
		return err
	}
	e.auth(req)
	res, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("echo health status %d", res.StatusCode)
	}
	return nil
}

// StartWorkload creates a per-VM Echo workload.
func (e *Engine) StartWorkload(ctx context.Context, sourceVMID, targetVSIID string) (Workload, error) {
	if e == nil {
		return Workload{}, errors.New("rsync engine unavailable")
	}
	sourceVMID = strings.TrimSpace(sourceVMID)
	targetVSIID = strings.TrimSpace(targetVSIID)
	if sourceVMID == "" || targetVSIID == "" {
		return Workload{}, errors.New("source_vm_id and target_vsi_id are required")
	}
	if e.cfg.Mode == ModeMock {
		id := "wl-mock-" + shortHash(sourceVMID+"|"+targetVSIID)
		wl := Workload{
			ID: id, SourceVMID: sourceVMID, TargetVSIID: targetVSIID,
			LastStage: "", Status: StatusPending, Mode: ModeMock,
		}
		e.mu.Lock()
		e.mock[id] = &mockState{wl: wl, events: []string{"workload_created"}}
		e.mu.Unlock()
		return wl, nil
	}
	body, _ := json.Marshal(map[string]string{
		"source_vm_id": sourceVMID, "target_vsi_id": targetVSIID,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.cfg.BaseURL+"/workloads", strings.NewReader(string(body)))
	if err != nil {
		return Workload{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	e.auth(req)
	res, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return Workload{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return Workload{}, fmt.Errorf("echo start workload status %d", res.StatusCode)
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.ID == "" {
		return Workload{}, errors.New("echo workload id missing")
	}
	return Workload{
		ID: out.ID, SourceVMID: sourceVMID, TargetVSIID: targetVSIID,
		Status: StatusPending, Mode: ModeLive,
	}, nil
}

// StartStage starts one Echo stage (honors CanStartStage).
func (e *Engine) StartStage(ctx context.Context, in StartStageInput) (StageResult, error) {
	if e == nil {
		return StageResult{}, errors.New("rsync engine unavailable")
	}
	in.Stage = strings.TrimSpace(in.Stage)
	in.WorkloadID = strings.TrimSpace(in.WorkloadID)
	if in.WorkloadID == "" || in.Stage == "" {
		return StageResult{}, errors.New("workload_id and stage are required")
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
	if !CanStartStage(st.wl.LastStage, in.Stage, StartOpts{
		ApplicationStopped: in.ApplicationStopped, FinalDelta: in.FinalDelta,
	}) {
		return StageResult{}, fmt.Errorf("cannot start stage %s from %s", in.Stage, st.wl.LastStage)
	}
	if st.failNext == in.Stage {
		st.failNext = ""
		st.wl.Status = StatusFailed
		st.events = append(st.events, "stage_failed:"+in.Stage)
		return StageResult{
			WorkloadID: in.WorkloadID, Stage: in.Stage, Status: StatusFailed,
			Message: "injected mock failure", FinalDelta: in.FinalDelta, Mode: ModeMock,
		}, nil
	}
	st.wl.LastStage = in.Stage
	st.wl.Status = StatusSucceeded
	if in.FinalDelta && in.Stage == StageDeltaSync {
		st.wl.CutoverDone = true
	}
	st.events = append(st.events, "stage_ok:"+in.Stage)
	return StageResult{
		WorkloadID: in.WorkloadID, Stage: in.Stage, Status: StatusSucceeded,
		FinalDelta: in.FinalDelta, Mode: ModeMock,
	}, nil
}

func (e *Engine) liveStartStage(ctx context.Context, in StartStageInput) (StageResult, error) {
	if e.cfg.BaseURL == "" {
		return StageResult{}, errors.New("ECHO_BASE_URL required for live mode")
	}
	payload, _ := json.Marshal(map[string]any{
		"stage": in.Stage, "application_stopped": in.ApplicationStopped, "final_delta": in.FinalDelta,
	})
	url := fmt.Sprintf("%s/workloads/%s/stages", e.cfg.BaseURL, in.WorkloadID)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(payload)))
	if err != nil {
		return StageResult{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	e.auth(req)
	res, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return StageResult{}, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return StageResult{}, fmt.Errorf("echo start stage status %d", res.StatusCode)
	}
	var out struct {
		Stage  string `json:"stage"`
		Status string `json:"status"`
	}
	_ = json.Unmarshal(raw, &out)
	if out.Status == "" {
		out.Status = StatusRunning
	}
	if out.Stage == "" {
		out.Stage = in.Stage
	}
	return StageResult{
		WorkloadID: in.WorkloadID, Stage: out.Stage, Status: strings.ToUpper(out.Status),
		FinalDelta: in.FinalDelta, Mode: ModeLive,
	}, nil
}

// Status polls workload status.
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
		mon := "HEALTHY"
		if st.wl.Status == StatusFailed || st.wl.Status == StatusUnknown {
			mon = "DEGRADED"
		}
		return PollResult{
			WorkloadID: workloadID, Stage: st.wl.LastStage, Status: st.wl.Status,
			MonitoringStatus: mon, Mode: ModeMock,
		}, nil
	}
	url := fmt.Sprintf("%s/workloads/%s", e.cfg.BaseURL, workloadID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return PollResult{}, err
	}
	e.auth(req)
	res, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return PollResult{WorkloadID: workloadID, Status: StatusUnknown, MonitoringStatus: "DEGRADED", Mode: ModeLive, Message: err.Error()}, nil
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return PollResult{WorkloadID: workloadID, Status: StatusUnknown, MonitoringStatus: "DEGRADED", Mode: ModeLive}, nil
	}
	var out struct {
		Stage  string `json:"stage"`
		Status string `json:"status"`
	}
	_ = json.Unmarshal(raw, &out)
	status := strings.ToUpper(strings.TrimSpace(out.Status))
	if status == "" {
		status = StatusUnknown
	}
	mon := "HEALTHY"
	if status == StatusFailed || status == StatusUnknown {
		mon = "DEGRADED"
	}
	return PollResult{
		WorkloadID: workloadID, Stage: out.Stage, Status: status,
		MonitoringStatus: mon, Mode: ModeLive,
	}, nil
}

// Events returns recent event labels (mock) or live event list.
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
		out := append([]string{}, st.events...)
		return out, nil
	}
	url := fmt.Sprintf("%s/workloads/%s/events", e.cfg.BaseURL, workloadID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	e.auth(req)
	res, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	var out struct {
		Events []string `json:"events"`
	}
	_ = json.Unmarshal(raw, &out)
	return out.Events, nil
}

// WorkloadAction pause/continue/cancel/recover (mock records event).
func (e *Engine) WorkloadAction(ctx context.Context, workloadID, action string) error {
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case "pause", "continue", "cancel", "recover":
	default:
		return fmt.Errorf("unsupported rsync action %q", action)
	}
	if e.cfg.Mode == ModeMock {
		e.mu.Lock()
		defer e.mu.Unlock()
		st, ok := e.mock[workloadID]
		if !ok {
			return errors.New("workload not found")
		}
		st.events = append(st.events, "action:"+action)
		if action == "cancel" {
			st.wl.Status = StatusFailed
		}
		return nil
	}
	url := fmt.Sprintf("%s/workloads/%s/actions/%s", e.cfg.BaseURL, workloadID, action)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, nil)
	if err != nil {
		return err
	}
	e.auth(req)
	res, err := e.cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("echo action status %d", res.StatusCode)
	}
	return nil
}

// NewRequestID returns a unique request id for artifacts.
func NewRequestID() string { return uuid.NewString() }

func (e *Engine) auth(req *http.Request) {
	if e.cfg.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+e.cfg.BearerToken)
	}
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}
