package observability

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type ctxKey int

const (
	ctxRequestID ctxKey = iota + 1
	ctxTraceID
)

// WithRequestID stores the HTTP request id on the context.
func WithRequestID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, ctxRequestID, id)
}

// WithTraceID stores the orchestration trace id on the context.
func WithTraceID(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, ctxTraceID, id)
}

// RequestIDFrom returns the request id from context.
func RequestIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(ctxRequestID).(string)
	return v
}

// TraceIDFrom returns the trace id from context.
func TraceIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(ctxTraceID).(string)
	return v
}

// Event is one structured orchestration log line (§18.3 / Word §16).
type Event struct {
	Msg         string
	Level       slog.Level
	Event       string
	TenantID    string
	ProjectID   string
	Stage       string
	ExecutionID string
	Attempt     int
	TraceID     string
	RequestID   string
	Outcome     string
	Extra       map[string]any
}

var (
	loggerMu sync.RWMutex
	logger   = slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	logCloser io.Closer
)

// SetupLogger configures JSON slog to stdout and optional file.
func SetupLogger(cfg Config) error {
	writers := []io.Writer{os.Stdout}
	var closer io.Closer
	if cfg.LogFile != "" {
		if err := os.MkdirAll(filepath.Dir(cfg.LogFile), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(cfg.LogFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		writers = append(writers, f)
		closer = f
	}
	h := slog.NewJSONHandler(io.MultiWriter(writers...), &slog.HandlerOptions{
		Level: slog.LevelInfo,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				a.Key = "ts"
			}
			if a.Key == slog.MessageKey {
				a.Key = "msg"
			}
			return a
		},
	})
	loggerMu.Lock()
	if logCloser != nil {
		_ = logCloser.Close()
	}
	logger = slog.New(h)
	logCloser = closer
	loggerMu.Unlock()
	return nil
}

// CloseLogger closes an optional log file.
func CloseLogger() {
	loggerMu.Lock()
	defer loggerMu.Unlock()
	if logCloser != nil {
		_ = logCloser.Close()
		logCloser = nil
	}
}

// Logger returns the process JSON logger.
func Logger() *slog.Logger {
	loggerMu.RLock()
	defer loggerMu.RUnlock()
	return logger
}

// SetLogger replaces the process logger (tests).
func SetLogger(l *slog.Logger) {
	loggerMu.Lock()
	logger = l
	loggerMu.Unlock()
}

// Log emits a secret-safe structured event.
func Log(ctx context.Context, ev Event) {
	if ev.Level == 0 {
		ev.Level = slog.LevelInfo
	}
	if ev.RequestID == "" {
		ev.RequestID = RequestIDFrom(ctx)
	}
	if ev.TraceID == "" {
		ev.TraceID = TraceIDFrom(ctx)
	}
	attrs := []any{
		"service", "maas-orchestrator",
		"event", scrub(ev.Event),
		"tenant_id", scrub(ev.TenantID),
		"project_id", scrub(ev.ProjectID),
		"stage", scrub(ev.Stage),
		"execution_id", scrub(ev.ExecutionID),
		"attempt", ev.Attempt,
		"trace_id", scrub(ev.TraceID),
		"request_id", scrub(ev.RequestID),
		"outcome", scrub(ev.Outcome),
	}
	for k, v := range ev.Extra {
		if s, ok := v.(string); ok {
			attrs = append(attrs, k, scrub(s))
			continue
		}
		attrs = append(attrs, k, v)
	}
	msg := scrub(ev.Msg)
	if containsSecret(msg) {
		msg = "redacted"
	}
	Logger().Log(ctx, ev.Level, msg, attrs...)
}

func scrub(s string) string {
	if containsSecret(s) {
		return "redacted"
	}
	return s
}

func containsSecret(payload string) bool {
	lower := strings.ToLower(payload)
	for _, needle := range []string{"ibm_api_key", "apikey", "password", "authorization", "bearer ", "terraform.tfstate", "softlayer", "maas_jwt_secret"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}
