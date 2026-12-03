package ai

import (
	"context"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

func skillTestAgent(ws string) *Agent {
	return &Agent{Config: &config.Config{Workspace: ws}}
}

func TestSkillToolsRegistered(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	tools := BuildTools(skillTestAgent(ws), nil)
	for _, name := range []string{"find_skills", "install_skill"} {
		tool := tools[name]
		if tool == nil {
			t.Fatalf("tool %s missing", name)
		}
		if tool.Description == "" {
			t.Fatalf("tool %s missing description", name)
		}
	}
}

func TestFindSkillsRequiresQuery(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	tools := BuildTools(skillTestAgent(ws), nil)
	out, _ := tools["find_skills"].Run(context.Background(), map[string]any{})
	tr, ok := out.(*ToolResult)
	if !ok || !tr.IsError {
		t.Fatalf("expected error ToolResult, got %#v", out)
	}
}

func TestInstallSkillRequiresSlug(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	tools := BuildTools(skillTestAgent(ws), nil)
	out, _ := tools["install_skill"].Run(context.Background(), map[string]any{})
	tr, ok := out.(*ToolResult)
	if !ok || !tr.IsError {
		t.Fatalf("expected error ToolResult, got %#v", out)
	}
}
