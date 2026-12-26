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
	opts := &ai.ProcessOptions{ChatID: chatID, Channel: "cli"}
	toolDefs := ""
	if agent != nil {
		toolDefs = agent.ToolDefinitionsJSON(opts)
	}
	if limit := cfg.EffectiveHistoryTokenBudget(); limit > 0 && len(stored) > 0 && history.TokenCountFullWithTools(renderedSystemPrompt(cfg, agent, opts), stored, prompt, toolDefs) >= limit {
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		transcript := memory.BuildTranscript(memory.TranscriptInput{Goal: prompt, PrevSummary: memory.LatestSummaryForUser(cfg.Workspace, chatID), History: stored})
		rel, summary, cerr := mem.CompactWithSummaryBudgetForUser(cctx, transcript, cfg.EffectiveSummaryInputBudgetFor(""), chatID)
		cancel()
		if cerr != nil {
			log.Printf("compact: %v", cerr)
		} else if strings.TrimSpace(summary) != "" {
			stored = history.KeepRecentTail(memory.WithoutCheckpoint(stored), cfg.EffectiveRecentTailBudgetFor(""))
			stored = memory.PrependCheckpoint(stored, summary)
			stored = memory.EnsureGoalInHistory(stored, prompt)
			_ = hist.Set(chatID, stored)
			fmt.Printf("(saved: %s)\n", rel)
		}
	}
	if cfg.ShowToolsPreview() {
		opts.OnTool = func(name string, args map[string]any) {
			fmt.Printf("?? %s\n", name)
		}
	}
	compactWithBudget := func(ctx context.Context, msgs []*messages.Message, budget int) ([]*messages.Message, error) {
		_, summary, err := mem.CompactWithSummaryBudgetForUser(ctx, msgs, cfg.EffectiveSummaryInputBudgetFor(""), chatID)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(summary) == "" {
			return msgs, nil
		}
		tail := cfg.EffectiveRecentTailBudgetFor("")
		if budget > 0 && budget < tail {
			tail = budget
		}
		kept := history.KeepRecentTail(memory.WithoutCheckpoint(msgs), tail)
		kept = memory.PrependCheckpoint(kept, summary)
		kept = memory.EnsureGoalInHistory(kept, prompt)
		if budget > 0 {
			kept = history.FitMessagesToBudget(kept, budget)
		}
		_ = hist.Set(chatID, kept)
		return kept, nil
	}
	opts.CompactWithBudget = compactWithBudget
	opts.Compact = func(ctx context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		return compactWithBudget(ctx, msgs, 0)
	}
	mem.MaybeStartFileCompactionAsync(config.DefaultWorkspaceFileTriggerTokens, config.DefaultWorkspaceFileTargetTokens, nil)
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
func renderedSystemPrompt(cfg *config.Config, agent *ai.Agent, opts *ai.ProcessOptions) string {
	mem := ""
	if b, err := os.ReadFile(cfg.MemoryPath()); err == nil {
		mem = string(b)
	}
	req := prompt.Request{
		Workspace: cfg.Workspace,
		Memory:    mem,
		Policy:    cfg.SkillsPolicy(),
		Timezone:  cfg.EffectiveTimezone(),
	}
	if agent != nil {
		req.ToolProtocol = agent.ToolProtocolPrompt(opts)
		req.MCP = agent.MCPPromptCatalog()
	}
	if opts != nil {
		req.Channel = opts.Channel
		if opts.ChatID != 0 {
			req.ChatID = fmt.Sprint(opts.ChatID)
		}
	}
	s, err := prompt.Build(req)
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
