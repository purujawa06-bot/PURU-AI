package memory

import (
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

func TestCheckpointRoundTrip(t *testing.T) {
	summary := "## Objective\n- test\n"
	msg := CheckpointMessage(summary)
	if msg == nil || !IsCheckpoint(msg) {
		t.Fatalf("expected checkpoint message, got %+v", msg)
	}
	got := CheckpointSummary([]*messages.Message{msg})
	if strings.TrimSpace(got) != strings.TrimSpace(summary) {
		t.Fatalf("summary=%q", got)
	}
}

func TestEnsureCheckpointMigratesFallback(t *testing.T) {
	h := []*messages.Message{{Role: "user", Content: []byte(`"hi"`)}}
	out := EnsureCheckpoint(h, "## Objective\n- migrated\n")
	if !IsCheckpoint(out[0]) {
		t.Fatalf("first message should be checkpoint: %+v", out[0])
	}
	if len(out) != 2 {
		t.Fatalf("len=%d", len(out))
	}
}

func TestWithoutCheckpoint(t *testing.T) {
	cp := CheckpointMessage("## Objective\n- x\n")
	h := []*messages.Message{cp, {Role: "user", Content: []byte(`"hi"`)}}
	out := WithoutCheckpoint(h)
	if len(out) != 1 || IsCheckpoint(out[0]) {
		t.Fatalf("unexpected: %+v", out)
	}
}
