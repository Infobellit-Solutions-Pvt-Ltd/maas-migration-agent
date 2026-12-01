// Package model constructs provider models for injection into agents.
package model

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/openai"
	einomodel "github.com/cloudwego/eino/components/model"
)

// GroqConfig supplies backend credentials and provider settings. Never log it.
type GroqConfig struct {
	APIKey  string `json:"-"`
	Model   string
	BaseURL string
	Timeout time.Duration
}

// NewGroqChatModel validates configuration without making a model request.
// The caller owns environment loading. No provider fallback or retries are added.
func NewGroqChatModel(ctx context.Context, cfg GroqConfig) (einomodel.BaseChatModel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.APIKey) == "" || strings.TrimSpace(cfg.Model) == "" || cfg.Timeout < 0 {
		return nil, errors.New("groq requires an API key, model ID, and nonnegative timeout")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = "https://api.groq.com/openai/v1"
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 30 * time.Second
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(cfg.BaseURL, "#") {
		return nil, errors.New("groq endpoint must be an absolute HTTP(S) URL without credentials, query, or fragment")
	}
	client, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		APIKey: cfg.APIKey, Model: cfg.Model, BaseURL: strings.TrimRight(cfg.BaseURL, "/"),
		HTTPClient: &http.Client{Timeout: cfg.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	})
	if err != nil {
		return nil, errors.New("groq model configuration failed")
	}
	return client, nil
}
