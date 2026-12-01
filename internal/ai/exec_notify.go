package ai

import (
	"log"
	"strings"
	"sync"
	"time"
)

// ExecOwner identifies who started a background command and where completion
// should be delivered.
type ExecOwner struct {
	ChatKey        int64 // agent/history/busy key (ProcessOptions.ChatID)
	DeliveryChatID int64 // Telegram chat to notify
	UserID         int64
	Channel        string
}

// ExecCompletionEvent is emitted when a background exec session finishes.
type ExecCompletionEvent struct {
	SessionID     string
	Command       string
	Owner         ExecOwner
	ExitCode      int
	Success       bool
	TimedOut      bool
	MemoryLimited bool
	Output        string
	Duration      time.Duration
}

var (
	execNotifyMu      sync.RWMutex
	execNotifyHandler func(ExecCompletionEvent)

	activeRunMu sync.Mutex
	activeRuns  = map[int64]int{}

	pendingExecMu sync.Mutex
	pendingExec   = map[int64][]ExecCompletionEvent{}
)

// RegisterBackgroundExecHandler sets the app-level handler for background exec
// completions. The handler decides whether to inject in-loop or spawn a turn.
func RegisterBackgroundExecHandler(fn func(ExecCompletionEvent)) {
	execNotifyMu.Lock()
	execNotifyHandler = fn
	execNotifyMu.Unlock()
}

func getBackgroundExecHandler() func(ExecCompletionEvent) {
	execNotifyMu.RLock()
	fn := execNotifyHandler
	execNotifyMu.RUnlock()
	return fn
}

// BeginActiveAgentRun marks a chat as having an active agent loop.
func BeginActiveAgentRun(chatKey int64) {
	if chatKey == 0 {
		return
	}
	activeRunMu.Lock()
	activeRuns[chatKey]++
	activeRunMu.Unlock()
}

// EndActiveAgentRun unmarks one active agent loop for a chat.
func EndActiveAgentRun(chatKey int64) {
	if chatKey == 0 {
		return
	}
	activeRunMu.Lock()
	if n := activeRuns[chatKey]; n > 1 {
		activeRuns[chatKey] = n - 1
	} else {
		delete(activeRuns, chatKey)
	}
	activeRunMu.Unlock()
}

// HasActiveAgentRun reports whether chatKey currently has an active agent loop.
func HasActiveAgentRun(chatKey int64) bool {
	if chatKey == 0 {
		return false
	}
	activeRunMu.Lock()
	n := activeRuns[chatKey]
	activeRunMu.Unlock()
	return n > 0
}

// EnqueueBackgroundExecNotice queues a completion event for in-loop injection.
func EnqueueBackgroundExecNotice(chatKey int64, evt ExecCompletionEvent) {
	if chatKey == 0 {
		return
	}
	pendingExecMu.Lock()
	pendingExec[chatKey] = append(pendingExec[chatKey], evt)
	pendingExecMu.Unlock()
}

// DrainBackgroundExecNotices returns and clears pending completion events.
func DrainBackgroundExecNotices(chatKey int64) []ExecCompletionEvent {
	if chatKey == 0 {
		return nil
	}
	pendingExecMu.Lock()
	evts := pendingExec[chatKey]
	if len(evts) > 0 {
		delete(pendingExec, chatKey)
	}
	pendingExecMu.Unlock()
	return evts
}

func emitBackgroundExecCompletion(evt ExecCompletionEvent) {
	if evt.Owner.ChatKey == 0 {
		log.Printf("[exec] background completion dropped: missing owner chat key session=%s cmd=%q", evt.SessionID, evt.Command)
		return
	}
	log.Printf("[exec] background completion session=%s chat=%d exit=%d success=%v timed_out=%v mem=%v", evt.SessionID, evt.Owner.ChatKey, evt.ExitCode, evt.Success, evt.TimedOut, evt.MemoryLimited)
	if fn := getBackgroundExecHandler(); fn != nil {
		fn(evt)
		return
	}
	// No app handler wired; keep it queued for in-loop pickup if a run is active.
	if HasActiveAgentRun(evt.Owner.ChatKey) {
		EnqueueBackgroundExecNotice(evt.Owner.ChatKey, evt)
	}
}

// FormatBackgroundExecNotices renders completion events for injection/spawn.
func FormatBackgroundExecNotices(evts []ExecCompletionEvent) string {
	if len(evts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("[Background command completed]\n")
	for i, evt := range evts {
		if i > 0 {
			b.WriteString("\n")
		}
		cmd := strings.TrimSpace(evt.Command)
		if len(cmd) > 160 {
			cmd = cmd[:160] + "…"
		}
		status := "finished"
		if evt.TimedOut {
			status = "timed out"
		}
		if evt.MemoryLimited {
			status = "memory limited"
		}
		if !evt.Success && !evt.TimedOut && !evt.MemoryLimited {
			status = "failed"
		}
		b.WriteString("- sessionId: ")
		b.WriteString(evt.SessionID)
		b.WriteString("\n  command: ")
		b.WriteString(cmd)
		b.WriteString("\n  status: ")
		b.WriteString(status)
		b.WriteString("\n  exit_code: ")
		b.WriteString(strings.TrimSpace(intToString(evt.ExitCode)))
		b.WriteString("\n  logs: use run_shell_command with action=\"read\" and sessionId=\"")
		b.WriteString(evt.SessionID)
		b.WriteString("\"")
	}
	return b.String()
}

func intToString(v int) string {
	// small helper to avoid fmt in hot/simple formatting; fmt is fine too
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
