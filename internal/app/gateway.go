// Shared Telegram long-polling loop used by both entrypoints.
package app

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
)

// PollUpdates runs the long-polling loop until ctx ends.
// It exits nil on shutdown and errors after 5 consecutive 409 conflicts.
func PollUpdates(ctx context.Context, tg *telegram.API, handle func(context.Context, *telegram.Update) error) error {
	var offset int64
	conflicts := 0
	otherErrs := 0
	for {
		select {
		case <-ctx.Done():
			log.Printf("gateway: stopping: %v", context.Cause(ctx))
			return nil
		default:
		}
		updates, err := tg.GetUpdates(ctx, offset, 40)
		if err != nil {
			if ctx.Err() != nil {
				log.Printf("gateway: stopping: %v", context.Cause(ctx))
				return nil
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				// Poll request canceled by shutdown; do not spam.
				continue
			}
			var te *telegram.TelegramError
			if errors.As(err, &te) && te.IsConflict() {
				conflicts++
				otherErrs = 0
				if conflicts >= 5 {
					return errors.New("conflict: another instance is using the token")
				}
				backoff := conflictBackoff(conflicts)
				log.Printf("getUpdates: conflict (%d/5), retrying in %s: %v", conflicts, backoff, err)
				sleepWithContext(ctx, backoff)
				if ctx.Err() != nil {
					log.Printf("gateway: stopping: %v", context.Cause(ctx))
					return nil
				}
				_ = tg.DeleteWebhook(ctx, true)
				offset = 0
				continue
			}
			conflicts = 0
			otherErrs++
			backoff := pollBackoff(otherErrs)
			if otherErrs == 1 || otherErrs%10 == 0 {
				log.Printf("getUpdates: retry %d in %s: %v", otherErrs, backoff, err)
			}
			sleepWithContext(ctx, backoff)
			continue
		}
		if conflicts > 0 || otherErrs > 0 {
			log.Printf("getUpdates: recovered")
		}
		conflicts = 0
		otherErrs = 0
		for i := range updates {
			offset = updates[i].UpdateID + 1
			if err := handle(ctx, &updates[i]); err != nil {
				log.Printf("handle %d: %v", updates[i].UpdateID, err)
			}
		}
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

func conflictBackoff(n int) time.Duration {
	switch n {
	case 1:
		return 1 * time.Second
	case 2:
		return 2 * time.Second
	case 3:
		return 4 * time.Second
	default:
		return 10 * time.Second
	}
}

func pollBackoff(n int) time.Duration {
	switch {
	case n <= 1:
		return 1 * time.Second
	case n == 2:
		return 2 * time.Second
	default:
		return 5 * time.Second
	}
}
