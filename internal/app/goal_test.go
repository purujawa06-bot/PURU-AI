package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/goal"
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
	if _, err := os.Stat(filepath.Join(goalDir, "7.json")); err != nil {
		t.Fatalf("json should exist: %v", err)
	}
}
