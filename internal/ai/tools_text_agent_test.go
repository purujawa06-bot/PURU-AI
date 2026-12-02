package ai

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

type scriptedModel struct {
	replies []string
	i       int
}

func (m *scriptedModel) Call(_ context.Context, _ string, _ ...llms.CallOption) (string, error) {
	if m.i >= len(m.replies) {
		return "", nil
	}
	r := m.replies[m.i]
	m.i++
	return r, nil
}
func (m *scriptedModel) GenerateContent(_ context.Context, _ []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	if m.i >= len(m.replies) {
		return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "done", StopReason: "stop"}}}, nil
	}
	r := m.replies[m.i]
	m.i++
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: r, StopReason: "stop"}}}, nil
}

func TestProcessMessagePuruToolCall(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, MaxIterations: 5}
	path := filepath.Join(ws, "hello.txt")
	m := &scriptedModel{replies: []string{
		"<puru_call name=\"write_file\">\n<puru_arg name=\"path\">" + path + "</puru_arg>\n<puru_arg name=\"content\">hi</puru_arg>\n</puru_call>",
		"file written",
	}}
	reg := &ModelRegistry{default_: "test", order: []string{"test"}, models: map[string]llms.Model{"test": m}, info: map[string]ModelInfo{"test": {Name: "test", Provider: config.ProviderOpenAI, ToolsMethod: config.ToolsPuru, Default: true}}}
	agent := &Agent{Client: m, Models: reg, Config: cfg}
	res := agent.ProcessMessage(context.Background(), "create file", nil, &ProcessOptions{ChatID: 1, Model: "test"})
	if res == nil {
		t.Fatal("nil result")
	}
	if !strings.Contains(res.Text, "file written") {
		t.Fatalf("text=%q", res.Text)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "hi" {
		t.Fatalf("file err=%v content=%q", err, string(b))
	}
}

func TestProcessMessageMorphToolCall(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, MaxIterations: 5}
	path := filepath.Join(ws, "hello.txt")
	m := &scriptedModel{replies: []string{
		"<write_file>\n<path>" + path + "</path>\n<content>hi</content>\n</write_file>",
		"file written",
	}}
	reg := &ModelRegistry{default_: "test", order: []string{"test"}, models: map[string]llms.Model{"test": m}, info: map[string]ModelInfo{"test": {Name: "test", Provider: config.ProviderOpenAI, ToolsMethod: config.ToolsMorph, Default: true}}}
	agent := &Agent{Client: m, Models: reg, Config: cfg}
	res := agent.ProcessMessage(context.Background(), "create file", nil, &ProcessOptions{ChatID: 1, Model: "test"})
	if res == nil {
		t.Fatal("nil result")
	}
	if !strings.Contains(res.Text, "file written") {
		t.Fatalf("text=%q", res.Text)
	}
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "hi" {
		t.Fatalf("file err=%v content=%q", err, string(b))
	}
}
