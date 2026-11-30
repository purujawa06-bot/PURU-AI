package ai

import "testing"

func TestInjectedUserPromptQueue(t *testing.T) {
	pendingPromptMu.Lock()
	pendingPrompts = map[int64][]string{}
	pendingPromptMu.Unlock()

	EnqueueInjectedUserPrompt(7, "pertama")
	EnqueueInjectedUserPrompt(7, "kedua")

	got := DrainInjectedUserPrompts(7)
	if len(got) != 2 || got[0] != "pertama" || got[1] != "kedua" {
		t.Fatalf("unexpected drained prompts: %#v", got)
	}
	if got2 := DrainInjectedUserPrompts(7); len(got2) != 0 {
		t.Fatalf("queue should be empty: %#v", got2)
	}
}
