package ai

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

func testAgent(ws string) *Agent {
	return &Agent{Config: &config.Config{Workspace: ws, RestrictWorkspace: true}}
}

func resultMap(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("expected map[string]any, got %T: %#v", v, v)
	}
	return m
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
		if _, ok := tool.Parameters["properties"].(map[string]any); !ok {
			t.Errorf("%s: properties missing (schema: %v)", name, tool.Parameters)
		}
	}
	for _, fn := range toFunctionDefinitions(tools) {
		params, ok := fn.Parameters.(map[string]any)
		if !ok || params == nil {
			t.Errorf("function %s: parameters = %v, want object", fn.Name, fn.Parameters)
			continue
		}
		if _, ok := params["properties"].(map[string]any); !ok {
			t.Errorf("function %s: properties nil", fn.Name)
		}
	}
}

func TestToolCount(t *testing.T) {
	tools := BuildTools(testAgent(t.TempDir()), nil)
	if len(tools) != 13 {
		t.Fatalf("tools = %d, want exactly 13 (web_search opt-in)", len(tools))
	}
	for _, n := range []string{"read_file", "read_image", "write_file", "list_dir", "edit_file", "append_file", "grep", "run_shell_command", "telegram_sendfile", "telegram_getuser", "get_env", "web_fetch", "manage_schedule"} {
		if tools[n] == nil {
			t.Fatalf("tool %s missing", n)
		}
	}
	for _, removed := range []string{"use_skill", "stop_skill"} {
		if tools[removed] != nil {
			t.Fatalf("tool %s must be removed", removed)
		}
	}
	if tools["web_search"] != nil {
		t.Fatalf("web_search must be absent by default (opt-in via web_search.aistudio)")
	}
	searchAgent := testAgent(t.TempDir())
	searchAgent.Config.WebSearch.AIStudio.Active = true
	searchAgent.Config.WebSearch.AIStudio.Model = "gemini-2.5-flash"
	searchAgent.Config.WebSearch.AIStudio.APIKey = "test-key"
	enabled := BuildTools(searchAgent, nil)
	if len(enabled) != 14 {
		t.Fatalf("enabled tools = %d, want 14", len(enabled))
	}
	if enabled["web_search"] == nil {
		t.Fatalf("web_search missing when aistudio active")
	}
}

func TestPicoclawParamDeclarations(t *testing.T) {
	tools := BuildTools(testAgent(t.TempDir()), nil)
	want := map[string][]string{
		"read_file":         {"path", "start_line", "length"},
		"write_file":        {"path", "content", "overwrite"},
		"list_dir":          {"path"},
		"edit_file":         {"path", "old_string", "new_string"},
		"grep":              {"pattern", "path", "include", "literal", "case_sensitive", "limit"},
		"append_file":       {"path", "content"},
		"run_shell_command": {"action", "command", "sessionId", "background", "cwd", "timeout"},
	}
	wantRequired := map[string][]string{
		"read_file":         {"path"},
		"write_file":        {"path", "content"},
		"list_dir":          {"path"},
		"edit_file":         {"path", "old_string", "new_string"},
		"grep":              {"pattern"},
		"append_file":       {"path", "content"},
		"run_shell_command": {"action"},
	}
	for name, props := range want {
		params, _ := tools[name].Parameters["properties"].(map[string]any)
		for _, p := range props {
			if params[p] == nil {
				t.Errorf("%s: param %s missing", name, p)
			}
		}
		req, _ := tools[name].Parameters["required"].([]string)
		gotReq := map[string]bool{}
		for _, r := range req {
			gotReq[r] = true
		}
		for _, r := range wantRequired[name] {
			if !gotReq[r] {
				t.Errorf("%s: required %s missing (got %v)", name, r, req)
			}
		}
		if len(req) != len(wantRequired[name]) {
			t.Errorf("%s: required = %v, want %v", name, req, wantRequired[name])
		}
	}
}

func TestWorkspaceJail(t *testing.T) {
	ws := t.TempDir()
	a := testAgent(ws)
	tools := BuildTools(a, nil)
	ctx := context.Background()

	if _, err := resolvePath(ws, true, "../escape.txt"); err == nil {
		t.Errorf("expected ../ escape rejected")
	}
	if _, err := resolvePath(ws, true, "/etc/passwd"); err == nil {
		if runtime.GOOS != "windows" {
			t.Errorf("expected absolute outside rejected")
		}
	}
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "sub", "a.txt"), []byte("halo"), 0o644); err != nil {
		t.Fatal(err)
	}
	er, _ := tools["edit_file"].Run(ctx, map[string]any{"path": filepath.Join(ws, "sub", "a.txt"), "old_string": "halo", "new_string": "hai"})
	m := resultMap(t, er)
	if m["ok"] != true || m["path"] != filepath.Join(ws, "sub", "a.txt") {
		t.Fatalf("edit failed: %v", er)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "sub", "a.txt")); string(b) != "hai" {
		t.Fatalf("edit mismatch: %q", b)
	}

	if err := os.WriteFile(filepath.Join(ws, "fuzzy.txt"), []byte("line1\n  line2  \nline3"), 0o644); err != nil {
		t.Fatal(err)
	}
	er, _ = tools["edit_file"].Run(ctx, map[string]any{"path": filepath.Join(ws, "fuzzy.txt"), "old_string": "line1\nline2", "new_string": "replaced"})
	if resultMap(t, er)["ok"] != true {
		t.Fatalf("fuzzy edit failed: %v", er)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "fuzzy.txt")); !strings.HasPrefix(string(b), "replaced\nline3") {
		t.Fatalf("fuzzy result mismatch: %q", b)
	}

	wo, _ := tools["edit_file"].Run(ctx, map[string]any{"path": filepath.Join(ws, "..", "out.txt"), "old_string": "x", "new_string": "y"})
	if resultMap(t, wo)["ok"] != false {
		t.Fatalf("escape edit must fail: %v", wo)
	}
}

func TestGrepTool(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "sub", "a.go"), []byte("package x\nfunc Hello() {}\nHELLO\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "sub", "b.txt"), []byte("hello text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tools := BuildTools(testAgent(ws), nil)
	ctx := context.Background()

	// Case-insensitive + include glob: only a.go matches, lines 2 and 3.
	res, _ := tools["grep"].Run(ctx, map[string]any{
		"pattern": "hello", "path": ws, "include": "*.go", "case_sensitive": false,
	})
	m := resultMap(t, res)
	if m["ok"] != true {
		t.Fatalf("grep failed: %v", res)
	}
	if m["total"] != 2 {
		t.Fatalf("grep total = %v, want 2 (%v)", m["total"], res)
	}
	matches, _ := m["matches"].([]map[string]any)
	if len(matches) != 2 || matches[0]["line"] != 2 || !strings.HasSuffix(matches[0]["path"].(string), "a.go") {
		t.Fatalf("grep first match = %v", matches)
	}

	// Literal mode treats regex metacharacters as text.
	res, _ = tools["grep"].Run(ctx, map[string]any{
		"pattern": "func Hello() {}", "path": ws, "literal": true,
	})
	if m := resultMap(t, res); m["ok"] != true || m["total"] != 1 {
		t.Fatalf("literal grep = %v", res)
	}

	// Invalid regex and outside-workspace paths fail closed.
	res, _ = tools["grep"].Run(ctx, map[string]any{"pattern": "[", "path": ws})
	if resultMap(t, res)["ok"] != false {
		t.Fatalf("invalid regex must fail: %v", res)
	}
	res, _ = tools["grep"].Run(ctx, map[string]any{"pattern": "x", "path": "/etc"})
	if resultMap(t, res)["ok"] != false {
		t.Fatalf("outside-workspace grep must fail: %v", res)
	}
}

func TestClampTimeout(t *testing.T) {
	if got := clampTimeout(nil); got != defaultExecTimeoutSec {
		t.Errorf("nil -> %d, want %d", got, defaultExecTimeoutSec)
	}
	if got := clampTimeout(0); got != defaultExecTimeoutSec {
		t.Errorf("0 -> %d, want default", got)
	}
	if got := clampTimeout(9999); got != maxExecTimeoutSec {
		t.Errorf("huge -> %d, want max %d", got, maxExecTimeoutSec)
	}
	if got := clampTimeout(5); got != 5 {
		t.Errorf("5 -> %d", got)
	}
}

func TestExecSuccess(t *testing.T) {
	res, _ := runExec(context.Background(), t.TempDir(), "echo hi", 10, 256, false, ExecOwner{})
	m := res.(execResult)
	if !m.Ok || m.ExitCode != 0 {
		t.Fatalf("echo failed: %+v", res)
	}
}

func TestExecTimeoutKills(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sleep-based timeout test unix-only")
	}
	res, _ := runExec(context.Background(), t.TempDir(), "sleep 10", 1, 256, false, ExecOwner{})
	m := res.(execResult)
	if !m.TimedOut {
		t.Fatalf("expected timeout, got %+v", res)
	}
}

func TestExecWorkdirJailed(t *testing.T) {
	ws := t.TempDir()
	a := testAgent(ws)
	tools := BuildTools(a, nil)
	out, _ := tools["run_shell_command"].Run(context.Background(), map[string]any{"action": "run", "command": "echo hi", "cwd": ".."})
	if resultMap(t, out)["ok"] != false {
		t.Fatalf("run_shell_command cwd escape must fail: %v", out)
	}
}

func TestExecRejectsUnknownAction(t *testing.T) {
	tools := BuildTools(testAgent(t.TempDir()), nil)
	out, _ := tools["run_shell_command"].Run(context.Background(), map[string]any{"action": "invalid"})
	if resultMap(t, out)["ok"] != false {
		t.Fatalf("run_shell_command unknown action must fail: %v", out)
	}
}

func TestExecBackgroundSessions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("background session timing unix-behavior check")
	}
	tools := BuildTools(testAgent(t.TempDir()), nil)
	ctx := context.Background()
	out, _ := tools["run_shell_command"].Run(ctx, map[string]any{"action": "run", "command": "sleep 5", "background": true, "timeout": 30})
	m := resultMap(t, out)
	sid, _ := m["sessionId"].(string)
	if m["ok"] != true || sid == "" {
		t.Fatalf("background run must return sessionId: %v", out)
	}
	lst, _ := tools["run_shell_command"].Run(ctx, map[string]any{"action": "list"})
	lm := resultMap(t, lst)
	sessions, _ := lm["sessions"].([]map[string]any)
	found := false
	for _, s := range sessions {
		if s["sessionId"] == sid {
			found = true
		}
	}
	if !found {
		t.Fatalf("session %s missing from list: %v", sid, lst)
	}
	p, _ := tools["run_shell_command"].Run(ctx, map[string]any{"action": "poll", "sessionId": sid})
	if resultMap(t, p)["sessionId"] != sid {
		t.Fatalf("poll must return session: %v", p)
	}
	r, _ := tools["run_shell_command"].Run(ctx, map[string]any{"action": "read", "sessionId": sid})
	if resultMap(t, r)["sessionId"] != sid {
		t.Fatalf("read must return session output: %v", r)
	}
	k, _ := tools["run_shell_command"].Run(ctx, map[string]any{"action": "kill", "sessionId": sid})
	if resultMap(t, k)["sessionId"] != sid {
		t.Fatalf("kill must confirm session: %v", k)
	}
	bad, _ := tools["run_shell_command"].Run(ctx, map[string]any{"action": "poll", "sessionId": "nope"})
	if resultMap(t, bad)["ok"] != false {
		t.Fatalf("poll unknown session must error: %v", bad)
	}
}

func TestStructuredFileToolResponses(t *testing.T) {
	ws := t.TempDir()
	tools := BuildTools(testAgent(ws), nil)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(ws, "r.txt"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := resultMap(t, mustRunTool(t, tools, ctx, "read_file", map[string]any{"path": filepath.Join(ws, "r.txt")}))
	if r["ok"] != true || r["content"] != "1|abc" {
		t.Fatalf("read_file = %v", r)
	}
	w := resultMap(t, mustRunTool(t, tools, ctx, "write_file", map[string]any{"path": filepath.Join(ws, "w.txt"), "content": "x"}))
	if w["ok"] != true || w["path"] != filepath.Join(ws, "w.txt") {
		t.Fatalf("write_file = %v", w)
	}
	w2 := resultMap(t, mustRunTool(t, tools, ctx, "write_file", map[string]any{"path": filepath.Join(ws, "w.txt"), "content": "y"}))
	if w2["ok"] != false {
		t.Fatalf("write without overwrite must error: %v", w2)
	}
	l := resultMap(t, mustRunTool(t, tools, ctx, "list_dir", map[string]any{"path": ws}))
	if l["ok"] != true {
		t.Fatalf("list_dir = %v", l)
	}
	entries, _ := l["entries"].([]map[string]any)
	found := false
	for _, e := range entries {
		if e["name"] == "w.txt" && e["type"] == "file" {
			found = true
		}
	}
	if !found {
		t.Fatalf("list_dir missing w.txt: %v", l)
	}
	e := resultMap(t, mustRunTool(t, tools, ctx, "edit_file", map[string]any{"path": filepath.Join(ws, "w.txt"), "old_string": "x", "new_string": "y"}))
	if e["ok"] != true {
		t.Fatalf("edit_file = %v", e)
	}
	a := resultMap(t, mustRunTool(t, tools, ctx, "append_file", map[string]any{"path": filepath.Join(ws, "w.txt"), "content": "z"}))
	if a["ok"] != true {
		t.Fatalf("append_file = %v", a)
	}
}

func mustRunTool(t *testing.T, tools map[string]*Tool, ctx context.Context, name string, args map[string]any) any {
	t.Helper()
	tool := tools[name]
	if tool == nil {
		t.Fatalf("tool %s missing", name)
	}
	v, err := tool.Run(ctx, args)
	if err != nil {
		t.Fatalf("tool %s returned err: %v", name, err)
	}
	return v
}

func TestCappedWriterTruncates(t *testing.T) {
	w := &cappedWriter{max: 100}
	if _, err := w.Write([]byte(strings.Repeat("abcdef", 50))); err != nil {
		t.Fatal(err)
	}
	s := w.String()
	if len(s) > 100+64 {
		t.Fatalf("buffer bocor: %d bytes", len(s))
	}
	if !strings.Contains(s, "[truncated") {
		t.Fatalf("kelebihan harus ditandai truncated")
	}
	w2 := &cappedWriter{max: 100}
	if _, err := w2.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	if w2.String() != "ok" {
		t.Fatalf("output pas tidak boleh ditandai: %q", w2.String())
	}
}

func TestClampMemMB(t *testing.T) {
	if got := clampMemMB(0); got != defaultExecMemMB {
		t.Errorf("0 -> %d, want default %d", got, defaultExecMemMB)
	}
	if got := clampMemMB(-5); got != defaultExecMemMB {
		t.Errorf("negatif -> %d, want default", got)
	}
	if got := clampMemMB(32); got != minExecMemMB {
		t.Errorf("32 -> %d, want min %d", got, minExecMemMB)
	}
	if got := clampMemMB(512); got != 512 {
		t.Errorf("512 -> %d", got)
	}
}

func TestEditSingle(t *testing.T) {
	ws := t.TempDir()
	tools := BuildTools(testAgent(ws), nil)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(ws, "a.txt"), []byte("l1\nl2\nl3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := resultMap(t, mustRunTool(t, tools, ctx, "edit_file", map[string]any{"path": filepath.Join(ws, "a.txt"), "old_string": "l2", "new_string": "L2"}))
	if r["ok"] != true {
		t.Fatalf("edit: %v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(ws, "a.txt")); string(b) != "l1\nL2\nl3\n" {
		t.Fatalf("mismatch: %q", b)
	}
	if err := os.WriteFile(filepath.Join(ws, "b.txt"), []byte("x\nx\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r = resultMap(t, mustRunTool(t, tools, ctx, "edit_file", map[string]any{"path": filepath.Join(ws, "b.txt"), "old_string": "x", "new_string": "y"}))
	if r["ok"] != false {
		t.Fatalf("ambiguous must fail: %v", r)
	}
	r = resultMap(t, mustRunTool(t, tools, ctx, "edit_file", map[string]any{"path": filepath.Join(ws, "a.txt"), "old_string": "nope", "new_string": "y"}))
	if r["ok"] != false {
		t.Fatalf("missing must fail: %v", r)
	}
	r = resultMap(t, mustRunTool(t, tools, ctx, "edit_file", map[string]any{"path": filepath.Join(ws, "..", "x.txt"), "old_string": "x", "new_string": "y"}))
	if r["ok"] != false {
		t.Fatalf("escape must fail: %v", r)
	}
	r = resultMap(t, mustRunTool(t, tools, ctx, "edit_file", map[string]any{"path": filepath.Join(ws, "a.txt"), "old_string": "", "new_string": "y"}))
	if r["ok"] != false {
		t.Fatalf("empty old_string must fail: %v", r)
	}
}
