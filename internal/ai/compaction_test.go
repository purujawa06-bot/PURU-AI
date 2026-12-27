package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

type doneModel struct{}

func (doneModel) Call(_ context.Context, _ string, _ ...llms.CallOption) (string, error) {
	return "ok", nil
}
func (doneModel) GenerateContent(_ context.Context, _ []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "ok", StopReason: "stop"}}}, nil
}

func TestProcessMessageMidRunCompaction(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 2000, MaxIterations: 5}
	agent := &Agent{Client: doneModel{}, Config: cfg}

	compacted := 0
	opts := &ProcessOptions{ChatID: 7, TaskGoal: "halo", Compact: func(_ context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		compacted++
		// Return small history so next run can proceed if token estimate allows.
		kept := messages.KeepLastExchange(msgs)
		kept = ensureGoalInHistory(kept, "halo")
		if len(kept) == 0 {
			m := &messages.Message{Role: "user"}
			messages.SetContentString(m, "halo")
			kept = []*messages.Message{m}
		}
		return kept, nil
	}}

	bigHist := &messages.Message{Role: "assistant"}
	messages.SetContentString(bigHist, strings.Repeat("z", 20000))
	res := agent.ProcessMessage(context.Background(), "halo", []*messages.Message{bigHist}, opts)
	if compacted == 0 {
		t.Fatalf("expected mid-run compaction to be triggered")
	}
	if res == nil || strings.TrimSpace(res.Text) == "" {
		t.Fatalf("expected result, got %#v", res)
	}
}

func TestMidRunCompactionPreservesPinnedGoalAcrossMultipleCompactions(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 4000, MaxIterations: 5}
	agent := &Agent{Client: doneModel{}, Config: cfg}

	goal := "Kirim link mirror video_w6W3wIJ.mp4 ke user"
	type snap struct {
		hasGoal bool
		hasPrev bool
	}
	var snaps []snap
	compacted := 0
	opts := &ProcessOptions{ChatID: 42, TaskGoal: goal, Compact: func(_ context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		compacted++
		s := snap{}
		for _, m := range msgs {
			if m == nil {
				continue
			}
			txt := m.Text()
			if strings.Contains(txt, "PINNED USER GOAL") && strings.Contains(txt, goal) {
				s.hasGoal = true
			}
			if strings.Contains(txt, "PREVIOUS SUMMARY") {
				s.hasPrev = true
			}
		}
		snaps = append(snaps, s)
		// simulate real compact: write summary to disk (per-user dir, matching
		// LatestSummaryForUser with ChatID 42) so next iteration sees it
		summaryDir := filepath.Join(cfg.ContextDir(), "42")
		_ = os.MkdirAll(summaryDir, 0o755)
		sumName := fmt.Sprintf("2026-12-01_00-00-0%d.md", compacted)
		_ = os.WriteFile(filepath.Join(summaryDir, sumName), []byte("# goal\n"+goal+"\n# complete\n- step\n# next-move\n- lanjut\n# relevant-file\n- (none)\n"), 0o644)

		// Return large history for first 2 compactions to force another compaction,
		// then small history so run can finish.
		if compacted < 3 {
			big := &messages.Message{Role: "assistant"}
			messages.SetContentString(big, strings.Repeat("x", 24000))
			goalMsg := &messages.Message{Role: "user"}
			messages.SetContentString(goalMsg, "PINNED USER GOAL (verbatim, do not narrow):\n"+goal)
			return []*messages.Message{goalMsg, big}, nil
		}
		kept := ensureGoalInHistory(messages.KeepLastExchange(msgs), goal)
		if len(kept) == 0 {
			m := &messages.Message{Role: "user"}
			messages.SetContentString(m, goal)
			kept = []*messages.Message{m}
		}
		return kept, nil
	}}

	bigHist := &messages.Message{Role: "assistant"}
	messages.SetContentString(bigHist, strings.Repeat("z", 20000))
	res := agent.ProcessMessage(context.Background(), goal, []*messages.Message{bigHist}, opts)
	if compacted < 2 {
		t.Fatalf("expected >=2 compactions, got %d", compacted)
	}
	if res == nil || strings.TrimSpace(res.Text) == "" {
		t.Fatalf("expected result, got %#v", res)
	}
	for i, s := range snaps {
		if !s.hasGoal {
			t.Fatalf("compaction %d missing pinned goal", i+1)
		}
		if i > 0 && !s.hasPrev {
			t.Fatalf("compaction %d missing previous summary marker", i+1)
		}
	}
	// PersistHistory must keep goal
	foundGoal := false
	foundHint := false
	for _, m := range res.PersistHistory {
		if m == nil {
			continue
		}
		txt := m.Text()
		if strings.Contains(txt, goal) {
			foundGoal = true
		}
		if strings.Contains(txt, "PINNED USER GOAL") && strings.Contains(txt, goal) {
			foundHint = true
		}
	}
	if !foundGoal {
		t.Fatalf("PersistHistory missing goal: %#v", res.PersistHistory)
	}
	if !foundHint {
		t.Fatalf("PersistHistory missing pinned goal hint: %#v", res.PersistHistory)
	}
}

func TestCompactMessagesForSummaryPreservesToolParts(t *testing.T) {
	h := []*messages.Message{{Role: "user"}}
	messages.SetContentString(h[0], "hi")
	resp := []*messages.Message{{Role: "assistant"}}
	messages.SetContentParts(resp[0], []messages.Part{
		{"type": json.RawMessage(`"text"`), "text": json.RawMessage(`"working"`)},
		{"type": json.RawMessage(`"tool-call"`), "toolCallId": json.RawMessage(`"tc1"`), "toolName": json.RawMessage(`"exec"`), "input": json.RawMessage(`{"command":"ls"}`)},
	})
	tool := &messages.Message{Role: "tool"}
	messages.SetContentParts(tool, []messages.Part{
		{"type": json.RawMessage(`"tool-result"`), "toolCallId": json.RawMessage(`"tc1"`), "toolName": json.RawMessage(`"exec"`), "output": json.RawMessage(`{"type":"text","value":"file.txt ...[truncated]"}`)},
	})
	resp = append(resp, tool)
	injected := []string{"extra"}
	out := compactMessagesForSummary(h, "task", "goal asli", "summary lama", injected, resp)
	// goal + prev summary + history + user + injected + assistant + tool
	if len(out) != 7 {
		t.Fatalf("len=%d %#v", len(out), out)
	}
	if !strings.Contains(out[0].Text(), "PINNED USER GOAL") || !strings.Contains(out[0].Text(), "goal asli") {
		t.Fatalf("goal missing: %#v", out[0])
	}
	if !strings.Contains(out[1].Text(), "PREVIOUS SUMMARY") || !strings.Contains(out[1].Text(), "summary lama") {
		t.Fatalf("prev summary missing: %#v", out[1])
	}
	if out[5].Role != "assistant" || strings.TrimSpace(out[5].Text()) != "working" {
		t.Fatalf("unexpected assistant msg: %#v", out[5])
	}
	// Tool evidence from the running segment must survive for the summarizer.
	parts := messages.ContentParts(out[5])
	if len(parts) != 2 || parts[1].Type() != "tool-call" || !strings.Contains(parts[1].ToolCallText(), "exec") {
		t.Fatalf("tool-call part lost: %#v", parts)
	}
	if out[6].Role != "tool" {
		t.Fatalf("tool result msg missing: %#v", out[6])
	}
	tparts := messages.ContentParts(out[6])
	if len(tparts) != 1 || !strings.Contains(tparts[0].ResultText(), "...[truncated]") {
		t.Fatalf("truncated tool result lost: %#v", tparts)
	}
}

func TestMidRunCompactionShrinksOversizedNewestTurn(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 30000, MaxIterations: 5}
	agent := &Agent{Client: doneModel{}, Config: cfg}

	compacted := 0
	opts := &ProcessOptions{ChatID: 99, TaskGoal: "task", Compact: func(_ context.Context, _ []*messages.Message) ([]*messages.Message, error) {
		compacted++
		u := &messages.Message{Role: "user"}
		messages.SetContentString(u, "keep this")
		a := &messages.Message{Role: "assistant"}
		messages.SetContentString(a, strings.Repeat("x", 300000))
		return []*messages.Message{u, a}, nil
	}}

	bigHist := &messages.Message{Role: "assistant"}
	messages.SetContentString(bigHist, strings.Repeat("z", 80000))
	res := agent.ProcessMessage(context.Background(), "task", []*messages.Message{bigHist}, opts)
	if compacted < 2 {
		t.Fatalf("expected repeated compaction with shrink, got %d", compacted)
	}
	if res == nil || strings.Contains(res.Text, "could not reduce context enough") {
		t.Fatalf("compaction should shrink instead of failing on a size ratio: %#v", res)
	}
	if strings.TrimSpace(res.Text) != "ok" {
		t.Fatalf("expected the agent to finish, got %q", res.Text)
	}
}

// Mid-run compaction without an explicit /goal goal: the summarizer
// transcript carries the full conversation (history + latest user message)
// but no pinned goal — compaction must not invent one.
func TestMidRunCompactionTranscriptHasConversationNoGoalPin(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 2000, MaxIterations: 5}
	agent := &Agent{Client: doneModel{}, Config: cfg}

	var gotTranscript []*messages.Message
	opts := &ProcessOptions{ChatID: 8, Compact: func(_ context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		if gotTranscript == nil {
			gotTranscript = append([]*messages.Message(nil), msgs...)
		}
		return ensureGoalInHistory(messages.KeepLastExchange(msgs), ""), nil
	}}

	history := []*messages.Message{{Role: "user"}, {Role: "assistant"}, {Role: "assistant"}}
	messages.SetContentString(history[0], "Cari lagu On My Way")
	messages.SetContentString(history[1], "1. Alan Walker - On My Way\n2. Sabrina Carpenter - On My Way")
	messages.SetContentString(history[2], strings.Repeat("z", 20000))
	res := agent.ProcessMessage(context.Background(), "kirim ke sini", history, opts)
	if res == nil || strings.TrimSpace(res.Text) == "" {
		t.Fatalf("expected result, got %#v", res)
	}
	if len(gotTranscript) == 0 {
		t.Fatalf("expected compaction transcript")
	}
	foundUser := false
	foundSong := false
	for _, m := range gotTranscript {
		if m == nil {
			continue
		}
		txt := m.Text()
		if strings.Contains(txt, "PINNED USER GOAL") {
			t.Fatalf("compaction must not pin a goal without /goal: %#v", m)
		}
		if m.Role == "user" && strings.Contains(txt, "kirim ke sini") {
			foundUser = true
		}
		if strings.Contains(txt, "Alan Walker - On My Way") {
			foundSong = true
		}
	}
	if !foundUser || !foundSong {
		var dump []string
		for _, m := range gotTranscript {
			if m == nil {
				dump = append(dump, "<nil>")
				continue
			}
			dump = append(dump, m.Role+":"+m.Text())
		}
		t.Fatalf("transcript missing expected content: user=%v song=%v msgs=%v", foundUser, foundSong, strings.Join(dump, " | "))
	}
}
