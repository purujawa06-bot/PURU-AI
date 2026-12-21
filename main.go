// PURU-AI lightweight local assistant — Telegram bot.
//
// Config: single JSON (~/.puru/config.json, /root/.puru/config.json for root).
// See example.config.json. Fast boot: model + history + agent only.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/app"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/health"
	"github.com/purujawa06-bot/PURU-AI/internal/history"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/schedule"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
)

func main() {
	// Cap heap at 50MB — lightweight profile. Env GOMEMLIMIT wins when set.
	debug.SetMemoryLimit(50 << 20)

	// Reap orphaned exec grandchildren (PID 1 zombie collector, unix only).
	ai.StartReaper()

	cfgPath := flag.String("config", "", "path config.json (default ~/.puru/config.json)")
	flag.Parse()

	cfg, err := config.Load(config.ResolvePath(*cfgPath))
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	hc := &http.Client{} // No timeout, let the API decide

	var reg *ai.ModelRegistry
	if cfg.ModelConfigured() {
		r, err := ai.NewModelRegistry(cfg, hc)
		if err != nil {
			log.Fatalf("ai model: %v", err)
		}
		reg = r
	} else {
		log.Printf("model: not configured (set it via Telegram /settings or config file)")
	}
	histStore := history.New(cfg.HistoryDir())
	memSvc := memory.New(cfg.Workspace)
	tg, err := telegram.New(cfg.TelegramBotToken, hc)
	if err != nil {
		log.Fatalf("telegram: %v", err)
	}
	agentSvc := &ai.Agent{Config: cfg, HTTP: hc, Telegram: tg}
	if reg != nil {
		agentSvc.Client = reg.Default()
		agentSvc.Models = reg
		memSvc.Model = reg.Default()
	}
	appSvc := app.New(cfg, tg, histStore, agentSvc, memSvc)
	defer appSvc.Close()
	appSvc.SetHTTPClient(hc)
	coreV := os.Getenv("PURU_CORE_VERSION")
	if strings.TrimSpace(coreV) == "" {
		coreV = "dev"
	}
	appSvc.SetVersion(coreV, os.Getenv("PURU_LAUNCHER_VERSION"))

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		cancel(fmt.Errorf("signal: %s", sig))
	}()
	appSvc.SetShutdown(func(reason string) { cancel(errors.New(reason)) })
	appSvc.PauseInterruptedGoals()
	// Scheduled tasks runner (Picoclaw cron-like, default Asia/Jakarta).
	go (&schedule.Runner{
		Store: schedule.NewStore(cfg.Workspace),
		Handle: func(runCtx context.Context, job schedule.Job) error {
			return appSvc.RunScheduledJob(runCtx, job)
		},
	}).Start(ctx)
	// Health endpoint only (GET /health) — never blocks Telegram polling.
	go func() {
		addr := health.Addr(cfg.Host, cfg.Port)
		log.Printf("health: %s/health", addr)
		if err := health.Serve(addr); err != nil {
			log.Printf("health: %v", err)
		}
	}()
	me, err := tg.GetMeRetry(ctx, 4)
	if err != nil {
		log.Fatalf("Cannot reach Telegram API: %v", err)
	}
	appSvc.SetBotUsername(me.Username)
	log.Printf("PURU-AI lightweight on @%s (workspace=%s, max_iter=%d)", me.Username, cfg.Workspace, cfg.MaxIterations)

	if err := tg.DeleteWebhook(ctx, true); err != nil {
		log.Printf("deleteWebhook: %v", err)
	}

	if err := tg.SetCommands(ctx, cfg.Language()); err != nil {
		log.Printf("setMyCommands: %v", err)
	}
	go appSvc.NotifyUpdateIfAny(ctx)

	if err := app.PollUpdates(ctx, tg, appSvc.Handle); err != nil {
		log.Fatalf("gateway: %v", err)
	}
}
