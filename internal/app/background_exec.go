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
	if a == nil {
		return
	}
	if evt.Owner.ChatKey == 0 {
		log.Printf("[notify] drop completion session=%s: missing chat key", evt.SessionID)
		return
	}
	log.Printf("[notify] background exec finished session=%s chat=%d status_ok=%v exit=%d", evt.SessionID, evt.Owner.ChatKey, evt.Success, evt.ExitCode)
	// If the agent is still running for this chat, inject into the active loop.
	if ai.HasActiveAgentRun(evt.Owner.ChatKey) {
		ai.EnqueueBackgroundExecNotice(evt.Owner.ChatKey, evt)
		log.Printf("[notify] enqueued for active run chat=%d session=%s", evt.Owner.ChatKey, evt.SessionID)
		return
	}
	// If busy guard is held (e.g. between runs/race), enqueue; the run will drain
	// or the post-run flush will spawn.
	if _, busy := a.busy.Load(evt.Owner.UserID); busy {
		ai.EnqueueBackgroundExecNotice(evt.Owner.ChatKey, evt)
		log.Printf("[notify] enqueued (busy) chat=%d session=%s", evt.Owner.ChatKey, evt.SessionID)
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
	if _, loaded := a.notifyRun.LoadOrStore(owner.ChatKey, struct{}{}); loaded {
		// Another notifier is already running; just ensure events are queued.
		for _, evt := range evts {
			ai.EnqueueBackgroundExecNotice(owner.ChatKey, evt)
		}
		log.Printf("[notify] notifier already active chat=%d; queued %d events", owner.ChatKey, len(evts))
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

	go func() {
		defer a.notifyRun.Delete(owner.ChatKey)
		deadline := time.Now().Add(10 * time.Minute)
		pending := append([]ai.ExecCompletionEvent{}, evts...)
		for {
			// Drain any newly queued notices for same chat
			pending = append(pending, ai.DrainBackgroundExecNotices(owner.ChatKey)...)
			if len(pending) == 0 {
				return
			}
			if ai.HasActiveAgentRun(owner.ChatKey) {
				for _, evt := range pending {
					ai.EnqueueBackgroundExecNotice(owner.ChatKey, evt)
				}
				log.Printf("[notify] chat %d has active run; enqueued %d events", owner.ChatKey, len(pending))
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
			sess := &busySession{cancel: cancel}
			if a.tryAcquire(userID, sess) {
				// Re-drain right before sending in case something arrived
				pending = append(pending, ai.DrainBackgroundExecNotices(owner.ChatKey)...)
				prompt := buildBackgroundExecPrompt(pending)
				msg := &telegram.Message{
					MessageID: 0,
					From:      &telegram.User{ID: userID},
					Chat:      &telegram.Chat{ID: deliveryChatID},
					Text:      prompt,
				}
				log.Printf("[notify] delivering %d event(s) to chat %d (delivery %d)", len(pending), owner.ChatKey, deliveryChatID)
				err := a.processMessage(ctx, msg, prompt)
				a.releaseCancel(userID, sess)
				cancel()
				if err != nil {
					log.Printf("[notify] deliver failed chat %d: %v", deliveryChatID, err)
				} else {
					log.Printf("[notify] delivered %d event(s) chat %d", len(pending), deliveryChatID)
				}
				a.flushPendingBackgroundExecNotices(owner)
				a.flushPendingInjectedPrompts(owner)
				return
			}
			cancel()
			if time.Now().After(deadline) {
				// Give up: re-enqueue for next flush
				for _, evt := range pending {
					ai.EnqueueBackgroundExecNotice(owner.ChatKey, evt)
				}
				log.Printf("[notify] timeout waiting to deliver %d event(s) chat %d; re-enqueued", len(pending), owner.ChatKey)
				return
			}
			time.Sleep(2 * time.Second)
		}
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
