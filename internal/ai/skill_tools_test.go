package ai

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

func TestActiveSkillsForReadsFile(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(filepath.Join(ws, "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "skills", "active-skills.txt"), []byte("# Active Skills\nfind-skills\n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Config: &config.Config{Workspace: ws}}
	got := ActiveSkillsFor(a, nil)
	if len(got) != 1 || got[0] != "find-skills" {
		t.Fatalf("ActiveSkillsFor = %v", got)
	}
}

func TestActiveSkillsForMissingFile(t *testing.T) {
	ws := t.TempDir()
	a := &Agent{Config: &config.Config{Workspace: ws}}
	got := ActiveSkillsFor(a, nil)
	if len(got) != 0 {
		t.Fatalf("expected empty, got %v", got)
	}
	_ = workspace.ActiveSkillsFile(ws)
}
