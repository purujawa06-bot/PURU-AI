package goal

import (
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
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
