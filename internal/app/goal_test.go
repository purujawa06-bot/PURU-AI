package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/goal"
	"github.com/purujawa06-bot/PURU-AI/internal/history"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

func TestGoalStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	chatID := int64(42)

	if err := saveGoal(chatID, "Ringkas website example.com"); err != nil {
		t.Fatalf("saveGoal: %v", err)
	}
	if got := loadGoal(chatID); got != "Ringkas website example.com" {
		t.Fatalf("loadGoal=%q", got)
	}
	st := loadGoalState(chatID)
	if st == nil || st.Status != goal.StatusActive {
		t.Fatalf("state=%+v", st)
	}
	if err := clearGoal(chatID); err != nil {
		t.Fatalf("clearGoal: %v", err)
	}
	if got := loadGoal(chatID); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestGoalLegacyTxtMigration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	chatID := int64(7)
	goalDir := filepath.Join(dir, ".puru", "goal")
	if err := os.MkdirAll(goalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goalDir, "7.txt"), []byte("legacy goal"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := goal.Load(chatID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if st == nil || st.Objective != "legacy goal" || st.Status != goal.StatusActive {
		t.Fatalf("state=%+v", st)
	}
	if _, err := os.Stat(filepath.Join(goalDir, "7.txt")); !os.IsNotExist(err) {
		t.Fatalf("legacy txt should be removed, err=%v", err)
	}
	// Migrated state lives in SQLite and survives a reload.
	st2, err := goal.Load(chatID)
	if err != nil || st2 == nil || st2.Objective != "legacy goal" {
		t.Fatalf("reload after migration: %v %+v", err, st2)
	}
}

// Compaction must never create a goal: without /goal there is no persistent
// goal after a (pre-turn) compaction, and the incoming prompt reaches the
// summarizer as a plain user message, not a pinned goal. A paused /goal
// goal is left completely untouched (not replaced, not reactivated).
func TestCompactDoesNotCreateOrTouchGoal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	ws := t.TempDir()
	// Legacy limit 5000 + the long assistant message below: trigger fires on
	// size while the summarizer budget stays wide enough to keep the whole
	// transcript (a limit of 1 would shrink the budget to the pinned prefix).
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 5000, Lang: "en"}
	mem := memory.New(ws)
	rec := &recordingSummarizer{summary: testSummary}
	mem.Model = rec
	a := New(cfg, nil, history.New(t.TempDir()), &ai.Agent{Client: mem.Model, Config: cfg}, mem)

	longAssistant := &messages.Message{Role: "assistant"}
	messages.SetContentString(longAssistant, "hasil sebelumnya "+strings.Repeat("panjang sekali ", 2500))
	stored := []*messages.Message{userTextMsg("kerjakan tugas sebelumnya yang panjang"), longAssistant}
	_ = a.maybeCompact(context.Background(), 555, stored, "tolong kerjakan tugas baru yang panjang")
	// Compact berjalan async: tunggu transcript summarizer terekam dulu.
	input := waitForSummarizerInputContaining(t, rec, "tolong kerjakan tugas baru yang panjang")
	if st := loadGoalState(555); st != nil {
		t.Fatalf("compaction must not create a goal, state=%+v", st)
	}
	if strings.Contains(input, memory.PinnedGoalPrefix+"tolong kerjakan tugas baru") {
		t.Fatalf("incoming prompt must not be pinned as a goal:\n%s", input)
	}
	if !strings.Contains(input, "tolong kerjakan tugas baru yang panjang") {
		t.Fatalf("incoming prompt missing from summarizer transcript:\n%s", input)
	}

	paused := goal.NewState("Old goal", config.DefaultGoalMaxRounds)
	paused.Status = goal.StatusPaused
	if err := goal.Save(556, paused); err != nil {
		t.Fatal(err)
	}
	_ = a.maybeCompact(context.Background(), 556, stored, "pesan lain yang panjang sekali")
	waitForHeldSummary(t, a, 556)
	ns := loadGoalState(556)
	if ns == nil || ns.Status != goal.StatusPaused || ns.Objective != "Old goal" {
		t.Fatalf("compaction must leave a paused goal untouched, state=%+v", ns)
	}
}
