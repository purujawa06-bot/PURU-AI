package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
)

func writeTestConfig(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func loadTestApp(t *testing.T, cfgPath string) (*App, *config.Config) {
	t.Helper()
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	agent := &ai.Agent{Config: cfg}
	app := New(cfg, nil, nil, agent, nil)
	t.Cleanup(app.Close)
	return app, cfg
}

func TestSaveAndReloadNormalizesLegacyModelConfig(t *testing.T) {
	dir := t.TempDir()
	// Real-world shape: canonical fields exist, but menu previously injected legacy model.model.
	cfgPath := writeTestConfig(t, dir, `{
  "telegram_bot_token": "test-token",
  "workspace": "`+strings.ReplaceAll(filepath.Join(dir, "workspace"), "\\", "\\\\")+`",
  "model": {
    "provider": "openai",
    "base_url": "https://gateway.example/v1",
    "api_key": "sk-test",
    "model": "bansos-1",
    "default": "bansos-1",
    "temperature": 0.7,
    "tools_method": "native",
    "models": [
      {"name": "bansos-1", "model": "claude-fable-5.2", "base_url": "https://bansos.example/v1", "api_key": "sk-model"}
    ]
  },
  "compaction": {"compact_at_percent": 75, "keep_percent": 10},
  "max_iterations": 500
}
`)
	app, cfg := loadTestApp(t, cfgPath)

	// Simulate menu "Set as default" path, which used to re-inject model.model.
	msg := &telegram.Message{Chat: &telegram.Chat{ID: 1}, From: &telegram.User{ID: 1}, Text: "bansos-1"}
	if got := app.applySettingValue(context.Background(), msg, pendingModelDefault, "bansos-1", 0); got != "" {
		t.Fatalf("applySettingValue(default): %s", got)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	if strings.Contains(string(raw), `"history_token_limit"`) {
		t.Fatalf("saved config still contains history_token_limit:\n%s", raw)
	}
	report, err := config.Inspect(raw)
	if err != nil {
		t.Fatalf("inspect saved config: %v", err)
	}
	if report.HasIssues() {
		t.Fatalf("saved config still has format issues: %v\n%s", report.Messages(), raw)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("unmarshal saved config: %v", err)
	}
	model, _ := root["model"].(map[string]any)
	if _, ok := model["model"]; ok {
		t.Fatalf("saved config still contains legacy model.model:\n%s", raw)
	}
	if model["default"] != "bansos-1" {
		t.Fatalf("default = %v, want bansos-1", model["default"])
	}

	loaded, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	def, err := loaded.Model.DefaultModelName()
	if err != nil {
		t.Fatalf("default model after reload: %v", err)
	}
	if def != "bansos-1" {
		t.Fatalf("default model = %q, want %q", def, "bansos-1")
	}
	models, err := loaded.Model.ResolvedModels()
	if err != nil {
		t.Fatalf("resolve models: %v", err)
	}
	if len(models) != 1 || models[0].Model != "claude-fable-5.2" {
		t.Fatalf("resolved models = %+v", models)
	}
	_ = cfg
}

func TestSaveAndReloadMigratesHistoryTokenLimitAndModelModel(t *testing.T) {
	dir := t.TempDir()
	cfgPath := writeTestConfig(t, dir, `{
  "telegram_bot_token": "test-token",
  "workspace": "`+strings.ReplaceAll(filepath.Join(dir, "workspace"), "\\", "\\\\")+`",
  "model": {
    "base_url": "http://localhost:20128/v1",
    "api_key": "sk-test",
    "model": "puru",
    "temperature": 0
  },
  "history_token_limit": 50000,
  "max_iterations": 500
}
`)
	app, _ := loadTestApp(t, cfgPath)

	// Any menu save should normalize the legacy shape away.
	alert := app.applyQuickSetting(context.Background(), nil, func(c *config.Config) error {
		c.MaxIterations = 501
		return nil
	})
	if alert != "" {
		t.Fatalf("applyQuickSetting: %s", alert)
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	report, err := config.Inspect(raw)
	if err != nil {
		t.Fatalf("inspect saved config: %v", err)
	}
	if report.HasIssues() {
		t.Fatalf("saved config still has format issues: %v\n%s", report.Messages(), raw)
	}
	if strings.Contains(string(raw), `"history_token_limit"`) {
		t.Fatalf("saved config still contains history_token_limit:\n%s", raw)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatalf("unmarshal saved config: %v", err)
	}
	model, _ := root["model"].(map[string]any)
	if _, ok := model["model"]; ok {
		t.Fatalf("saved config still contains legacy model.model:\n%s", raw)
	}
	if _, ok := root["compaction"]; !ok {
		t.Fatalf("saved config missing compaction block:\n%s", raw)
	}
	if model["default"] != "puru" {
		t.Fatalf("default = %v, want puru", model["default"])
	}
}
