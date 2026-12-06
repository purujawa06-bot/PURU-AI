package ai

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

type recordingModel struct {
	reply string
	msgs  []llms.MessageContent
}

func (m *recordingModel) Call(_ context.Context, _ string, _ ...llms.CallOption) (string, error) {
	return m.reply, nil
}

func (m *recordingModel) GenerateContent(_ context.Context, msgs []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	m.msgs = append([]llms.MessageContent(nil), msgs...)
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: m.reply, StopReason: "stop"}}}, nil
}

func lastHumanText(msgs []llms.MessageContent) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != llms.ChatMessageTypeHuman {
			continue
		}
		var parts []string
		for _, p := range msgs[i].Parts {
			if t, ok := p.(llms.TextContent); ok {
				parts = append(parts, t.Text)
			}
		}
		return strings.Join(parts, "")
	}
	return ""
}

func TestProcessMessagePrependsProfileSetupWhenInitProfile(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Workspace: ws, MaxIterations: 2}
	m := &recordingModel{reply: "halo juga"}
	reg := &ModelRegistry{default_: "test", order: []string{"test"}, models: map[string]llms.Model{"test": m}, info: map[string]ModelInfo{"test": {Name: "test", Provider: config.ProviderOpenAI, ToolsMethod: config.ToolsNative, Default: true}}}
	agent := &Agent{Client: m, Models: reg, Config: cfg}

	res := agent.ProcessMessage(context.Background(), "halo", nil, &ProcessOptions{ChatID: 1, Model: "test", Channel: "telegram", InitProfile: true})
	if res == nil {
		t.Fatal("nil result")
	}
	got := lastHumanText(m.msgs)
	if !strings.Contains(got, "Profile Setup") {
		t.Fatalf("model input must contain profile setup prompt, got %q", got)
	}
	if !strings.Contains(got, "---\n\nhalo") {
		t.Fatalf("model input must place original message below preamble, got %q", got)
	}
	if strings.Index(got, "Profile Setup") > strings.Index(got, "halo") {
		t.Fatalf("profile setup prompt must be above original user message, got %q", got)
	}

	// Persisted history must keep the original user message clean.
	for _, msg := range res.PersistHistory {
		if msg == nil || msg.Role != "user" {
			continue
		}
		if strings.Contains(msg.Text(), "Profile Setup") {
			t.Fatalf("persisted history must not contain profile setup prompt: %q", msg.Text())
		}
	}
	if len(res.PersistHistory) == 0 || res.PersistHistory[0].Text() != "halo" {
		t.Fatalf("persisted first user message must be original input, got %#v", res.PersistHistory)
	}
}

func TestProcessMessageOmitsProfileSetupByDefault(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	// Even with placeholders present, normal messages must not be prepended.
	cfg := &config.Config{Workspace: ws, MaxIterations: 2}
	m := &recordingModel{reply: "ok"}
	reg := &ModelRegistry{default_: "test", order: []string{"test"}, models: map[string]llms.Model{"test": m}, info: map[string]ModelInfo{"test": {Name: "test", Provider: config.ProviderOpenAI, ToolsMethod: config.ToolsNative, Default: true}}}
	agent := &Agent{Client: m, Models: reg, Config: cfg}

	_ = agent.ProcessMessage(context.Background(), "halo", nil, &ProcessOptions{ChatID: 1, Model: "test", Channel: "telegram"})
	if got := lastHumanText(m.msgs); strings.Contains(got, "Profile Setup") || strings.Contains(got, "First-Contact Onboarding") {
		t.Fatalf("default message must not get profile setup preamble, got %q", got)
	}

	// Filled profile also should not get preamble.
	ws2 := t.TempDir()
	if err := workspace.Ensure(ws2); err != nil {
		t.Fatal(err)
	}
	filled := "# User\n\n## Personal Information\n\n- Name: Budi\n- Language: Indonesian\n- Timezone: Asia/Jakarta\n"
	if err := os.WriteFile(workspace.UserPath(ws2), []byte(filled), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg2 := &config.Config{Workspace: ws2, MaxIterations: 2}
	m2 := &recordingModel{reply: "ok"}
	reg2 := &ModelRegistry{default_: "test", order: []string{"test"}, models: map[string]llms.Model{"test": m2}, info: map[string]ModelInfo{"test": {Name: "test", Provider: config.ProviderOpenAI, ToolsMethod: config.ToolsNative, Default: true}}}
	agent2 := &Agent{Client: m2, Models: reg2, Config: cfg2}
	_ = agent2.ProcessMessage(context.Background(), "halo", nil, &ProcessOptions{ChatID: 1, Model: "test", Channel: "telegram", InitProfile: false})
	if got := lastHumanText(m2.msgs); strings.Contains(got, "Profile Setup") {
		t.Fatalf("filled profile must not get profile setup preamble, got %q", got)
	}
}
