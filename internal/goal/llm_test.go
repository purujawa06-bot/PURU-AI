package goal

import (
	"context"
	"fmt"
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

func TestFormatTranscriptTruncatesHead(t *testing.T) {
	msgs := make([]*messages.Message, 0, 20)
	for i := 0; i < 20; i++ {
		m := &messages.Message{Role: "assistant"}
		messages.SetContentString(m, strings.Repeat("x", 400)+fmt.Sprintf(" marker-%d ", i))
		msgs = append(msgs, m)
	}
	got := FormatTranscript(msgs)
	if !strings.HasPrefix(got, "...[truncated]") {
		t.Fatalf("expected head truncation, got prefix %q", got[:40])
	}
	if len([]rune(got)) > maxClassifierTranscriptRunes+40 {
		t.Fatalf("transcript too large: %d", len([]rune(got)))
	}
	if !strings.Contains(got, "marker-19") {
		t.Fatalf("expected tail preserved: %q", got[len(got)-80:])
	}
}

func TestFormatTranscriptSkipsEmpty(t *testing.T) {
	got := FormatTranscript([]*messages.Message{nil, {Role: "assistant"}})
	if got != "" {
		t.Fatalf("expected empty, got %q", got)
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
	m := &fakeModel{resp: `{"verdict":"continue","reason":"no evidence","next_step":"show output"}`}
	res, err := JudgeEvidence(context.Background(), m, "Install the thing", "(none)", "assistant: done", "All done", true)
	if err != nil {
		t.Fatalf("JudgeEvidence: %v", err)
	}
	if res.Verdict != "continue" {
		t.Fatalf("verdict=%q", res.Verdict)
	}
	for _, want := range []string{"claiming the goal is met is not evidence", "When in doubt, answer \"continue\"", "Slow progress is not a blocker"} {
		if !strings.Contains(m.lastText, want) {
			t.Fatalf("evidence prompt missing %q:\n%s", want, m.lastText)
		}
	}
	if strings.Contains(m.lastText, "primary source of truth") {
		t.Fatalf("evidence prompt must not contain trust-final rule:\n%s", m.lastText)
	}
}

func TestJudgeWrapperTrustsFinalAnswer(t *testing.T) {
	m := &fakeModel{resp: `{"verdict":"done","reason":"answered"}`}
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

func TestClassifyNoneForSmallTalk(t *testing.T) {
	m := &fakeModel{resp: `{"action":"none","reason":"small talk"}`}
	res, err := Classify(context.Background(), m, "", "none", "apa kabar", "")
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if res.Action != "none" || res.Objective != "" {
		t.Fatalf("res=%+v", res)
	}
	if !strings.Contains(m.lastText, `"none"`) {
		t.Fatalf("prompt missing none action:\n%s", m.lastText)
	}
	if strings.Contains(m.lastText, "Small talk and short questions are still goals") {
		t.Fatalf("prompt still contains old small-talk rule:\n%s", m.lastText)
	}
}

func TestClassifyKeepWithoutCurrentBecomesNone(t *testing.T) {
	m := &fakeModel{resp: `{"action":"keep","objective":"Invented goal","reason":"x"}`}
	res, err := Classify(context.Background(), m, "", "none", "lanjutkan", "")
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if res.Action != "none" || res.Objective != "" {
		t.Fatalf("res=%+v", res)
	}
}

func TestClassifyEmptyObjectiveWithoutCurrentBecomesNone(t *testing.T) {
	m := &fakeModel{resp: `{"action":"new","reason":"x"}`}
	res, err := Classify(context.Background(), m, "", "none", "halo", "")
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if res.Action != "none" || res.Objective != "" {
		t.Fatalf("res=%+v", res)
	}
}

func TestParseClassifyAcceptsNone(t *testing.T) {
	res, ok := ParseClassify(`{"action":"none","reason":"one-shot"}`)
	if !ok || res.Action != "none" {
		t.Fatalf("res=%+v ok=%v", res, ok)
	}
}

func TestClassifyIncludesConversation(t *testing.T) {
	m := &fakeModel{resp: `{"action":"new","objective":"Send the On My Way song list to this chat","reason":"context"}`}
	res, err := Classify(context.Background(), m, "", "none", "kirim ke sini", "assistant: 1. Alan Walker - On My Way\nuser: kirim ke sini")
	if err != nil {
		t.Fatalf("Classify: %v", err)
	}
	if res.Action != "new" {
		t.Fatalf("action=%q", res.Action)
	}
	if !strings.Contains(m.lastText, "<conversation>") || !strings.Contains(m.lastText, "Alan Walker - On My Way") {
		t.Fatalf("prompt missing conversation:\n%s", m.lastText)
	}
	if !strings.Contains(m.lastText, "resolve vague or context-dependent messages") {
		t.Fatalf("prompt missing disambiguation rule:\n%s", m.lastText)
	}
}
