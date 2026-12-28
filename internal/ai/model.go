// Package ai: model construction and runtime selection from config.json.
package ai

import (
	"context"
	"errors"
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
	// maxAPIAttempts: tiap pemanggilan API yang error atau mengembalikan
	// respons kosong diulang sampai total 10x.
	maxAPIAttempts = 10
	// maxCutStreamAttempts caps attempts when the SSE stream is cut.
	maxCutStreamAttempts = 2
)

// apiRetryDelay is the pause between retries. It is a variable so tests can
// shorten it.
var apiRetryDelay = 2 * time.Second

// errEmptyModelResponse marks a successful API call whose payload carries no
// usable content (no text, tool/function call, or reasoning). It is treated
// like an API error so the wrapper retries it.
var errEmptyModelResponse = errors.New("empty model response")

// retryModel wraps an llms.Model: every GenerateContent/Call that returns an
// API error or an empty response is retried up to maxAPIAttempts total with
// apiRetryDelay between attempts. Retries happen per model call (inside one
// executor step), so already-executed tools are never re-run.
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

// choiceHasUsefulContent reports whether a choice carries anything the agent
// can act on: text, tool/function calls, or reasoning/thinking text.
func choiceHasUsefulContent(c *llms.ContentChoice) bool {
	if c == nil {
		return false
	}
	if strings.TrimSpace(c.Content) != "" {
		return true
	}
	if len(c.ToolCalls) > 0 || c.FuncCall != nil {
		return true
	}
	if strings.TrimSpace(c.ReasoningContent) != "" {
		return true
	}
	for _, key := range []string{"ThinkingContent", "ReasoningContent"} {
		if v, ok := c.GenerationInfo[key].(string); ok && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// isEmptyModelResponse reports whether the provider returned a response
// object with no usable content (e.g. finish_reason="" with empty text).
// Tool-call-only responses are not empty: the agent needs to execute them.
func isEmptyModelResponse(resp *llms.ContentResponse) bool {
	if resp == nil || len(resp.Choices) == 0 {
		return true
	}
	for _, c := range resp.Choices {
		if choiceHasUsefulContent(c) {
			return false
		}
	}
	return true
}

// responseHasFinalOutput reports whether any choice carries text or a
// tool/function call. Reasoning alone is not a final answer for the agent.
func responseHasFinalOutput(resp *llms.ContentResponse) bool {
	if resp == nil || len(resp.Choices) == 0 {
		return false
	}
	for _, c := range resp.Choices {
		if c == nil {
			continue
		}
		if strings.TrimSpace(c.Content) != "" || len(c.ToolCalls) > 0 || c.FuncCall != nil {
			return true
		}
	}
	return false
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
		// A cut stream usually means the answer is too long for the gateway:
		// the same request will be cut again, so retry only once.
		var cut interface{ PartialText() string }
		if errors.As(err, &cut) && attempt >= maxCutStreamAttempts {
			return err
		}
		if attempt == maxAPIAttempts {
			break
		}
		log.Printf("[ai] API call failed (%s %d/%d): %v — retrying in %v", what, attempt, maxAPIAttempts, err, apiRetryDelay)
		if !sleepOrDone(ctx, apiRetryDelay) {
			return ctx.Err()
		}
	}
	return err
}

// withStreamingOption returns options with a streaming func guaranteed:
// every AI request (chat, compaction, goal/judge) goes out streaming through
// the provider clients, which also sniff SSE vs JSON responses.
func withStreamingOption(options []llms.CallOption) []llms.CallOption {
	probe := llms.CallOptions{}
	for _, opt := range options {
		if opt != nil {
			opt(&probe)
		}
	}
	if probe.StreamingFunc != nil {
		return options
	}
	return append(options, llms.WithStreamingFunc(noopStream))
}

// Call is the llms.Model convenience wrapper, with retries.
func (r *retryModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	options = withStreamingOption(options)
	var out string
	err := r.do(ctx, "Call", func() error {
		var e error
		out, e = r.inner.Call(ctx, prompt, options...)
		if e != nil {
			return e
		}
		if strings.TrimSpace(out) == "" {
			return errEmptyModelResponse
		}
		return nil
	})
	return out, err
}

// GenerateContent implements llms.Model, with retries.
func (r *retryModel) GenerateContent(ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	options = withStreamingOption(options)
	var out *llms.ContentResponse
	err := r.do(ctx, "GenerateContent", func() error {
		var e error
		out, e = r.inner.GenerateContent(ctx, messages, options...)
		if e != nil {
			return e
		}
		if isEmptyModelResponse(out) {
			return errEmptyModelResponse
		}
		return nil
	})
	return out, err
}

// GenerateContentWithReasoning mirrors reasoningClient, with retries — kept so
// the agent's type assertion still selects the reasoning path (thinking-mode
// providers need reasoning_content echoed back).
func (r *retryModel) GenerateContentWithReasoning(ctx context.Context, messages []llms.MessageContent, reasonings []string, options ...llms.CallOption) (*llms.ContentResponse, error) {
	options = withStreamingOption(options)
	rc, ok := r.inner.(reasoningClient)
	if !ok {
		return r.GenerateContent(ctx, messages, options...)
	}
	var out *llms.ContentResponse
	err := r.do(ctx, "GenerateContent", func() error {
		var e error
		out, e = rc.GenerateContentWithReasoning(ctx, messages, reasonings, options...)
		if e != nil {
			return e
		}
		if isEmptyModelResponse(out) {
			return errEmptyModelResponse
		}
		return nil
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
