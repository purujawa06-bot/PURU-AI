package app

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
)

func (a *App) registerBackgroundExecHandler() {
	ai.RegisterBackgroundExecHandler(func(evt ai.ExecCompletionEvent) {
		a.handleBackgroundExecCompletion(evt)
	})
}

func (a *App) handleBackgroundExecCompletion(evt ai.ExecCompletionEvent) {
	if a == nil || evt.Owner.ChatKey == 0 {
		return
	}
	// If the agent is still running for this chat, inject into the active loop.
	if ai.HasActiveAgentRun(evt.Owner.ChatKey) {
		ai.EnqueueBackgroundExecNotice(evt.Owner.ChatKey, evt)
		return
	}
	// If busy guard is held (e.g. between runs/race), enqueue; the run will drain
	// or the post-run flush will spawn.
	if _, busy := a.busy.Load(evt.Owner.UserID); busy {
		ai.EnqueueBackgroundExecNotice(evt.Owner.ChatKey, evt)
		return
	}
	a.spawnBackgroundExecNotification(evt)
}

func (a *App) spawnBackgroundExecNotification(evt ai.ExecCompletionEvent) {
	evts := []ai.ExecCompletionEvent{evt}
	// Drain any queued notices for the same chat so we notify once.
	evts = append(evts, ai.DrainBackgroundExecNotices(evt.Owner.ChatKey)...)
	a.spawnBackgroundExecNotifications(evt.Owner, evts)
}

func (a *App) spawnBackgroundExecNotifications(owner ai.ExecOwner, evts []ai.ExecCompletionEvent) {
	if a == nil || len(evts) == 0 || owner.ChatKey == 0 {
		return
	}
	deliveryChatID := owner.DeliveryChatID
	if deliveryChatID == 0 {
		deliveryChatID = owner.ChatKey
	}
	userID := owner.UserID
	if userID == 0 {
		userID = owner.ChatKey
	}

	prompt := buildBackgroundExecPrompt(evts)
	msg := &telegram.Message{
		MessageID: 0,
		From: &telegram.User{
			ID: userID,
		},
		Chat: &telegram.Chat{ID: deliveryChatID},
		Text: prompt,
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		sess := &busySession{cancel: cancel}
		if !a.tryAcquire(userID, sess) {
			// A new run started; inject into that run instead of overlapping.
			for _, evt := range evts {
				ai.EnqueueBackgroundExecNotice(owner.ChatKey, evt)
			}
			return
		}
		err := a.processMessage(ctx, msg, prompt)
		a.releaseCancel(userID, sess)
		if err != nil {
			log.Printf("[app] background exec notify chat %d: %v", deliveryChatID, err)
		}
		a.flushPendingBackgroundExecNotices(owner)
		a.flushPendingInjectedPrompts(owner)
	}()
}

func (a *App) flushPendingBackgroundExecNotices(owner ai.ExecOwner) {
	if a == nil || owner.ChatKey == 0 {
		return
	}
	if ai.HasActiveAgentRun(owner.ChatKey) {
		return
	}
	if _, busy := a.busy.Load(owner.UserID); busy {
		return
	}
	evts := ai.DrainBackgroundExecNotices(owner.ChatKey)
	if len(evts) == 0 {
		return
	}
	a.spawnBackgroundExecNotifications(owner, evts)
}

func buildBackgroundExecPrompt(evts []ai.ExecCompletionEvent) string {
	var b strings.Builder
	b.WriteString("Sistem: command background yang kamu jalankan sudah selesai.\n")
	b.WriteString("Beritahu user dengan singkat, sebutkan statusnya, dan beri tahu log bisa dilihat dengan run_shell_command action=\"read\" dan sessionId yang sesuai. Jika perlu, periksa lognya.\n\n")
	b.WriteString(ai.FormatBackgroundExecNotices(evts))
	// Keep prompt compact; logs are available via read action.
	if len(evts) == 1 {
		evt := evts[0]
		out := strings.TrimSpace(evt.Output)
		if len(out) > 800 {
			out = out[:800] + "\n...[truncated]"
		}
		if out != "" {
			b.WriteString("\n\nOutput tail (ringkas):\n")
			b.WriteString(out)
		}
	}
	return b.String()
}
