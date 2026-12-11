package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/tmc/langchaingo/llms"
)

// flakyModel fails failLeft times, then returns a valid answer.
type flakyModel struct {
	failLeft int
	calls    int
	streamed bool
}

func (f *flakyModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	f.calls++
	for _, opt := range options {
		var o llms.CallOptions
		opt(&o)
		if o.StreamingFunc != nil {
			f.streamed = true
		}
	}
	if f.failLeft > 0 {
		f.failLeft--
		return "", errors.New("API returned unexpected status code: 503")
	}
	return "ok", nil
}

func (f *flakyModel) GenerateContent(ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	if _, err := f.Call(ctx, "", options...); err != nil {
		return nil, err
	}
	return okResponse(), nil
}

func okResponse() *llms.ContentResponse {
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "ok", StopReason: "stop"}}}
}

// fastRetry removes the inter-attempt delay for the duration of a test.
func fastRetry(t *testing.T) {
	t.Helper()
	old := apiRetryDelay
	apiRetryDelay = 0
	t.Cleanup(func() { apiRetryDelay = old })
}

// emptyModel returns an empty (or tool-call-only) response emptyLeft times,
// then a valid answer.
type emptyModel struct {
	emptyLeft int
	calls     int
	toolOnly  bool
}

func (m *emptyModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	m.calls++
	if m.emptyLeft > 0 {
		m.emptyLeft--
		return "", nil
	}
	return "ok", nil
}

func (m *emptyModel) GenerateContent(ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	m.calls++
	if m.emptyLeft > 0 {
		m.emptyLeft--
		if m.toolOnly {
			return &llms.ContentResponse{Choices: []*llms.ContentChoice{{
				ToolCalls: []llms.ToolCall{{
					ID:           "call_1",
					FunctionCall: &llms.FunctionCall{Name: "noop", Arguments: "{}"},
				}},
			}}}, nil
		}
		return &llms.ContentResponse{Choices: []*llms.ContentChoice{{}}}, nil
	}
	return okResponse(), nil
}

// overflowModel always fails with a context-overflow error.
type overflowModel struct{ calls int }

func (m *overflowModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	m.calls++
	return "", errors.New("context length exceeded: too many tokens")
}

func (m *overflowModel) GenerateContent(ctx context.Context, messages []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	m.calls++
	return nil, errors.New("context length exceeded: too many tokens")
}

func TestRetrySucceedsAfterFlakes(t *testing.T) {
	fastRetry(t)
	inner := &flakyModel{failLeft: 2}
	r := &retryModel{inner: inner}
	out, err := r.Call(context.Background(), "hi")
	if err != nil {
		t.Fatalf("expected success after retries, got %v", err)
	}
	if out != "ok" || inner.calls != 3 {
		t.Fatalf("out=%q calls=%d, want ok/3", out, inner.calls)
	}
}

func TestRetryGivesUpAfterMax(t *testing.T) {
	fastRetry(t)
	inner := &flakyModel{failLeft: 99}
	r := &retryModel{inner: inner}
	if _, err := r.Call(context.Background(), "hi"); err == nil {
		t.Fatalf("expected error after exhausting retries")
	}
	if inner.calls != maxAPIAttempts {
		t.Fatalf("calls=%d, want %d", inner.calls, maxAPIAttempts)
	}
}

func TestRetryCancelledContext(t *testing.T) {
	inner := &flakyModel{failLeft: 99}
	r := &retryModel{inner: inner}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.Call(ctx, "hi"); err == nil {
		t.Fatalf("expected context error, retries must not run")
	}
	if inner.calls != 0 {
		t.Fatalf("calls=%d, want 0 (no attempt on cancelled ctx)", inner.calls)
	}
}

func TestRetryEmptyResponseThenSuccess(t *testing.T) {
	fastRetry(t)
	inner := &emptyModel{emptyLeft: 2}
	r := &retryModel{inner: inner}
	resp, err := r.GenerateContent(context.Background(), nil)
	if err != nil {
		t.Fatalf("expected success after empty retries, got %v", err)
	}
	if resp == nil || len(resp.Choices) == 0 || resp.Choices[0].Content != "ok" {
		t.Fatalf("unexpected response: %#v", resp)
	}
	if inner.calls != 3 {
		t.Fatalf("calls=%d, want 3", inner.calls)
	}
}

func TestRetryGivesUpOnEmptyResponse(t *testing.T) {
	fastRetry(t)
	inner := &emptyModel{emptyLeft: 99}
	r := &retryModel{inner: inner}
	if _, err := r.GenerateContent(context.Background(), nil); err == nil {
		t.Fatalf("expected error after exhausting empty retries")
	}
	if inner.calls != maxAPIAttempts {
		t.Fatalf("calls=%d, want %d", inner.calls, maxAPIAttempts)
	}
}

func TestRetryEmptyCallString(t *testing.T) {
	fastRetry(t)
	inner := &emptyModel{emptyLeft: 2}
	r := &retryModel{inner: inner}
	out, err := r.Call(context.Background(), "hi")
	if err != nil {
		t.Fatalf("expected success after empty retries, got %v", err)
	}
	if out != "ok" || inner.calls != 3 {
		t.Fatalf("out=%q calls=%d, want ok/3", out, inner.calls)
	}
}

func TestToolCallOnlyNotTreatedAsEmpty(t *testing.T) {
	inner := &emptyModel{emptyLeft: 99, toolOnly: true}
	r := &retryModel{inner: inner}
	resp, err := r.GenerateContent(context.Background(), nil)
	if err != nil {
		t.Fatalf("tool-call-only response must not be treated as empty: %v", err)
	}
	if inner.calls != 1 {
		t.Fatalf("calls=%d, want 1", inner.calls)
	}
	if resp == nil || len(resp.Choices) == 0 || len(resp.Choices[0].ToolCalls) == 0 {
		t.Fatalf("unexpected response: %#v", resp)
	}
}

func TestContextOverflowNotRetried(t *testing.T) {
	inner := &overflowModel{}
	r := &retryModel{inner: inner}
	if _, err := r.GenerateContent(context.Background(), nil); err == nil {
		t.Fatalf("expected context overflow error")
	}
	if inner.calls != 1 {
		t.Fatalf("calls=%d, want 1 (overflow must not retry)", inner.calls)
	}
}

func TestEmptyReasoningResponseIsRetried(t *testing.T) {
	// A response whose only payload is whitespace must be treated as empty.
	resp := &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "  \n\t", ReasoningContent: " "}}}
	if !isEmptyModelResponse(resp) {
		t.Fatalf("expected whitespace-only response to be empty")
	}
}
