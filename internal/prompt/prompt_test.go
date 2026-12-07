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

func TestProfileSetupPrompt(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	out := ProfileSetupPrompt(ws)
	if !strings.Contains(out, "Profile Setup") {
		t.Fatalf("profile setup prompt must be returned, got %q", out)
	}
	if !strings.Contains(out, workspace.UserPath(ws)) {
		t.Fatalf("profile setup prompt must point at USER.md path")
	}
	for _, want := range []string{"Setup mode is active", "Do not run commands", "Progress:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("profile setup prompt missing %q", want)
		}
	}
	if got := ProfileSetupPrompt("   "); got != "" {
		t.Fatalf("empty workspace must not produce setup prompt: %q", got)
	}

	rendered, err := Build(Request{Workspace: ws, Channel: "telegram"})
	if err != nil {
		t.Fatalf("template error: %v", err)
	}
	if strings.Contains(rendered, "Profile Setup") {
		t.Fatalf("system prompt must not contain profile setup block")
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

func TestBuildIncludesUntrustedContentRule(t *testing.T) {
	out, err := Build(Request{Workspace: t.TempDir()})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(out, "## Untrusted Content") {
		t.Fatalf("untrusted content rule missing")
	}
}

func TestBuildSuppressToolUseRuleOmitsUntrusted(t *testing.T) {
	out, err := Build(Request{Workspace: t.TempDir(), SuppressToolUseRule: true})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if strings.Contains(out, "## Untrusted Content") {
		t.Fatalf("untrusted content rule must be omitted when tools are suppressed")
	}
}

func TestBuildUsesTimezone(t *testing.T) {
	out, err := Build(Request{Workspace: t.TempDir(), Timezone: "Asia/Jakarta"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(out, "Asia/Jakarta") || !strings.Contains(out, "+07:00") {
		t.Fatalf("configured timezone missing from prompt")
	}
}

func TestBuildInvalidTimezoneFallsBack(t *testing.T) {
	out, err := Build(Request{Workspace: t.TempDir(), Timezone: "Bukan/Zona"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(out, "## Current Time") {
		t.Fatalf("current time section missing")
	}
}

func TestBuildIncludesInstructionPriority(t *testing.T) {
	out, err := Build(Request{Workspace: t.TempDir()})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(out, "## Instruction Priority") {
		t.Fatalf("instruction priority missing")
	}
	id := strings.Index(out, "You are a personal assistant running inside PuruClaw.")
	prio := strings.Index(out, "## Instruction Priority")
	agents := strings.Index(out, "## AGENTS.md")
	if id < 0 || prio < 0 || agents < 0 || !(id < prio && prio < agents) {
		t.Fatalf("expected identity < instruction priority < AGENTS.md, got id=%d prio=%d agents=%d", id, prio, agents)
	}
}

func TestBuildNoDuplicateRuleOwners(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	out, err := Build(Request{Workspace: ws})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// Drift guard: kernel-only rules must not be restated in workspace defaults.
	// Do not count file paths like memory/MEMORY.md (legitimately appears multiple times).
	for _, phrase := range []string{
		"Ask before destructive, irreversible",
		"inspect first, preserve and merge",
		"Something memorable surfaces",
	} {
		if n := strings.Count(out, phrase); n != 1 {
			t.Fatalf("phrase %q appears %d times, want 1", phrase, n)
		}
	}
}

func TestBuildSuppressToolUseRuleKeepsHierarchy(t *testing.T) {
	out, err := Build(Request{Workspace: t.TempDir(), SuppressToolUseRule: true})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(out, "## Instruction Priority") {
		t.Fatalf("instruction priority must remain when tools are suppressed")
	}
	if strings.Contains(out, "## Untrusted Content") {
		t.Fatalf("untrusted content rule must be omitted when tools are suppressed")
	}
}

func TestBuildInjectsPlaceholderUser(t *testing.T) {
	ws := t.TempDir()
	if err := workspace.Ensure(ws); err != nil {
		t.Fatal(err)
	}
	out, err := Build(Request{Workspace: ws})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(out, "## USER.md") {
		t.Fatalf("USER.md section must be injected even when it still has placeholders")
	}
	if !strings.Contains(out, "PLACEHOLDER") {
		t.Fatalf("placeholder user content must still be injected")
	}
}
