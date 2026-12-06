package telegram

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"

	"github.com/mymmrac/telego/telegoapi"
)

type telegoLog struct {
	replacer *strings.Replacer
}

func newTelegoLogger(token string) *telegoLog {
	oldnew := []string{"<nil>", ""}
	token = strings.TrimSpace(token)
	if token != "" {
		oldnew = append(oldnew, token, "BOT_TOKEN")
	}
	return &telegoLog{replacer: strings.NewReplacer(oldnew...)}
}

func (l *telegoLog) Debugf(format string, args ...any) {
	// Telego debug logs are intentionally dropped (they can include request payloads).
	// Keep method to satisfy interface.
	_ = format
	_ = args
}

func (l *telegoLog) Errorf(format string, args ...any) {
	msg := l.replacer.Replace(fmt.Sprintf(format, args...))
	if isExpectedPollErrorString(msg) || isExpectedPollErrorArgs(args...) {
		// Expected during shutdown/restart or transient polling conflict.
		// Suppress to avoid false ERROR noise from telego's default logger.
		return
	}
	log.Printf("telegram: %s", msg)
}

func isExpectedPollErrorString(msg string) bool {
	lower := strings.ToLower(msg)
	isGetUpdates := strings.Contains(lower, "getupdates")
	if !isGetUpdates {
		return false
	}
	return strings.Contains(lower, "context canceled") ||
		strings.Contains(lower, "context deadline exceeded") ||
		strings.Contains(lower, "terminated by other getupdates request") ||
		strings.Contains(lower, "conflict")
}

func isExpectedPollErrorArgs(args ...any) bool {
	for _, a := range args {
		err, ok := a.(error)
		if !ok || err == nil {
			continue
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return true
		}
		var te *telegoapi.Error
		if errors.As(err, &te) && te.ErrorCode == 409 {
			return true
		}
		var tg *TelegramError
		if errors.As(err, &tg) && tg.IsConflict() {
			return true
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "context canceled") || strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "conflict") || strings.Contains(msg, "terminated by other getupdates request") {
			return true
		}
	}
	return false
}
