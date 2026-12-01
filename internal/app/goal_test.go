package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGoalStoreSaveLoadClear(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // windows
	chatID := int64(12345)

	if err := saveGoal(chatID, "kirim link mirror video"); err != nil {
		t.Fatalf("save: %v", err)
	}
	if got := loadGoal(chatID); got != "kirim link mirror video" {
		t.Fatalf("load: %q", got)
	}
	p := goalPath(chatID)
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("stat: %v", err)
	}
	// new prompt overwrites
	if err := saveGoal(chatID, "goal baru"); err != nil {
		t.Fatalf("save2: %v", err)
	}
	if got := loadGoal(chatID); got != "goal baru" {
		t.Fatalf("load2: %q", got)
	}
	if err := clearGoal(chatID); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if got := loadGoal(chatID); got != "" {
		t.Fatalf("after clear: %q", got)
	}
	if _, err := os.Stat(filepath.Dir(p)); err != nil {
		t.Fatalf("dir should exist: %v", err)
	}
}

func TestSaveGoalIgnoresEmpty(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	chatID := int64(55)
	_ = saveGoal(chatID, "ada")
	if err := saveGoal(chatID, "  "); err != nil {
		t.Fatalf("save empty: %v", err)
	}
	if got := loadGoal(chatID); got != "" {
		t.Fatalf("expected cleared, got %q", got)
	}
}
