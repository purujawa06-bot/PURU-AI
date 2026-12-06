package prompt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

func TestGetRendersMemory(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	out, err := Get("memory-x", ws, workspace.SkillsPolicy{})
	if err != nil {
		t.Fatalf("template error: %v", err)
	}
	if !strings.Contains(out, "memory-x") {
		t.Fatalf("memory not injected")
	}
	if strings.Contains(out, "CONTEXT_SUMMARY:") {
		t.Fatalf("summary must not be injected into system prompt")
	}
	if !strings.Contains(out, ws) {
		t.Fatalf("workspace not injected")
	}
	for _, banned := range []string{"## Tools", "web_search —", "web_fetch —", "telegram_sendfile —", "telegram_getuser —", "edit_file —"} {
		if strings.Contains(out, banned) {
			t.Fatalf("tool list %q must not be in prompt", banned)
		}
	}
	for _, name := range []string{"PuruClaw", "You are a personal assistant running inside PuruClaw."} {
		if !strings.Contains(out, name) {
			t.Fatalf("identity %q missing in prompt", name)
		}
	}
	for _, stale := range []string{"picoclaw", "PicoClaw", "Pico", "PURU-AI"} {
		if strings.Contains(out, stale) {
			t.Fatalf("stale reference %q must be gone", stale)
		}
	}
	for _, section := range []string{
		"Always use tools",
		"## Execution Bias",
		"## Tool Call Style",
		"## Care",
		"## Context Checkpoints",
		"## Memory Updates",
		"## Voice",
		"# Skills",
		"The following skills extend your capabilities.",
		"To use a skill, read its SKILL.md file using the read_file tool.",
		"<skills>",
		"<source>workspace</source>",
		"find-skills",
		"skill-creator",
		"memory/MEMORY.md",
		"memory/context/",
	} {
		if !strings.Contains(out, section) {
			t.Fatalf("section %q missing in prompt", section)
		}
	}
	for _, banned := range []string{"# Active Skills", "use_skill", "stop_skill", "CONTEXT_SUMMARY:"} {
		if strings.Contains(out, banned) {
			t.Fatalf("banned %q must not be in prompt", banned)
		}
	}
}

func TestOnboardingPreambleUntilProfileFilled(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	out := OnboardingPreamble(ws, "telegram")
	if !strings.Contains(out, "First-Contact Onboarding") {
		t.Fatalf("onboarding preamble must be returned while USER.md has placeholders")
	}
	if !strings.Contains(out, workspace.UserPath(ws)) {
		t.Fatalf("onboarding preamble must point at the USER.md path")
	}

	renderedWithPlaceholders, err := Build(Request{Workspace: ws, Channel: "telegram"})
	if err != nil {
		t.Fatalf("template error: %v", err)
	}
	if strings.Contains(renderedWithPlaceholders, "First-Contact Onboarding") {
		t.Fatalf("system prompt must not contain onboarding block even when USER.md has placeholders")
	}

	if got := OnboardingPreamble(ws, "schedule"); got != "" {
		t.Fatalf("scheduled runs must not get onboarding preamble: %q", got)
	}

	filled := "# User\n\n## Personal Information\n\n- Name: Budi\n- Language: Indonesian\n- Timezone: Asia/Jakarta\n"
	if err := os.WriteFile(workspace.UserPath(ws), []byte(filled), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := OnboardingPreamble(ws, "telegram"); got != "" {
		t.Fatalf("onboarding preamble must disappear once USER.md has no placeholders: %q", got)
	}

	rendered, err := Build(Request{Workspace: ws, Channel: "telegram"})
	if err != nil {
		t.Fatalf("template error: %v", err)
	}
	if strings.Contains(rendered, "First-Contact Onboarding") {
		t.Fatalf("system prompt must not contain onboarding block")
	}
}

func TestBuildOmitsSummary(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	out, err := Build(Request{Workspace: ws, Memory: "memory-x"})
	if err != nil {
		t.Fatalf("template error: %v", err)
	}
	if strings.Contains(out, "CONTEXT_SUMMARY:") || strings.Contains(out, "# Active Skills") {
		t.Fatalf("summary/active skills must not be in prompt: %q", out)
	}
}

func TestGetSkillsOffSuppressesAll(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	out, err := Get("", ws, workspace.SkillsPolicy{Mode: workspace.SkillsModeOff})
	if err != nil {
		t.Fatalf("template error: %v", err)
	}
	for _, banned := range []string{"# Skills", "<skills>", "find-skills"} {
		if strings.Contains(out, banned) {
			t.Fatalf("off policy must drop %q", banned)
		}
	}
}

func TestGetSkillsCustomAllowlist(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	policy := workspace.SkillsPolicy{Mode: workspace.SkillsModeCustom, Allow: []string{"find-skills"}}
	out, err := Get("", ws, policy)
	if err != nil {
		t.Fatalf("template error: %v", err)
	}
	if !strings.Contains(out, "find-skills") {
		t.Fatalf("allowlisted skill must stay")
	}
	if strings.Contains(out, "skill-creator") {
		t.Fatalf("blocked skill must not appear")
	}
}

func TestGetSelfHealsMissingFiles(t *testing.T) {
	ws := t.TempDir()
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, workspace.FileAgents)); !os.IsNotExist(err) {
		t.Fatalf("AGENTS.md should not exist yet")
	}
	out, err := Get("", ws, workspace.SkillsPolicy{})
	if err != nil {
		t.Fatalf("template error: %v", err)
	}
	if !strings.Contains(out, "You are PuruClaw") {
		t.Fatalf("default bootstrap missing after self-heal")
	}
	for _, f := range []string{workspace.FileAgents, workspace.FileSoul, workspace.FileUser, filepath.Join(workspace.DirMemory, workspace.FileMemory)} {
		if _, err := os.Stat(filepath.Join(ws, f)); err != nil {
			t.Fatalf("expected %s to be created: %v", f, err)
		}
	}
}
