package notify

import (
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds notification subsystem settings from MAAS_* environment variables.
type Config struct {
	Enabled                bool
	WebhookURL             string
	ConsoleBaseURL         string
	HTTPTimeout            time.Duration
	MaxDeliveryAttempts    int
	PollInterval           time.Duration
	BatchSize              int
	DeliveryConcurrency    int
	LeaseDurationMin       time.Duration
	ProcessingSlack        time.Duration
	BackoffBase            time.Duration
	BackoffMax             time.Duration
	StuckMin               time.Duration
	StuckAfter             map[string]time.Duration
	EventFilter            map[EventType]bool // empty means all primaries allowed
	RetentionDays          int
	DeadLetterRetentionDays int
	OwnerID                string
}

// ConfigFromEnv loads notify config from getenv (defaults when unset).
func ConfigFromEnv(getenv func(string) string) Config {
	if getenv == nil {
		getenv = os.Getenv
	}
	cfg := Config{
		Enabled:                 truthy(getenv("MAAS_NOTIFY_ENABLED")),
		WebhookURL:              strings.TrimSpace(getenv("MAAS_TEAMS_WEBHOOK_URL")),
		ConsoleBaseURL:          strings.TrimSpace(getenv("MAAS_CONSOLE_BASE_URL")),
		HTTPTimeout:             durationOr(getenv("MAAS_TEAMS_HTTP_TIMEOUT"), 10*time.Second),
		MaxDeliveryAttempts:     intOr(getenv("MAAS_NOTIFY_MAX_DELIVERY_ATTEMPTS"), 8),
		PollInterval:            durationOr(getenv("MAAS_NOTIFY_POLL_INTERVAL"), 2*time.Second),
		BatchSize:               intOr(getenv("MAAS_NOTIFY_BATCH_SIZE"), 10),
		DeliveryConcurrency:     intOr(getenv("MAAS_NOTIFY_DELIVERY_CONCURRENCY"), 4),
		LeaseDurationMin:        durationOr(getenv("MAAS_NOTIFY_LEASE_DURATION_MIN"), 60*time.Second),
		ProcessingSlack:         durationOr(getenv("MAAS_NOTIFY_PROCESSING_SLACK"), 5*time.Second),
		BackoffBase:             durationOr(getenv("MAAS_NOTIFY_BACKOFF_BASE"), time.Second),
		BackoffMax:              durationOr(getenv("MAAS_NOTIFY_BACKOFF_MAX"), 5*time.Minute),
		StuckMin:                durationOr(getenv("MAAS_NOTIFY_STUCK_MIN"), 15*time.Minute),
		StuckAfter:              map[string]time.Duration{},
		RetentionDays:           intOr(getenv("MAAS_NOTIFY_RETENTION_DAYS"), 30),
		DeadLetterRetentionDays: intOr(getenv("MAAS_NOTIFY_DEAD_LETTER_RETENTION_DAYS"), 90),
		OwnerID:                 strings.TrimSpace(getenv("MAAS_NOTIFY_OWNER_ID")),
	}
	if cfg.ConsoleBaseURL == "" {
		cfg.ConsoleBaseURL = "http://127.0.0.1:3000"
	}
	if cfg.BatchSize < 1 {
		cfg.BatchSize = 1
	}
	if cfg.DeliveryConcurrency < 1 {
		cfg.DeliveryConcurrency = 1
	}
	if cfg.MaxDeliveryAttempts < 1 {
		cfg.MaxDeliveryAttempts = 1
	}
	cfg.StuckAfter["DISCOVERY"] = durationOr(getenv("MAAS_NOTIFY_STUCK_AFTER_DISCOVERY"), 30*time.Minute)
	cfg.StuckAfter["SOURCE_DESIGN"] = durationOr(getenv("MAAS_NOTIFY_STUCK_AFTER_SOURCE_DESIGN"), 20*time.Minute)
	cfg.StuckAfter["PROFILE_MAPPING"] = durationOr(getenv("MAAS_NOTIFY_STUCK_AFTER_PROFILE_MAPPING"), 20*time.Minute)
	cfg.StuckAfter["TARGET_DESIGN"] = durationOr(getenv("MAAS_NOTIFY_STUCK_AFTER_TARGET_DESIGN"), 20*time.Minute)
	cfg.StuckAfter["MIGRATION_EXECUTION"] = durationOr(getenv("MAAS_NOTIFY_STUCK_AFTER_MIGRATION_EXECUTION"), 20*time.Minute)

	if filter := strings.TrimSpace(getenv("MAAS_NOTIFY_EVENT_FILTER")); filter != "" {
		cfg.EventFilter = map[EventType]bool{}
		for _, part := range strings.Split(filter, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			cfg.EventFilter[EventType(part)] = true
		}
	}
	return cfg
}

// WebhookReady reports whether delivery may proceed when enabled.
func (c Config) WebhookReady() bool {
	if !c.Enabled {
		return false
	}
	u := strings.TrimSpace(c.WebhookURL)
	return strings.HasPrefix(strings.ToLower(u), "https://")
}

// EventAllowed reports whether the primary event should be enqueued.
func (c Config) EventAllowed(t EventType) bool {
	if !t.IsPrimary() {
		return false
	}
	if len(c.EventFilter) == 0 {
		return true
	}
	return c.EventFilter[t]
}

// LeaseDuration returns the effective lease TTL for a claimed batch.
func (c Config) LeaseDuration() time.Duration {
	waves := int(math.Ceil(float64(c.BatchSize) / float64(c.DeliveryConcurrency)))
	if waves < 1 {
		waves = 1
	}
	perItem := c.HTTPTimeout + c.ProcessingSlack
	computed := c.HTTPTimeout + c.ProcessingSlack + time.Duration(waves)*perItem
	if computed < c.LeaseDurationMin {
		return c.LeaseDurationMin
	}
	return computed
}

// StuckThreshold returns the stuck detection threshold for a stage.
func (c Config) StuckThreshold(stage string) time.Duration {
	d := c.StuckMin
	if v, ok := c.StuckAfter[stage]; ok && v > d {
		return v
	}
	return d
}

// NextBackoff returns exponential backoff capped at BackoffMax.
func (c Config) NextBackoff(attemptCount int) time.Duration {
	if attemptCount < 1 {
		attemptCount = 1
	}
	d := c.BackoffBase * time.Duration(1<<uint(attemptCount-1))
	if d > c.BackoffMax || d <= 0 {
		return c.BackoffMax
	}
	return d
}

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func durationOr(raw string, def time.Duration) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return def
	}
	return d
}

func intOr(raw string, def int) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	return n
}
