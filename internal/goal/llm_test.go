package goal

import (
	"context"
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/tmc/langchaingo/llms"
)

func TestFormatConversationIncludesToolEvidence(t *testing.T) {
	history := []*messages.Message{
		{Role: "user", Content: []byte(`"install skill girlfriend"`)},
	}
	asst := &messages.Message{Role: "assistant"}
	messages.SetContentParts(asst, []messages.Part{
		{"type": []byte(`"text"`), "text": []byte(`"Installing skill"`)},
		{"type": []byte(`"tool-call"`), "toolName": []byte(`"list_dir"`), "toolCallId": []byte(`"c1"`), "input": []byte(`{"path":"/ws/skills/girlfriend"}`)},
	})
	tool := &messages.Message{Role: "tool"}
	messages.SetContentParts(tool, []messages.Part{
		{"type": []byte(`"tool-result"`), "toolCallId": []byte(`"c1"`), "toolName": []byte(`"list_dir"`), "output": []byte(`{"type":"text","value":"FILE: SKILL.md"}`)},
	})
	final := &messages.Message{Role: "assistant"}
	messages.SetContentString(final, "Skill Girlfriend sudah terpasang dan aktif.")

	got := FormatConversation(history, "lanjut", []*messages.Message{asst, tool, final})
	for _, want := range []string{"[tool-call] list_dir", "[tool-result list_dir] FILE: SKILL.md", "Skill Girlfriend sudah terpasang dan aktif."} {
		if !strings.Contains(got, want) {
			t.Fatalf("transcript missing %q:\n%s", want, got)
		}
	}
}

type fakeModel struct {
	resp     string
	lastText string
}

func (m *fakeModel) Call(context.Context, string, ...llms.CallOption) (string, error) {
	return m.resp, nil
}
func (m *fakeModel) GenerateContent(_ context.Context, msgs []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	var b strings.Builder
	for _, msg := range msgs {
		for _, p := range msg.Parts {
			if t, ok := p.(llms.TextContent); ok {
				b.WriteString(t.Text)
			}
		}
	}
	m.lastText = b.String()
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: m.resp}}}, nil
}

func markedVerdict(verdict, reason, nextStep string) string {
	s := "# START\n## Verdict\n" + verdict + "\n## Reason\n" + reason + "\n"
	if nextStep != "" {
		s += "## Next Step\n" + nextStep + "\n"
	}
	return s + "# END"
}

func TestClipMiddleRunesPreservesHeadAndTail(t *testing.T) {
	s := "HEADMARKER" + strings.Repeat("x", 3000) + "TAILMARKER"
	got := clipMiddleRunes(s, 1000)
	if !strings.Contains(got, "HEADMARKER") {
		t.Fatalf("head lost:\n%q", got[:80])
	}
	if !strings.Contains(got, "TAILMARKER") {
		t.Fatalf("tail lost:\n%q", got[len(got)-80:])
	}
	if !strings.Contains(got, "\n...[truncated]...\n") {
		t.Fatalf("missing middle-clip marker: %q", got)
	}
	if short := clipMiddleRunes("abc", 1000); short != "abc" {
		t.Fatalf("short string changed: %q", short)
	}
}

func TestFormatConversationMiddleClipPreservesTail(t *testing.T) {
	m := &messages.Message{Role: "assistant"}
	messages.SetContentString(m, "STARTMARKER "+strings.Repeat("y", 4000)+" ENDMARKER")
	got := FormatConversation(nil, "", []*messages.Message{m})
	if !strings.Contains(got, "STARTMARKER") || !strings.Contains(got, "ENDMARKER") {
		t.Fatalf("middle clip lost head or tail:\n%s", got)
	}
	if !strings.Contains(got, "...[truncated]...") {
		t.Fatalf("expected middle-clip marker:\n%s", got)
	}
}

func TestJudgeEvidencePromptRequiresEvidence(t *testing.T) {
	m := &fakeModel{resp: markedVerdict("continue", "no evidence", "show output")}
	res, err := JudgeEvidence(context.Background(), m, "Install the thing", "(none)", "assistant: done", "All done", true)
	if err != nil {
		t.Fatalf("JudgeEvidence: %v", err)
	}
	if res.Verdict != "continue" || res.NextStep != "show output" {
		t.Fatalf("result=%+v", res)
	}
	for _, want := range []string{"claiming the goal is met is not evidence", "When in doubt, answer \"continue\"", "Slow progress is not a blocker", "# START", "# END", "do not call tools"} {
		needle := want
		if strings.HasPrefix(want, "#") || want == "do not call tools" {
			needle = strings.ToLower(want)
		}
		if !strings.Contains(strings.ToLower(m.lastText), needle) {
			t.Fatalf("evidence prompt missing %q:\n%s", want, m.lastText)
		}
	}
	if strings.Contains(m.lastText, "primary source of truth") {
		t.Fatalf("evidence prompt must not contain trust-final rule:\n%s", m.lastText)
	}
}

func TestJudgeRejectsInvalidResponses(t *testing.T) {
	for _, resp := range []string{
		`not json`,
		"## Verdict\ncontinue\n## Reason\nno markers",
		"# START\n## Verdict\nmaybe\n## Reason\nbad\n# END",
	} {
		m := &fakeModel{resp: resp}
		if _, err := Judge(context.Background(), m, "Answer the user", "(none)", "user: hi", "Hello!"); err == nil {
			t.Fatalf("invalid judge response must error: %q", resp)
		}
	}
	// A reply with chatter outside the markers still parses.
	m := &fakeModel{resp: "Here is my verdict:\n# START\n## Verdict\ndone\n## Reason\nanswered\n# END\nThanks!"}
	res, err := Judge(context.Background(), m, "Answer the user", "(none)", "user: hi", "Hello!")
	if err != nil || res.Verdict != "done" {
		t.Fatalf("marked verdict with chatter: %+v err=%v", res, err)
	}
}

func TestParseJudgeMarkdownVariants(t *testing.T) {
	for _, body := range []string{
		"## Verdict\ncontinue\n## Reason\nmissing step\n## Next Step\nrun tests",
		"Verdict: continue\nReason: missing step\nNext Step: run tests",
		"**Verdict:** continue\n**Reason:** missing step\n**Next-Step:** run tests",
	} {
		r, ok := ParseJudge(body)
		if !ok || r.Verdict != "continue" || r.Reason != "missing step" || r.NextStep != "run tests" {
			t.Fatalf("ParseJudge(%q) = %+v, %v", body, r, ok)
		}
	}
	// Legacy JSON still parses (for callers that pass JSON directly).
	if r, ok := ParseJudge(`{"verdict":"done","reason":"ok"}`); !ok || r.Verdict != "done" {
		t.Fatalf("legacy JSON parse = %+v, %v", r, ok)
	}
}

func TestJudgeWrapperTrustsFinalAnswer(t *testing.T) {
	m := &fakeModel{resp: markedVerdict("done", "answered", "")}
	if _, err := Judge(context.Background(), m, "Answer the user", "(none)", "user: hi", "Hello!"); err != nil {
		t.Fatalf("Judge: %v", err)
	}
	for _, want := range []string{"primary source of truth", "When in doubt, return \"done\""} {
		if !strings.Contains(m.lastText, want) {
			t.Fatalf("trust-final prompt missing %q:\n%s", want, m.lastText)
		}
	}
	if strings.Contains(m.lastText, "claiming the goal is met is not evidence") {
		t.Fatalf("trust-final prompt must not contain evidence rule:\n%s", m.lastText)
	}
}
