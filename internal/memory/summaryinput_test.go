package memory

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

type cutErr string

func (e cutErr) Error() string       { return "cut" }
func (e cutErr) PartialText() string { return string(e) }

func TestIsCutStream(t *testing.T) {
	if !isCutStream(cutErr("partial")) {
		t.Fatal("cutErr must be recognized as a cut stream")
	}
}

func TestSummaryFromToolArgs(t *testing.T) {
	args := `{"objective":"Fix compact mixing","next_move":"Ship it","active":"editing parser","completed":"prompt updated","relevant_files":"- internal/memory/memory.go: prompt"}`
	norm, ok := summaryFromToolArgs(args)
	if !ok {
		t.Fatalf("tool args should parse: %q", args)
	}
	for _, want := range []string{"## Objective", "Fix compact mixing", "## Next Move", "Ship it", "### Active", "editing parser", "### Completed", "prompt updated", "internal/memory/memory.go"} {
		if !strings.Contains(norm, want) {
			t.Fatalf("normalized missing %q: %q", want, norm)
		}
	}
	if _, ok := summaryFromToolArgs("not json"); ok {
		t.Fatal("invalid JSON must not be accepted as summary")
	}
	if _, ok := summaryFromToolArgs(`{"objective":"  "}`); ok {
		t.Fatal("all-empty tool args must not be accepted as summary")
	}
}

func TestToolCallArgumentsRequiresSubmitSummary(t *testing.T) {
	textOnly := &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "## Objective\n- prose only"}}}
	if _, ok := toolCallArguments(textOnly, summaryToolName); ok {
		t.Fatal("prose without a tool call must be rejected")
	}
	other := &llms.ContentResponse{Choices: []*llms.ContentChoice{{
		ToolCalls: []llms.ToolCall{{Type: "function", FunctionCall: &llms.FunctionCall{Name: "other_tool", Arguments: `{"objective":"x"}`}}},
	}}}
	if _, ok := toolCallArguments(other, summaryToolName); ok {
		t.Fatal("a different tool call must be rejected")
	}
	right := &llms.ContentResponse{Choices: []*llms.ContentChoice{{
		ToolCalls: []llms.ToolCall{{Type: "function", FunctionCall: &llms.FunctionCall{Name: "submit_summary", Arguments: `{"objective":"x"}`}}},
	}}}
	args, ok := toolCallArguments(right, summaryToolName)
	if !ok || args != `{"objective":"x"}` {
		t.Fatalf("args = %q %v, want submit_summary arguments", args, ok)
	}
}

func TestStripWorkspaceDocsAndFocus(t *testing.T) {
	m := New(t.TempDir())
	j := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	call := &messages.Message{Role: "assistant"}
	messages.SetContentParts(call, []messages.Part{{"type": j("tool-call"), "toolCallId": j("1"), "toolName": j("read_file"), "input": j(map[string]string{"path": workspace.SoulPath(m.Workspace)})}})
	res := &messages.Message{Role: "tool"}
	messages.SetContentParts(res, []messages.Part{{"type": j("tool-result"), "toolCallId": j("1"), "output": j(map[string]any{"type": "text", "value": "SECRET-SOUL"})}})
	got := m.stripWorkspaceDocs([]*messages.Message{call, res})
	if strings.Contains(messages.ContentParts(got[1])[0].ResultText(), "SECRET") {
		t.Fatal("workspace doc not stripped")
	}
	if !strings.Contains(messages.ContentParts(res)[0].ResultText(), "SECRET") {
		t.Fatal("original mutated")
	}

	msgs := []*messages.Message{textMsg("user", "OLD "+strings.Repeat("kata ", 400)), textMsg("user", "TASK"), textMsg("assistant", strings.Repeat("lama ", 400)), textMsg("assistant", "NEWEST")}
	var all string
	for _, x := range focusRecent(msgs, 100) {
		all += x.Text()
	}
	if !strings.Contains(all, "TASK") || !strings.Contains(all, "NEWEST") || strings.Contains(all, "OLD") {
		t.Fatalf("focus = %q", all)
	}
}
