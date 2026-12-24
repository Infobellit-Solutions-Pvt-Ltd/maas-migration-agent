package orchestrator

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/gateway"
	"github.com/Infobellit-Solutions-Pvt-Ltd/maas-migration-agent/internal/orchestrator/observability"
)

const maxRequestBytes = 64 << 10

type actorKey struct{}

// Handler serves the Orchestrator JSON API on loopback hosts.
func Handler(o *Orchestrator) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", o.handleHealthz)
	mux.HandleFunc("POST /v1/auth/token", o.handleMint)
	mux.HandleFunc("POST /v1/projects", o.handleCreate)
	mux.HandleFunc("GET /v1/projects/{id}", o.handleGetProject)
	mux.HandleFunc("GET /v1/projects/{id}/vms", o.handleVMs)
	mux.HandleFunc("POST /v1/projects/{id}/vms/select", o.handleSelectVMs)
	mux.HandleFunc("POST /v1/projects/{id}/vms/{vm}/starwind/precheck", o.handleStarWindPrecheck)
	mux.HandleFunc("GET /v1/projects/{id}/vms/{vm}/recovery-outcome", o.handleRecoveryOutcome)
	mux.HandleFunc("POST /v1/projects/{id}/vms/{vm}/rsync/prepare", o.handleRsyncPrepare)
	mux.HandleFunc("POST /v1/projects/{id}/vms/{vm}/rsync/poll", o.handleRsyncPoll)
	mux.HandleFunc("POST /v1/projects/{id}/vms/{vm}/rsync/connectivity", o.handleRsyncConnectivity)
	mux.HandleFunc("GET /v1/projects/{id}/vms/{vm}/rsync/stages/{stage}/report", o.handleRsyncStageReport)
	mux.HandleFunc("GET /v1/projects/{id}/vms/{vm}/rsync/stages/{stage}/events", o.handleRsyncStageEvents)
	mux.HandleFunc("GET /v1/projects/{id}/rsync/locks", o.handleRsyncLocks)
	mux.HandleFunc("POST /v1/projects/{id}/vms/{vm}/rsync/release-lock/prepare", o.handleRsyncReleaseLockPrepare)
	mux.HandleFunc("POST /v1/projects/{id}/vms/{vm}/readiness", o.handleVMReadiness)
	mux.HandleFunc("GET /v1/projects/{id}/stages", o.handleStages)
	mux.HandleFunc("POST /v1/projects/{id}/stages/{stage}/start", o.handleStart)
	mux.HandleFunc("POST /v1/projects/{id}/stages/{stage}/retry", o.handleRetry)
	mux.HandleFunc("POST /v1/projects/{id}/stages/{stage}/approve", o.handleApprove)
	mux.HandleFunc("POST /v1/projects/{id}/resume", o.handleResume)
	mux.HandleFunc("GET /v1/projects/{id}/handoffs", o.handleHandoffs)
	mux.HandleFunc("GET /v1/projects/{id}/history", o.handleHistory)
	mux.HandleFunc("GET /v1/projects/{id}/artifacts", o.handleArtifacts)
	mux.HandleFunc("GET /v1/projects/{id}/stages/{stage}/validation", o.handleStageValidation)
	mux.HandleFunc("GET /v1/projects/{id}/stages/{stage}/executions", o.handleExecutions)
	mux.HandleFunc("POST /v1/projects/{id}/reports", o.handleCreateReport)
	mux.HandleFunc("GET /v1/projects/{id}/reports/{report_id}", o.handleGetReport)
	mux.HandleFunc("GET /v1/projects/{id}/escalations", o.handleEscalations)
	mux.HandleFunc("POST /v1/projects/{id}/escalations/{esc_id}/decision", o.handleEscalationDecision)
	mux.HandleFunc("POST /v1/projects/{id}/actions/{action}/approve", o.handleActionApprove)
	mux.HandleFunc("POST /v1/projects/{id}/actions/{action}/execute", o.handleActionExecute)
	mux.HandleFunc("POST /v1/projects/{id}/terraform/plan", o.handlePrepareTerraformPlan)
	mux.HandleFunc("PUT /v1/projects/{id}/concurrency", o.handleSetConcurrency)
	mux.HandleFunc("POST /v1/projects/{id}/wave-plan", o.handleCreateWavePlan)
	mux.HandleFunc("GET /v1/projects/{id}/wave-plan", o.handleGetWavePlan)
	mux.HandleFunc("POST /v1/projects/{id}/wave-plan/approve", o.handleApproveWavePlan)
	mux.HandleFunc("POST /v1/projects/{id}/wave-plan/revisions", o.handleReviseWavePlan)
	mux.HandleFunc("GET /v1/projects/{id}/waves", o.handleListWaves)
	mux.HandleFunc("GET /v1/projects/{id}/waves/{wave_id}", o.handleGetWave)
	mux.HandleFunc("POST /v1/projects/{id}/waves/{wave_id}/start", o.handleStartWave)
	mux.HandleFunc("POST /v1/projects/{id}/waves/{wave_id}/pause", o.handlePauseWave)
	mux.HandleFunc("POST /v1/projects/{id}/waves/{wave_id}/stop", o.handleStopWave)
	mux.HandleFunc("POST /v1/projects/{id}/waves/{wave_id}/resume", o.handleResumeWave)
	mux.HandleFunc("GET /v1/projects/{id}/dashboards/waves", o.handleWaveDashboard)
	mux.HandleFunc("GET /v1/projects/{id}/dashboards/vms", o.handleVMDashboard)
	mux.HandleFunc("GET /v1/projects/{id}/exceptions", o.handleListExceptions)
	mux.HandleFunc("POST /v1/projects/{id}/exceptions", o.handleRecordException)
	mux.HandleFunc("POST /v1/projects/{id}/exceptions/{exception_id}/route", o.handleRouteException)
	h := withConsoleCORS(localOnly(o.withAuth(mux)))
	if o != nil && o.obs != nil {
		h = o.obs.Middleware(h)
	}
	return withRequestID(h)
}

func (o *Orchestrator) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := o.PingDB(r.Context()); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (o *Orchestrator) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions || r.URL.Path == "/v1/auth/token" || r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		actor, err := o.ParseBearer(r.Header.Get("Authorization"))
		if err != nil {
			writeError(w, requestID(r), err)
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, actor)))
	})
}

func (o *Orchestrator) handleMint(w http.ResponseWriter, r *http.Request) {
	var req TokenRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.MintLocalToken(req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleCreate(w http.ResponseWriter, r *http.Request) {
	var req CreateProjectRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.CreateProject(r.Context(), actorFrom(r), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (o *Orchestrator) handleGetProject(w http.ResponseWriter, r *http.Request) {
	view, err := o.GetProject(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleVMs(w http.ResponseWriter, r *http.Request) {
	vms, err := o.ListVMs(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"vms": vms})
}

func (o *Orchestrator) handleStages(w http.ResponseWriter, r *http.Request) {
	stages, err := o.ListStages(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stages": stages})
}

func (o *Orchestrator) handleStart(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxRequestBytes))
	}
	result, err := o.StartStage(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("stage"), requestID(r))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (o *Orchestrator) handleRetry(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxRequestBytes))
	}
	result, err := o.RetryStage(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("stage"), requestID(r))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (o *Orchestrator) handleResume(w http.ResponseWriter, r *http.Request) {
	var req ResumeRequest
	if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	plan, err := o.Resume(r.Context(), actorFrom(r), r.PathValue("id"), req.Apply)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, plan)
}

func (o *Orchestrator) handleApprove(w http.ResponseWriter, r *http.Request) {
	var req ApproveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	result, err := o.Approve(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("stage"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (o *Orchestrator) handleHandoffs(w http.ResponseWriter, r *http.Request) {
	rows, err := o.ListHandoffs(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"handoffs": rows})
}

func (o *Orchestrator) handleHistory(w http.ResponseWriter, r *http.Request) {
	view, err := o.History(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleArtifacts(w http.ResponseWriter, r *http.Request) {
	rows, err := o.ListProjectArtifacts(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": rows})
}

func (o *Orchestrator) handleStageValidation(w http.ResponseWriter, r *http.Request) {
	view, err := o.LatestStageValidation(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("stage"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleCreateReport(w http.ResponseWriter, r *http.Request) {
	view, err := o.CreateReport(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (o *Orchestrator) handleGetReport(w http.ResponseWriter, r *http.Request) {
	view, err := o.GetReport(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("report_id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleExecutions(w http.ResponseWriter, r *http.Request) {
	rows, err := o.ListExecutions(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("stage"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"executions": rows})
}

func (o *Orchestrator) handleEscalations(w http.ResponseWriter, r *http.Request) {
	rows, err := o.ListEscalations(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"escalations": rows})
}

func (o *Orchestrator) handleEscalationDecision(w http.ResponseWriter, r *http.Request) {
	var req EscalationDecisionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.DecideEscalation(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("esc_id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleRsyncPrepare(w http.ResponseWriter, r *http.Request) {
	var req RsyncStageRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	if req.SourceVMID == "" {
		req.SourceVMID = r.PathValue("vm")
	}
	view, err := o.PrepareRsyncStageRequest(r.Context(), actorFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleRsyncPoll(w http.ResponseWriter, r *http.Request) {
	view, err := o.PollVMRsync(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("vm"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleRsyncConnectivity(w http.ResponseWriter, r *http.Request) {
	var req RsyncConnectivityRequest
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, requestID(r), errValidation("request body must be strict JSON"))
			return
		}
	}
	view, err := o.CheckVMRsyncConnectivity(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("vm"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleRsyncStageReport(w http.ResponseWriter, r *http.Request) {
	view, err := o.GetVMRsyncStageReport(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("vm"), r.PathValue("stage"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleRsyncStageEvents(w http.ResponseWriter, r *http.Request) {
	var since int64
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		v, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			writeError(w, requestID(r), errValidation("since must be an integer sequence number"))
			return
		}
		since = v
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 {
			writeError(w, requestID(r), errValidation("limit must be a positive integer"))
			return
		}
		limit = v
	}
	view, err := o.GetVMRsyncStageEvents(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("vm"), r.PathValue("stage"), since, limit)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleRsyncLocks(w http.ResponseWriter, r *http.Request) {
	locks, err := o.ListRsyncLocks(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"locks": locks})
}

func (o *Orchestrator) handleRsyncReleaseLockPrepare(w http.ResponseWriter, r *http.Request) {
	var req RsyncReleaseLockRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.PrepareRsyncReleaseLock(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("vm"), req.Confirm)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleSelectVMs(w http.ResponseWriter, r *http.Request) {
	var req SelectVMsRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.SelectVMs(r.Context(), actorFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleStarWindPrecheck(w http.ResponseWriter, r *http.Request) {
	view, err := o.RunStarWindPrecheck(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("vm"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleRecoveryOutcome(w http.ResponseWriter, r *http.Request) {
	view, err := o.GetVMRecoveryOutcome(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("vm"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleVMReadiness(w http.ResponseWriter, r *http.Request) {
	view, err := o.RunVMReadiness(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("vm"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleActionApprove(w http.ResponseWriter, r *http.Request) {
	var req ActionApproveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.ApproveAction(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("action"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleActionExecute(w http.ResponseWriter, r *http.Request) {
	var req ActionApproveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	action := r.PathValue("action")
	switch action {
	case "terraform_apply":
		view, err := o.ExecuteTerraformApply(r.Context(), actorFrom(r), r.PathValue("id"), req)
		if err != nil {
			writeError(w, requestID(r), err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case gateway.ActionTerraformApplyLandingZone:
		view, err := o.ExecuteTerraformLandingZone(r.Context(), actorFrom(r), r.PathValue("id"), req)
		if err != nil {
			writeError(w, requestID(r), err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case gateway.ActionTerraformApplyWaveVSIs:
		view, err := o.ExecuteTerraformWaveVSIs(r.Context(), actorFrom(r), r.PathValue("id"), req)
		if err != nil {
			writeError(w, requestID(r), err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case gateway.ActionRsyncInitialSync, gateway.ActionRsyncDeltaSync, gateway.ActionRsyncFinalDelta:
		view, err := o.ExecuteRsyncStage(r.Context(), actorFrom(r), r.PathValue("id"), action, req)
		if err != nil {
			writeError(w, requestID(r), err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case gateway.ActionRsyncReleaseLock:
		view, err := o.ExecuteRsyncReleaseLock(r.Context(), actorFrom(r), r.PathValue("id"), req)
		if err != nil {
			writeError(w, requestID(r), err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case gateway.ActionStarWindMigrate:
		view, err := o.ExecuteStarWindMigrate(r.Context(), actorFrom(r), r.PathValue("id"), req)
		if err != nil {
			writeError(w, requestID(r), err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	case gateway.ActionRetry:
		p, err := o.GetProject(r.Context(), actorFrom(r), r.PathValue("id"))
		if err == nil && p.MigrationPath == pathVMwareToHyperV {
			view, err := o.ExecuteStarWindRetry(r.Context(), actorFrom(r), r.PathValue("id"), req)
			if err != nil {
				writeError(w, requestID(r), err)
				return
			}
			writeJSON(w, http.StatusOK, view)
			return
		}
		view, err := o.ExecuteRsyncRetry(r.Context(), actorFrom(r), r.PathValue("id"), req)
		if err != nil {
			writeError(w, requestID(r), err)
			return
		}
		writeJSON(w, http.StatusOK, view)
	default:
		writeError(w, requestID(r), errValidation("unsupported action", ErrorDetail{Field: "action", Issue: "unsupported"}))
	}
}

func actorFrom(r *http.Request) Actor {
	if actor, ok := r.Context().Value(actorKey{}).(Actor); ok {
		return actor
	}
	return Actor{}
}

func decodeJSON(r *http.Request, dest any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxRequestBytes+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dest); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("trailing json")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	raw, err := json.Marshal(body)
	if err != nil || containsSecret(raw) {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]any{
			"message": "internal error", "code": "internal", "details": []any{},
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(raw, '\n'))
}

func writeError(w http.ResponseWriter, requestID string, err error) {
	var oe *Error
	if errors.As(err, &oe) {
		msg := oe.Message
		if containsSecret([]byte(msg)) {
			msg = "request failed"
		}
		writeJSONStatus(w, oe.HTTPStatus, map[string]any{
			"message": msg, "code": oe.Code, "request_id": requestID, "details": oe.Details,
		})
		return
	}
	writeJSONStatus(w, http.StatusInternalServerError, map[string]any{
		"message": "internal error", "code": "internal", "request_id": requestID, "details": []any{},
	})
}

func writeJSONStatus(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-Id"))
		if id == "" {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-Id", id)
		r.Header.Set("X-Request-Id", id)
		ctx := observability.WithRequestID(r.Context(), id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func requestID(r *http.Request) string {
	if id := r.Header.Get("X-Request-Id"); id != "" {
		return id
	}
	return ""
}

func localOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if (r.Method == http.MethodPost || r.Method == http.MethodPut) && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "json required", http.StatusUnsupportedMediaType)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (o *Orchestrator) handleSetConcurrency(w http.ResponseWriter, r *http.Request) {
	var req SetConcurrencyRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.SetConcurrency(r.Context(), actorFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleCreateWavePlan(w http.ResponseWriter, r *http.Request) {
	var req WavePlanRequest
	if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.CreateWavePlan(r.Context(), actorFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (o *Orchestrator) handleGetWavePlan(w http.ResponseWriter, r *http.Request) {
	view, err := o.GetWavePlan(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleApproveWavePlan(w http.ResponseWriter, r *http.Request) {
	var req ApproveWavePlanRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.ApproveWavePlan(r.Context(), actorFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleReviseWavePlan(w http.ResponseWriter, r *http.Request) {
	var req WavePlanRequest
	if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.ReviseWavePlan(r.Context(), actorFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (o *Orchestrator) handleListWaves(w http.ResponseWriter, r *http.Request) {
	views, err := o.ListWaves(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"waves": views})
}

func (o *Orchestrator) handleGetWave(w http.ResponseWriter, r *http.Request) {
	view, err := o.GetWave(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("wave_id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleStartWave(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxRequestBytes))
	}
	view, err := o.StartWave(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("wave_id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handlePauseWave(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxRequestBytes))
	}
	view, err := o.PauseWave(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("wave_id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleStopWave(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxRequestBytes))
	}
	view, err := o.StopWave(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("wave_id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleResumeWave(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxRequestBytes))
	}
	view, err := o.ResumeWave(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("wave_id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleWaveDashboard(w http.ResponseWriter, r *http.Request) {
	view, err := o.GetWaveDashboard(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleVMDashboard(w http.ResponseWriter, r *http.Request) {
	view, err := o.GetVMDashboard(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleListExceptions(w http.ResponseWriter, r *http.Request) {
	view, err := o.ListExceptions(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handleRecordException(w http.ResponseWriter, r *http.Request) {
	var req RecordExceptionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.RecordException(r.Context(), actorFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

func (o *Orchestrator) handleRouteException(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, maxRequestBytes))
	}
	view, err := o.RouteException(r.Context(), actorFrom(r), r.PathValue("id"), r.PathValue("exception_id"))
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (o *Orchestrator) handlePrepareTerraformPlan(w http.ResponseWriter, r *http.Request) {
	var req PrepareTerraformPlanRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, requestID(r), errValidation("request body must be strict JSON"))
		return
	}
	view, err := o.PrepareTerraformPlan(r.Context(), actorFrom(r), r.PathValue("id"), req)
	if err != nil {
		writeError(w, requestID(r), err)
		return
	}
	writeJSON(w, http.StatusCreated, view)
}

// Console origins match the bun frontend listener, same as the MLS console on :3000.
var consoleOrigins = map[string]struct{}{
	"http://localhost:3000": {},
	"http://127.0.0.1:3000": {},
}

func withConsoleCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if _, ok := consoleOrigins[origin]; ok {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Accept, Content-Type, Authorization, X-Tenant-Id, X-Actor-Id, X-Request-Id")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, OPTIONS")
			w.Header().Set("Access-Control-Expose-Headers", "X-Request-Id")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
