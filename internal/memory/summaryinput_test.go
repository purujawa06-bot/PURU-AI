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

func TestSalvageSummary(t *testing.T) {
	if got, ok := salvageSummary(cutErr("## Objective\n- a\n## Next Move\n1. b\n## Work State\n- half")); !ok || strings.Contains(got, "half") {
		t.Fatalf("salvage = %q %v", got, ok)
	}
	if _, ok := salvageSummary(cutErr("## Objective\n- a\n## Next Move\n1. ha")); ok {
		t.Fatal("incomplete Next Move must be rejected")
	}
	// XML: a following element proves <next_move> was fully received; the
	// unclosed trailing element is dropped.
	got, ok := salvageSummary(cutErr("<summary><objective>Fix compact</objective><next_move>Ship it</next_move><work_state><active>half"))
	if !ok || !strings.Contains(got, "Fix compact") || !strings.Contains(got, "Ship it") || strings.Contains(got, "half") {
		t.Fatalf("xml salvage = %q %v", got, ok)
	}
	if _, ok := salvageSummary(cutErr("<summary><objective>Fix compact</objective><next_move>Shi")); ok {
		t.Fatal("incomplete XML next_move must be rejected")
	}
}

func TestParseXMLSummaryDiscardsMixedAnswer(t *testing.T) {
	out := "Sure! Here is the answer you asked for.\n<summary><objective>Fix compact mixing</objective><next_move>Ship it</next_move><work_state><active>editing parser</active><completed>prompt updated</completed></work_state><relevant_files>- internal/memory/memory.go: prompt</relevant_files></summary>\nHope that helps!"
	norm, ok := parseXMLSummary(out)
	if !ok {
		t.Fatalf("xml summary should parse: %q", out)
	}
	for _, want := range []string{"## Objective", "Fix compact mixing", "## Next Move", "Ship it", "### Active", "editing parser", "### Completed", "prompt updated", "internal/memory/memory.go"} {
		if !strings.Contains(norm, want) {
			t.Fatalf("normalized missing %q: %q", want, norm)
		}
	}
	for _, bad := range []string{"Sure!", "Hope that helps"} {
		if strings.Contains(norm, bad) {
			t.Fatalf("normalized must discard mixed answer %q: %q", bad, norm)
		}
	}
	if _, ok := normalizeSummaryAny("just a chat answer, no summary"); ok {
		t.Fatal("plain answer must not be accepted as summary")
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
