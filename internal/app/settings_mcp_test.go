package app

import (
	"path/filepath"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

func TestSaveAndReloadPreservesMCP(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		TelegramBotToken: "test-token",
		ConfigPath:       filepath.Join(dir, "config.json"),
		ConfigDir:        dir,
		Workspace:        filepath.Join(dir, "workspace"),
	}
	agent := &ai.Agent{Config: cfg}
	app := New(cfg, nil, nil, agent, nil)
	if app.agent == nil || app.agent.MCP == nil {
		t.Fatal("MCP manager was not wired at construction")
	}
	prev := app.agent.MCP

	next := *cfg
	if err := app.saveAndReload(&next); err != nil {
		t.Fatalf("saveAndReload: %v", err)
	}
	if app.agent == agent {
		t.Fatal("agent should be replaced on reload")
	}
	if app.agent.MCP == nil {
		t.Fatal("MCP manager became nil after config reload")
	}
	if app.agent.MCP != prev {
		t.Fatal("MCP manager should be preserved when runtime paths are unchanged")
	}
}
