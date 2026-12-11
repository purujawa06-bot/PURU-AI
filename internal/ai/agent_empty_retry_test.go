package ai

import (
	"context"
	"testing"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

// reasoningOnlyModel returns empty Content with ReasoningContent for the first
// left calls, then a real answer. This is the shape that produced
// "[ai] empty final text (finish_reason=\"\")" in production.
type reasoningOnlyModel struct {
	left  int
	calls int
}

func (m *reasoningOnlyModel) Call(_ context.Context, _ string, _ ...llms.CallOption) (string, error) {
	return "", nil
}

func (m *reasoningOnlyModel) GenerateContent(_ context.Context, _ []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	m.calls++
	if m.left > 0 {
		m.left--
		return &llms.ContentResponse{Choices: []*llms.ContentChoice{{ReasoningContent: "thinking..."}}}, nil
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "done", StopReason: "stop"}}}, nil
}

func TestAgentRetriesReasoningOnlyResponse(t *testing.T) {
	fastRetry(t)
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, MaxIterations: 5}
	model := &reasoningOnlyModel{left: 2}
	agent := &Agent{Client: model, Config: cfg}

	res := agent.ProcessMessage(context.Background(), "halo", nil, &ProcessOptions{ChatID: 7})
	if res == nil || res.Text != "done" {
		t.Fatalf("expected final answer after retries, got %#v", res)
	}
	if model.calls != 3 {
		t.Fatalf("calls=%d, want 3", model.calls)
	}
}

func TestAgentGivesUpAfterEmptyFinalText(t *testing.T) {
	fastRetry(t)
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, MaxIterations: 5}
	model := &reasoningOnlyModel{left: 99}
	agent := &Agent{Client: model, Config: cfg}

	res := agent.ProcessMessage(context.Background(), "halo", nil, &ProcessOptions{ChatID: 7})
	if res == nil || res.Text == "done" {
		t.Fatalf("expected error result, got %#v", res)
	}
	if model.calls != maxAPIAttempts {
		t.Fatalf("calls=%d, want %d", model.calls, maxAPIAttempts)
	}
}

func TestResponseHasFinalOutput(t *testing.T) {
	if responseHasFinalOutput(&llms.ContentResponse{Choices: []*llms.ContentChoice{{}}}) {
		t.Fatalf("empty choice must not count as final output")
	}
	if responseHasFinalOutput(&llms.ContentResponse{Choices: []*llms.ContentChoice{{ReasoningContent: "r"}}}) {
		t.Fatalf("reasoning-only choice must not count as final output")
	}
	if !responseHasFinalOutput(&llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "ok"}}}) {
		t.Fatalf("content must count as final output")
	}
	if !responseHasFinalOutput(&llms.ContentResponse{Choices: []*llms.ContentChoice{{ToolCalls: []llms.ToolCall{{ID: "c1"}}}}}) {
		t.Fatalf("tool call must count as final output")
	}
}
