package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
)

func TestMCPManageAddCancelIsSoft(t *testing.T) {
	dir := t.TempDir()
	mgr := mcp.NewManager(mcp.NewStore(dir), dir, dir)
	a := &Agent{MCP: mgr}
	tool := buildMCPManageTool(a, &ProcessOptions{
		Confirm: func(context.Context, string, string) (bool, error) { return false, nil },
	}, func(name string, err error) (any, error) {
		return errorResult(name, err), nil
	})
	res, err := tool.Run(context.Background(), map[string]any{
		"action":    "add",
		"name":      "demo",
		"transport": "stdio",
		"command":   "npx",
		"args":      []any{"-y", "pkg"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	m, ok := res.(map[string]any)
	if !ok {
		t.Fatalf("result type %T", res)
	}
	if m["cancelled"] != true || m["retryable"] != true || m["applied"] != false {
		t.Fatalf("cancel result should be soft/retryable: %#v", m)
	}
	if m["ok"] != true {
		t.Fatalf("cancel should not look like a hard tool failure: %#v", m)
	}
	hint, _ := m["hint"].(string)
	if !strings.Contains(hint, "mcp.json") || !strings.Contains(strings.ToLower(hint), "retry") {
		t.Fatalf("hint should explain retry and forbid mcp.json edits: %q", hint)
	}
	if got := mgr.Statuses(); len(got) != 0 {
		t.Fatalf("cancelled add must not save a server: %+v", got)
	}
}
