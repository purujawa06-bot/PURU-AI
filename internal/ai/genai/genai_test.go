package genai

import (
	"testing"

	"github.com/tmc/langchaingo/llms"
)

func TestConvertCallToolsAcceptsFunctions(t *testing.T) {
	opts := llms.CallOptions{}
	for _, o := range []llms.CallOption{
		llms.WithFunctions([]llms.FunctionDefinition{
			{Name: "run_shell_command", Description: "run", Parameters: map[string]any{"type": "object"}},
			{Name: "telegram_sendfile", Description: "send", Parameters: map[string]any{"type": "object"}},
		}),
	} {
		o(&opts)
	}

	tools := convertCallTools(opts)
	if len(tools) != 1 {
		t.Fatalf("expected 1 tool group, got %d", len(tools))
	}
	decls := tools[0].FunctionDeclarations
	if len(decls) != 2 {
		t.Fatalf("expected 2 declarations, got %d", len(decls))
	}
	if decls[0].Name != "run_shell_command" || decls[1].Name != "telegram_sendfile" {
		t.Fatalf("unexpected decl names: %#v, %#v", decls[0].Name, decls[1].Name)
	}
}

func TestConvertCallToolsAcceptsTools(t *testing.T) {
	opts := llms.CallOptions{}
	llms.WithTools([]llms.Tool{{
		Type: "function",
		Function: &llms.FunctionDefinition{
			Name: "web_fetch", Description: "fetch", Parameters: map[string]any{"type": "object"},
		},
	}})(&opts)

	tools := convertCallTools(opts)
	if len(tools) != 1 || len(tools[0].FunctionDeclarations) != 1 {
		t.Fatalf("unexpected tools: %#v", tools)
	}
	if tools[0].FunctionDeclarations[0].Name != "web_fetch" {
		t.Fatalf("unexpected name: %s", tools[0].FunctionDeclarations[0].Name)
	}
}

func TestConvertCallToolsDedupesFunctionsAndTools(t *testing.T) {
	opts := llms.CallOptions{}
	llms.WithFunctions([]llms.FunctionDefinition{{Name: "dup", Description: "fn"}})(&opts)
	llms.WithTools([]llms.Tool{{Type: "function", Function: &llms.FunctionDefinition{Name: "dup", Description: "tool"}}})(&opts)

	tools := convertCallTools(opts)
	if len(tools) != 1 || len(tools[0].FunctionDeclarations) != 1 {
		t.Fatalf("expected 1 deduped declaration, got %#v", tools)
	}
}

func TestBuildConfigForcedToolChoice(t *testing.T) {
	var m *Model
	opts := llms.CallOptions{}
	llms.WithTools([]llms.Tool{{Type: "function", Function: &llms.FunctionDefinition{Name: "submit_summary"}}})(&opts)
	llms.WithToolChoice(llms.ToolChoice{Type: "function", Function: &llms.FunctionReference{Name: "submit_summary"}})(&opts)

	cfg := m.buildConfig(opts, nil)
	if cfg == nil || cfg.ToolConfig == nil || cfg.ToolConfig.FunctionCallingConfig == nil {
		t.Fatalf("expected forced tool config, got %#v", cfg)
	}
	fcc := cfg.ToolConfig.FunctionCallingConfig
	if fcc.Mode != "ANY" {
		t.Fatalf("mode = %q, want ANY", fcc.Mode)
	}
	if len(fcc.AllowedFunctionNames) != 1 || fcc.AllowedFunctionNames[0] != "submit_summary" {
		t.Fatalf("allowed = %v, want [submit_summary]", fcc.AllowedFunctionNames)
	}
}

func TestBuildConfigIncludesFunctions(t *testing.T) {
	var m *Model
	opts := llms.CallOptions{Temperature: 0.2}
	llms.WithFunctions([]llms.FunctionDefinition{{Name: "read_file", Description: "read"}})(&opts)

	cfg := m.buildConfig(opts, nil)
	if cfg == nil {
		t.Fatal("nil config")
	}
	if len(cfg.Tools) != 1 || len(cfg.Tools[0].FunctionDeclarations) != 1 {
		t.Fatalf("expected function declarations in config, got %#v", cfg.Tools)
	}
	if cfg.Tools[0].FunctionDeclarations[0].Name != "read_file" {
		t.Fatalf("unexpected name: %s", cfg.Tools[0].FunctionDeclarations[0].Name)
	}
}
