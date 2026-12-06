// Command dump-prompt renders one representative system prompt and writes
// it to SYSTEMPROMPT.md. It exists so the layered prompt built by
// internal/prompt can be inspected on GitHub Actions runners (no Go
// toolchain is required on the dev machine).
//
// Usage:
//
//	go run ./cmd/dump-prompt [--out SYSTEMPROMPT.md]
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/prompt"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

const sampleMemory = `# Long-Term Memory

- User name: Ricky (20 tahun)
- Timezone: Asia/Jakarta (WIB, UTC+7)
- Preference: Always apply rules-write-code skill for any code writing/editing/refactoring task`

func main() {
	outPath := flag.String("out", "SYSTEMPROMPT.md", "output markdown file for the rendered system prompt")
	flag.Parse()

	workspaceDir, err := setupDebugWorkspace()
	if err != nil {
		log.Fatalf("setup workspace: %v", err)
	}

	rendered, err := prompt.Build(prompt.Request{
		Workspace:         workspaceDir,
		Memory:            sampleMemory,
		Channel:           "telegram",
		ChatID:            "123456",
		SenderID:          "7",
		SenderDisplayName: "Ricky (@ricky)",
		Policy:            workspace.SkillsPolicy{},
		Timezone:          "Asia/Jakarta",
	})
	if err != nil {
		log.Fatalf("prompt.Build: %v", err)
	}

	if err := os.WriteFile(*outPath, []byte(rendered+"\n"), 0o644); err != nil {
		log.Fatalf("write output: %v", err)
	}

	parts := strings.Split(rendered, "\n\n---\n\n")
	fmt.Printf("workspace=%s\n", workspaceDir)
	fmt.Printf("out=%s chars=%d parts=%d time=%s\n", *outPath, len(rendered), len(parts), time.Now().Format(time.RFC3339))
	fmt.Printf("markers:\n")
	for _, marker := range []string{
		"You are a personal assistant running inside PuruClaw.",
		"## " + workspace.FileAgents,
		"## " + workspace.FileSoul,
		"## " + workspace.FileUser,
		"# Skills",
		"<skills>",
		"# Memory",
		"memory/MEMORY.md",
		"## Current Time",
		"## Runtime",
		"## Current Session",
		"Channel: telegram",
		"## Context Checkpoints",
		"## Execution Bias",
		"## Untrusted Content",
	} {
		fmt.Printf("  has %-28q %v\n", marker, strings.Contains(rendered, marker))
	}
}

// setupDebugWorkspace creates a temp workspace seeded from embedded defaults.
func setupDebugWorkspace() (string, error) {
	dir, err := os.MkdirTemp("", "puru-prompt-dump-")
	if err != nil {
		return "", err
	}
	if err := workspace.Ensure(dir); err != nil {
		return "", err
	}
	return dir, nil
}
