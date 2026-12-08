package memory

import (
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

func TestBuildTranscriptOmitGoal(t *testing.T) {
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

	noGoal := BuildTranscript(TranscriptInput{
		OmitGoal:    true,
		Goal:        "real goal",
		UserMessage: "kirim ke sini",
		History:     h,
		Response:    resp,
	})
	for _, m := range noGoal {
		if m != nil && strings.Contains(m.Text(), "PINNED USER GOAL") {
			t.Fatalf("unexpected pinned goal in classifier transcript: %#v", m)
		}
	}
	if len(noGoal) < 2 {
		t.Fatalf("expected history+user messages, got %#v", noGoal)
	}
}

func TestBuildTranscriptKeepsPrevSummaryWhenOmitGoal(t *testing.T) {
	out := BuildTranscript(TranscriptInput{
		OmitGoal:    true,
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
