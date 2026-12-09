package observability

import (
	"os"
	"strings"
)

// Config controls orchestrator telemetry. Telemetry is best-effort.
type Config struct {
	ServiceName     string
	LogFile         string
	MetricsAddr     string
	TracingEnabled  bool
	OTLPEndpoint    string
}

// ConfigFromEnv reads MAAS_* observability settings.
func ConfigFromEnv(getenv func(string) string) Config {
	if getenv == nil {
		getenv = os.Getenv
	}
	cfg := Config{
		ServiceName:    "maas-orchestrator",
		LogFile:        strings.TrimSpace(getenv("MAAS_LOG_FILE")),
		MetricsAddr:    strings.TrimSpace(getenv("MAAS_METRICS_ADDR")),
		TracingEnabled: truthy(getenv("MAAS_TRACING_ENABLED")),
		OTLPEndpoint:   strings.TrimSpace(getenv("MAAS_OTLP_ENDPOINT")),
	}
	if cfg.MetricsAddr == "" {
		cfg.MetricsAddr = "127.0.0.1:9091"
	}
	if cfg.OTLPEndpoint == "" {
		cfg.OTLPEndpoint = "http://127.0.0.1:4318"
	}
	return cfg
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
