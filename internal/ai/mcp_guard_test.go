package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
)

func guardTestAgent(t *testing.T) (*Agent, map[string]*Tool, *mcp.Store) {
	t.Helper()
	dir := t.TempDir()
	store := mcp.NewStore(dir)
	a := &Agent{
		Config: &config.Config{Workspace: dir},
		MCP:    mcp.NewManager(store, dir, dir),
	}
	return a, BuildTools(a, nil), store
}

func TestWriteFileBlocksMCPConfig(t *testing.T) {
	_, tools, store := guardTestAgent(t)
	res, err := tools["write_file"].Run(context.Background(), map[string]any{
		"path":      store.Path,
		"content":   `{}`,
		"overwrite": true,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	m, _ := res.(map[string]any)
	if m["ok"] != false {
		t.Fatalf("write to mcp.json must be blocked: %#v", m)
	}
	if !strings.Contains(strings.ToLower(asString(m["error"])), "mcp_manage") {
		t.Fatalf("error should point to mcp_manage: %#v", m)
	}
}

func TestAppendFileBlocksMCPConfig(t *testing.T) {
	_, tools, store := guardTestAgent(t)
	res, err := tools["append_file"].Run(context.Background(), map[string]any{
		"path":    store.Path,
		"content": "\n",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	m, _ := res.(map[string]any)
	if m["ok"] != false {
		t.Fatalf("append to mcp.json must be blocked: %#v", m)
	}
}

func TestRunShellBlocksMCPConfig(t *testing.T) {
	_, tools, store := guardTestAgent(t)
	res, err := tools["run_shell_command"].Run(context.Background(), map[string]any{
		"action":  "run",
		"command": `echo "{}" > "` + store.Path + `"`,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	m, _ := res.(map[string]any)
	if m["ok"] != false {
		t.Fatalf("shell write to mcp.json must be blocked: %#v", m)
	}
	if !strings.Contains(strings.ToLower(asString(m["error"])), "mcp_manage") {
		t.Fatalf("error should point to mcp_manage: %#v", m)
	}
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
