package memory

import (
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

func TestBuildTranscriptPinsExplicitGoalOnly(t *testing.T) {
	h := []*messages.Message{{Role: "user"}}
	messages.SetContentString(h[0], "history")
	resp := []*messages.Message{{Role: "assistant"}}
	messages.SetContentString(resp[0], "answer")

	withGoal := BuildTranscript(TranscriptInput{
		Goal:        "real goal",
		UserMessage: "kirim ke sini",
		History:     h,
		Response:    resp,
	})
	if len(withGoal) == 0 || !strings.Contains(withGoal[0].Text(), PinnedGoalPrefix) {
		t.Fatalf("expected pinned goal, got %#v", withGoal)
	}

	// Without an explicit /goal goal the latest prompt is NOT pinned as a
	// goal; it travels as a normal user message for the summarizer to
	// interpret against the previous summary and conversation.
	noGoal := BuildTranscript(TranscriptInput{
		UserMessage: "kirim ke sini",
		History:     h,
		Response:    resp,
	})
	for _, m := range noGoal {
		if m != nil && strings.Contains(m.Text(), "PINNED USER GOAL") {
			t.Fatalf("unexpected pinned goal without /goal: %#v", m)
		}
	}
	foundUser := false
	for _, m := range noGoal {
		if m.Role == "user" && strings.Contains(m.Text(), "kirim ke sini") {
			foundUser = true
		}
	}
	if !foundUser {
		t.Fatalf("latest user message missing from transcript without goal: %#v", noGoal)
	}
	if len(noGoal) < 3 {
		t.Fatalf("expected history+user+response messages, got %#v", noGoal)
	}
}

func TestBuildTranscriptKeepsPrevSummaryWithoutGoal(t *testing.T) {
	out := BuildTranscript(TranscriptInput{
		PrevSummary: "summary lama",
		UserMessage: "kirim ke sini",
	})
	if len(out) != 2 {
		t.Fatalf("len=%d %#v", len(out), out)
	}
	if !strings.Contains(out[0].Text(), PreviousSummaryPrefix) || !strings.Contains(out[0].Text(), "summary lama") {
		t.Fatalf("missing prev summary: %#v", out[0])
	}
	if strings.TrimSpace(out[1].Text()) != "kirim ke sini" {
		t.Fatalf("missing user message: %#v", out[1])
	}
}

// The in-flight response segment must reach the summarizer with its
// tool-call/tool-result parts intact (including truncated results), not
// stripped down to assistant plain text.
func TestBuildTranscriptPreservesResponseToolParts(t *testing.T) {
	assistant := &messages.Message{Role: "assistant"}
	messages.SetContentParts(assistant, []messages.Part{
		{"type": []byte(`"text"`), "text": []byte(`"working"`)},
		{"type": []byte(`"tool-call"`), "toolCallId": []byte(`"tc1"`), "toolName": []byte(`"read_file"`), "input": []byte(`{"path":"a.txt"}`)},
	})
	tool := &messages.Message{Role: "tool"}
	messages.SetContentParts(tool, []messages.Part{
		{"type": []byte(`"tool-result"`), "toolCallId": []byte(`"tc1"`), "toolName": []byte(`"read_file"`), "output": []byte(`{"type":"text","value":"isi file ...[truncated]"}`)},
	})

	out := BuildTranscript(TranscriptInput{
		UserMessage: "baca file itu",
		Response:    []*messages.Message{assistant, tool},
	})
	var sawCall, sawResult bool
	for _, m := range out {
		for _, p := range messages.ContentParts(m) {
			if p.Type() == "tool-call" && strings.Contains(p.ToolCallText(), "read_file") {
				sawCall = true
			}
			if p.Type() == "tool-result" && strings.Contains(p.ResultText(), "...[truncated]") {
				sawResult = true
			}
		}
	}
	if !sawCall || !sawResult {
		t.Fatalf("response tool parts lost: call=%v result=%v out=%#v", sawCall, sawResult, out)
	}
}
