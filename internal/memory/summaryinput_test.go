package memory

import (
	"encoding/json"
	"strings"
	"testing"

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

func TestSummaryFromMarkdown(t *testing.T) {
	out := "Sure! Here is the checkpoint:\n# START\n## Objective\n- Fix compact mixing\n## Next Move\n- Ship it\n## Work State\n### Active\n- editing parser\n### Completed\n- prompt updated\n## Relevant Files\n- internal/memory/memory.go: prompt\n# END\nHope that helps!"
	norm, ok := summaryFromMarkdown(out)
	if !ok {
		t.Fatalf("marked markdown should parse: %q", out)
	}
	for _, want := range []string{"## Objective", "Fix compact mixing", "## Next Move", "Ship it", "### Active", "editing parser", "### Completed", "prompt updated", "internal/memory/memory.go"} {
		if !strings.Contains(norm, want) {
			t.Fatalf("normalized missing %q: %q", want, norm)
		}
	}
	for _, bad := range []string{"Here is the checkpoint", "Hope that helps"} {
		if strings.Contains(norm, bad) {
			t.Fatalf("content outside markers must be ignored %q: %q", bad, norm)
		}
	}
	if _, ok := summaryFromMarkdown("## Objective\n- no markers\n\n## Next Move\n- x"); ok {
		t.Fatal("summary without # START/# END markers must be rejected")
	}
	if _, ok := summaryFromMarkdown("# START\nrandom text\n# END"); ok {
		t.Fatal("marked content with no recognized sections must be rejected")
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
