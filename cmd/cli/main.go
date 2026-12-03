// CLI debug for the lightweight assistant (no Telegram).
// Usage: go run ./cmd/cli "message..." | go run ./cmd/cli (REPL)
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/history"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/prompt"
)

func main() {
	debug.SetMemoryLimit(50 << 20)

	// Reap orphaned exec grandchildren (PID 1 zombie collector, unix only).
	ai.StartReaper()

	cfgPath := flag.String("config", "", "path to config.json")
	chatID := flag.Int64("chat", -777, "debug chat id")
	reset := flag.Bool("reset", false, "clear history and exit")
	flag.Parse()

	cfg, err := config.Load(config.ResolvePath(*cfgPath))
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	hc := &http.Client{} // No timeout, let the API decide
	reg, err := ai.NewModelRegistry(cfg, hc)
	if err != nil {
		log.Fatalf("ai model: %v", err)
	}
	llm := reg.Default()
	hist := history.New(cfg.HistoryDir())
	mem := memory.New(cfg.Workspace)
	mem.Model = llm
	agent := &ai.Agent{Client: llm, Models: reg, Config: cfg, HTTP: hc}
	ctx := context.Background()

	if *reset {
		_ = hist.Clear(*chatID)
		fmt.Printf("Reset chat=%d.\n", *chatID)
		return
	}
	if flag.NArg() == 0 {
		fmt.Printf("CLI PURU-AI — chat=%d — /exit to quit, /reset to clear history\n", *chatID)
		sc := bufio.NewScanner(os.Stdin)
		for {
			fmt.Print("You > ")
			if !sc.Scan() {
				break
			}
			line := strings.TrimSpace(sc.Text())
			if line == "/exit" || line == "/quit" {
				return
			}
			if line == "/reset" {
				_ = hist.Clear(*chatID)
				fmt.Println("History cleared.")
				continue
			}
			if line == "" {
				continue
			}
			fmt.Printf("\nPURU-AI > %s\n\n", strings.TrimSpace(process(ctx, agent, hist, mem, cfg, *chatID, line)))
		}
		return
	}
	fmt.Println(strings.TrimSpace(process(ctx, agent, hist, mem, cfg, *chatID, strings.Join(flag.Args(), " "))))
}

func process(ctx context.Context, agent *ai.Agent, hist *history.Store, mem *memory.Manager, cfg *config.Config, chatID int64, prompt string) string {
	stored := hist.Get(chatID)
	if history.TokenCountFull(renderedSystemPrompt(cfg), stored) >= cfg.EffectiveHistoryTokenBudget() && len(stored) > 0 {
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		transcript := memory.BuildTranscript(memory.TranscriptInput{Goal: prompt, PrevSummary: memory.LatestSummary(cfg.Workspace), History: stored})
		rel, cerr := mem.Compact(cctx, transcript)
		cancel()
		if cerr != nil {
			log.Printf("compact: %v", cerr)
		} else if rel != "" {
			tail := cfg.EffectiveHistoryTokenBudget() / 5
			if tail < 4000 {
				tail = 4000
			}
			if tail > 12000 {
				tail = 12000
			}
			stored = history.KeepRecentTail(stored, tail)
			stored = memory.EnsureGoalInHistory(stored, prompt)
			_ = hist.Set(chatID, stored)
			fmt.Printf("(saved: %s)\n", rel)
		}
	}
	opts := &ai.ProcessOptions{ChatID: chatID, Channel: "cli"}
	if cfg.ShowToolsPreview() {
		opts.OnTool = func(name string, args map[string]any) {
			fmt.Printf("?? %s\n", name)
		}
	}
	opts.Compact = func(ctx context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		if mem.Model == nil && agent != nil {
			mem.Model = agent.Client
		}
		if _, err := mem.Compact(ctx, msgs); err != nil {
			return nil, err
		}
		tail := cfg.EffectiveHistoryTokenBudget() / 5
		if tail < 4000 {
			tail = 4000
		}
		if tail > 12000 {
			tail = 12000
		}
		kept := history.KeepRecentTail(msgs, tail)
		kept = memory.EnsureGoalInHistory(kept, prompt)
		_ = hist.Set(chatID, kept)
		return kept, nil
	}
	res := agent.ProcessMessage(ctx, prompt, stored, opts)
	var saved []*messages.Message
	if len(res.PersistHistory) > 0 {
		saved = messages.SanitizeHistoryMessages(res.PersistHistory)
	} else {
		saved = append(append([]*messages.Message{}, stored...), userMsg(prompt)...)
		saved = append(saved, messages.SanitizeHistoryMessages(res.ResponseMessages)...)
	}
	_ = hist.Set(chatID, saved)
	return res.Text
}

// renderedSystemPrompt renders the same system prompt the agent sends so
// token counting matches the real request context (MEMORY.md + latest
// context/*.md summary).
func renderedSystemPrompt(cfg *config.Config) string {
	mem := ""
	if b, err := os.ReadFile(cfg.MemoryPath()); err == nil {
		mem = string(b)
	}
	s, err := prompt.Get(mem, memory.LatestSummary(cfg.Workspace), cfg.Workspace, cfg.SkillsPolicy())
	if err != nil {
		return ""
	}
	return s
}

func userMsg(s string) []*messages.Message {
	m := &messages.Message{Role: "user"}
	messages.SetContentString(m, s)
	return []*messages.Message{m}
}
