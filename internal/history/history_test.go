package history

import (
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

func mkMsg(role, text string) *messages.Message {
	m := &messages.Message{Role: role}
	messages.SetContentString(m, text)
	return m
}

func TestSetGetClear(t *testing.T) {
	s := New(t.TempDir())
	msgs := []*messages.Message{mkMsg("user", "halo"), mkMsg("assistant", "hai")}
	if err := s.Set(1, msgs); err != nil {
		t.Fatal(err)
	}
	got := s.Get(1)
	if len(got) != 2 || got[0].Text() != "halo" {
		t.Fatalf("get mismatch: %v", got)
	}
	if err := s.Clear(1); err != nil {
		t.Fatal(err)
	}
	if got := s.Get(1); len(got) != 0 {
		t.Fatalf("expected wiped history, got %d msgs", len(got))
	}
}

func TestTokenCountGrows(t *testing.T) {
	a := []*messages.Message{mkMsg("user", "hi")}
	b := append([]*messages.Message{}, a...)
	b = append(b, mkMsg("user", "lorem ipsum dolor sit amet consectetur adipiscing elit sed do"))
	if TokenCount(b) <= TokenCount(a) {
		t.Fatalf("token count must grow with history")
	}
}

func TestKeepRecentTailCutsAtUserBoundary(t *testing.T) {
	msgs := []*messages.Message{
		mkMsg("user", "u1"), mkMsg("assistant", "a1"),
		mkMsg("user", "u2"), mkMsg("assistant", "a2"),
		mkMsg("user", "u3"), mkMsg("assistant", "a3"),
	}
	got := KeepRecentTail(msgs, 1) // tiny budget, should keep at least newest turn
	if len(got) < 2 {
		t.Fatalf("expected at least one turn, got %d", len(got))
	}
	if got[len(got)-1].Text() != "a3" {
		t.Fatalf("last message should be a3, got %q", got[len(got)-1].Text())
	}
	if !messages.IsUser(got[0]) {
		t.Fatalf("tail should start with user, got %q", got[0].Role)
	}
	all := KeepRecentTail(msgs, 100000)
	if len(all) != len(msgs) {
		t.Fatalf("large budget should keep all, got %d", len(all))
	}
}

func TestKeepRecentTailTruncatesOversizedNewestTurn(t *testing.T) {
	var msgs []*messages.Message
	msgs = append(msgs, mkMsg("user", "do the task"))
	for i := 0; i < 12; i++ {
		msgs = append(msgs, mkMsg("assistant", strings.Repeat("z", messages.MaxStoredContent)))
	}
	const budget = 512
	got := KeepRecentTail(msgs, budget)
	if len(got) == 0 {
		t.Fatalf("expected a tail")
	}
	if !messages.IsUser(got[0]) {
		t.Fatalf("tail should start with user, got %q", got[0].Role)
	}
	if n := TokenCount(got); n > budget {
		t.Fatalf("tail tokens = %d, want <= %d", n, budget)
	}
}
