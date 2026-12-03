// Package ai: model construction and runtime selection from config.json.
package ai

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

// noopStream forces stream:true without processing chunks.
func noopStream(context.Context, []byte) error { return nil }

const (
	// maxAPIAttempts: tiap pemanggilan API yang error diulang sampai total 5x.
	maxAPIAttempts = 5
	// apiRetryDelay: jeda antar percobaan ulang.
	apiRetryDelay = 2 * time.Second
)

// retryModel wraps an llms.Model: every GenerateContent/Call that returns an
// API error is retried up to maxAPIAttempts total with apiRetryDelay between
// attempts. Retries happen per model call (inside one executor step), so
// already-executed tools are never re-run.
type retryModel struct {
	inner llms.Model
}

// sleepOrDone waits d or returns false when ctx is cancelled first.
func sleepOrDone(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// IsContextOverflowError reports provider errors indicating the prompt/context
// exceeded model limits. These should trigger compaction, not blind retries.
func IsContextOverflowError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, p := range []string{
		"context length", "context window", "too many tokens", "maximum context",
		"token limit", "prompt is too long", "input is too long",
		"request too large", "content too large", "exceeds the model",
		"reduce the length", "max_tokens", "context_length_exceeded",
		"request entity too large",
	} {
		if strings.Contains(s, p) {
			return true
		}
	}
	// HTTP 413
	if strings.Contains(s, "status code: 413") || strings.Contains(s, " 413") {
		return true
	}
	return false
}

// do runs fn with retries, logging each failed attempt. Context-overflow
// errors are returned immediately so the agent can compact and retry.
func (r *retryModel) do(ctx context.Context, what string, fn func() error) error {
	var err error
	for attempt := 1; attempt <= maxAPIAttempts; attempt++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err = fn(); err == nil {
			return nil
		}
		if IsContextOverflowError(err) {
			return err
		}
		if attempt == maxAPIAttempts {
			break
		}
		log.Printf("[ai] API error (%s %d/%d): %v — retrying in %v", what, attempt, maxAPIAttempts, err, apiRetryDelay)
		if !sleepOrDone(ctx, apiRetryDelay) {
			return ctx.Err()
		}
	}
	return err
}

// Call is the llms.Model convenience wrapper, with retries.
func (r *retryModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	var out string
	err := r.do(ctx, "Call", func() error {
		var e error
		out, e = r.inner.Call(ctx, prompt, options...)
		return e
	})
	return out, err
}

// GenerateContent implements llms.Model, with retries.
func (r *retryModel) GenerateContent(ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	var out *llms.ContentResponse
	err := r.do(ctx, "GenerateContent", func() error {
		var e error
		out, e = r.inner.GenerateContent(ctx, messages, options...)
		return e
	})
	return out, err
}

// GenerateContentWithReasoning mirrors reasoningClient, with retries — kept so
// the agent's type assertion still selects the reasoning path (thinking-mode
// providers need reasoning_content echoed back).
func (r *retryModel) GenerateContentWithReasoning(ctx context.Context, messages []llms.MessageContent, reasonings []string, options ...llms.CallOption) (*llms.ContentResponse, error) {
	rc, ok := r.inner.(reasoningClient)
	if !ok {
		return r.GenerateContent(ctx, messages, options...)
	}
	var out *llms.ContentResponse
	err := r.do(ctx, "GenerateContent", func() error {
		var e error
		out, e = rc.GenerateContentWithReasoning(ctx, messages, reasonings, options...)
		return e
	})
	return out, err
}

// NewModel builds the default configured model. It supports legacy single-model
// configs and multi-model/provider configs.
func NewModel(cfg *config.Config, hc *http.Client) (llms.Model, error) {
	reg, err := NewModelRegistry(cfg, hc)
	if err != nil {
		return nil, err
	}
	m := reg.Default()
	if m == nil {
		return nil, errNoModel
	}
	return m, nil
}
