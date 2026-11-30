package ai

import (
	"context"
	"strings"
	"testing"
	"time"
)

func resetExecNotifyState() {
	execNotifyMu.Lock()
	execNotifyHandler = nil
	execNotifyMu.Unlock()
	activeRunMu.Lock()
	activeRuns = map[int64]int{}
	activeRunMu.Unlock()
	pendingExecMu.Lock()
	pendingExec = map[int64][]ExecCompletionEvent{}
	pendingExecMu.Unlock()
}

func TestFormatBackgroundExecNotices(t *testing.T) {
	msg := FormatBackgroundExecNotices([]ExecCompletionEvent{{
		SessionID: "sess_1",
		Command:   "echo hi",
		ExitCode:  0,
		Success:   true,
	}})
	if !strings.Contains(msg, "sess_1") || !strings.Contains(msg, "action=\"read\"") {
		t.Fatalf("missing session/read hint: %q", msg)
	}
	if !strings.Contains(msg, "echo hi") {
		t.Fatalf("missing command: %q", msg)
	}
}

func TestBackgroundExecCompletionQueuesWhenActive(t *testing.T) {
	resetExecNotifyState()
	t.Cleanup(resetExecNotifyState)

	BeginActiveAgentRun(42)
	defer EndActiveAgentRun(42)

	RegisterBackgroundExecHandler(func(evt ExecCompletionEvent) {
		if HasActiveAgentRun(evt.Owner.ChatKey) {
			EnqueueBackgroundExecNotice(evt.Owner.ChatKey, evt)
		}
	})

	emitBackgroundExecCompletion(ExecCompletionEvent{SessionID: "sess_a", Owner: ExecOwner{ChatKey: 42}, Command: "echo a", Success: true})

	got := DrainBackgroundExecNotices(42)
	if len(got) != 1 || got[0].SessionID != "sess_a" {
		t.Fatalf("unexpected notices: %#v", got)
	}
}

func TestRunExecBackgroundEmitsCompletion(t *testing.T) {
	resetExecNotifyState()
	t.Cleanup(resetExecNotifyState)

	ch := make(chan ExecCompletionEvent, 1)
	RegisterBackgroundExecHandler(func(evt ExecCompletionEvent) { ch <- evt })

	out, err := runExec(context.Background(), t.TempDir(), "echo hi", 10, 64, true, ExecOwner{ChatKey: 7, DeliveryChatID: 7, UserID: 7})
	if err != nil {
		t.Fatalf("runExec: %v", err)
	}
	m, _ := out.(map[string]any)
	if m["status"] != "running" {
		t.Fatalf("expected running, got %#v", out)
	}

	select {
	case evt := <-ch:
		if evt.SessionID == "" || evt.Owner.ChatKey != 7 {
			t.Fatalf("bad event: %#v", evt)
		}
		if !strings.Contains(evt.Command, "echo") {
			t.Fatalf("bad command: %#v", evt)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("timeout waiting for background completion event")
	}
}
