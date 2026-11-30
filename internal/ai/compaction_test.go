package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

type doneModel struct{}

func (doneModel) Call(_ context.Context, _ string, _ ...llms.CallOption) (string, error) {
	return "ok", nil
}
func (doneModel) GenerateContent(_ context.Context, _ []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "ok", StopReason: "stop"}}}, nil
}

func TestProcessMessageMidRunCompaction(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 1, MaxIterations: 5}
	agent := &Agent{Client: doneModel{}, Config: cfg}

	compacted := 0
	opts := &ProcessOptions{ChatID: 7, Compact: func(_ context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		compacted++
		// Return small history so next run can proceed if token estimate allows.
		if len(msgs) > 1 {
			return msgs[len(msgs)-1:], nil
		}
		return nil, nil
	}}

	res := agent.ProcessMessage(context.Background(), "halo", nil, opts)
	if compacted == 0 {
		t.Fatalf("expected mid-run compaction to be triggered")
	}
	if res == nil || strings.TrimSpace(res.Text) == "" {
		t.Fatalf("expected result, got %#v", res)
	}
}
