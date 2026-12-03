package ai

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

func testAgent(ws string) *Agent {
	return &Agent{Config: &config.Config{Workspace: ws, RestrictWorkspace: true}}
}

func TestToolSchemasValid(t *testing.T) {
	tools := BuildTools(testAgent(t.TempDir()), nil)
	for name, tool := range tools {
		if tool == nil {
			t.Fatalf("tool %s nil", name)
		}
		if tool.Parameters == nil {
			t.Errorf("%s: parameters nil", name)
			continue
		}
		if typ, _ := tool.Parameters["type"].(string); typ != "object" {
			t.Errorf("%s: type = %v, want object", name, tool.Parameters["type"])
		}
		if props, _ := tool.Parameters["properties"].(map[string]any); props == nil {
			t.Errorf("%s: properties nil", name)
		}
	}
	for _, fn := range toFunctionDefinitions(tools) {
		params, ok := fn.Parameters.(map[string]any)
		if !ok || params == nil {
			t.Errorf("function %s: parameters = %v, want object", fn.Name, fn.Parameters)
			continue
		}
		if props, _ := params["properties"].(map[string]any); props == nil {
			t.Errorf("function %s: properties nil", fn.Name)
		}
	}
}

func TestToolCount(t *testing.T) {
	tools := BuildTools(testAgent(t.TempDir()), nil)
	want := []string{
		"read_file", "write_file", "list_dir", "edit_file", "append_file", "exec",
		"web_search", "web_fetch", "message", "send_file", "spawn", "spawn_status",
		"subagent", "cron", "find_skills", "install_skill", "load_image", "send_tts",
		"reaction", "delegate", "i2c", "spi", "serial", "tool_search_tool_regex", "tool_search_tool_bm25",
	}
	if len(tools) != len(want) {
		t.Fatalf("tools = %d, want %d", len(tools), len(want))
	}
	for _, n := range want {
		if tools[n] == nil {
			t.Fatalf("tool %s missing", n)
		}
	}
}

func TestPicoclawParamDeclarations(t *testing.T) {
	tools := BuildTools(testAgent(t.TempDir()), nil)
	want := map[string][]string{
		"read_file":   {"path", "offset", "length"},
		"write_file":  {"path", "content", "overwrite"},
		"list_dir":    {"path"},
		"edit_file":   {"path", "old_text", "new_text"},
		"append_file": {"path", "content"},
		"exec":        {"action", "command", "sessionId", "keys", "data", "background", "pty", "cwd", "timeout"},
		"web_search":  {"query", "count", "range"},
		"web_fetch":   {"url", "maxChars"},
	}
	for name, props := range want {
		tool := tools[name]
		if tool == nil {
			t.Fatalf("%s missing", name)
		}
		params, _ := tool.Parameters["properties"].(map[string]any)
		for _, p := range props {
			if params[p] == nil {
				t.Errorf("%s: param %s missing", name, p)
			}
		}
	}
}

func TestWriteReadEditAppend(t *testing.T) {
	ws := t.TempDir()
	a := testAgent(ws)
	tools := BuildTools(a, nil)
	ctx := context.Background()
	path := filepath.Join(ws, "sub", "a.txt")

	wr, _ := tools["write_file"].Run(ctx, map[string]any{"path": path, "content": "hello"})
	if tr, ok := wr.(*ToolResult); !ok || tr.IsError {
		t.Fatalf("write_file: %#v", wr)
	}
	rd, _ := tools["read_file"].Run(ctx, map[string]any{"path": path})
	if tr, ok := rd.(*ToolResult); !ok || tr.IsError || tr.ForLLM != "hello" {
		t.Fatalf("read_file: %#v", rd)
	}
	ed, _ := tools["edit_file"].Run(ctx, map[string]any{"path": path, "old_text": "hello", "new_text": "hi"})
	if tr, ok := ed.(*ToolResult); !ok || tr.IsError {
		t.Fatalf("edit_file: %#v", ed)
	}
	ap, _ := tools["append_file"].Run(ctx, map[string]any{"path": path, "content": "!"})
	if tr, ok := ap.(*ToolResult); !ok || tr.IsError {
		t.Fatalf("append_file: %#v", ap)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "hi!" {
		t.Fatalf("content = %q", string(b))
	}
}

func TestWriteFileRejectsExistingUnlessOverwrite(t *testing.T) {
	ws := t.TempDir()
	a := testAgent(ws)
	tools := BuildTools(a, nil)
	ctx := context.Background()
	path := filepath.Join(ws, "a.txt")
	_, _ = tools["write_file"].Run(ctx, map[string]any{"path": path, "content": "one"})
	out, _ := tools["write_file"].Run(ctx, map[string]any{"path": path, "content": "two"})
	if tr, ok := out.(*ToolResult); !ok || !tr.IsError {
		t.Fatalf("expected error, got %#v", out)
	}
	out2, _ := tools["write_file"].Run(ctx, map[string]any{"path": path, "content": "two", "overwrite": true})
	if tr, ok := out2.(*ToolResult); !ok || tr.IsError {
		t.Fatalf("overwrite should succeed, got %#v", out2)
	}
}
