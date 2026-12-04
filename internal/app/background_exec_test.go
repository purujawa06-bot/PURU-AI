package app

import (
	"context"
	"testing"
	"time"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/history"
)

type notifyStubModel struct{}

func (notifyStubModel) GenerateContent(_ context.Context, _ []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "noted", StopReason: "stop"}}}, nil
}
func (notifyStubModel) Call(_ context.Context, _ string, _ ...llms.CallOption) (string, error) {
	return "noted", nil
}

func TestBackgroundExecNotifyFlushesWhenBusyClears(t *testing.T) {
	cfg := &config.Config{Workspace: t.TempDir(), MaxIterations: 2}
	agent := &ai.Agent{Client: notifyStubModel{}, Config: cfg}
	hist := history.New(t.TempDir())
	a := &App{cfg: cfg, agent: agent, hist: hist}
	a.registerBackgroundExecHandler()

	userID := int64(99)
	sess := &busySession{cancel: func() {}}
	if !a.tryAcquire(userID, sess) {
		t.Fatal("acquire")
	}

	evt := ai.ExecCompletionEvent{
		SessionID: "sess_1",
		Command:   "sleep 1",
		Owner:     ai.ExecOwner{ChatKey: userID, DeliveryChatID: userID, UserID: userID, Channel: "telegram"},
		ExitCode:  0,
		Ok:        true,
	}
	a.handleBackgroundExecCompletion(evt)

	// While busy, it should be queued, not lost.
	got := ai.DrainBackgroundExecNotices(userID)
	if len(got) != 1 {
		a.releaseCancel(userID, sess)
		t.Fatalf("expected queued notice while busy, got %d", len(got))
	}
	// put back
	for _, e := range got {
		ai.EnqueueBackgroundExecNotice(userID, e)
	}

	a.releaseCancel(userID, sess)
	a.flushPendingBackgroundExecNotices(ai.ExecOwner{ChatKey: userID, DeliveryChatID: userID, UserID: userID, Channel: "telegram"})

	// flush spawns async; wait for queue to be drained by notifier
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(ai.DrainBackgroundExecNotices(userID)) == 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if leftover := ai.DrainBackgroundExecNotices(userID); len(leftover) != 0 {
		t.Fatalf("notices should be delivered/drained, leftover=%d", len(leftover))
	}
}

func TestBackgroundExecNotifyRetriesWhenBusy(t *testing.T) {
	cfg := &config.Config{Workspace: t.TempDir(), MaxIterations: 2}
	agent := &ai.Agent{Client: notifyStubModel{}, Config: cfg}
	hist := history.New(t.TempDir())
	a := &App{cfg: cfg, agent: agent, hist: hist}
	a.registerBackgroundExecHandler()

	userID := int64(100)
	sess := &busySession{cancel: func() {}}
	if !a.tryAcquire(userID, sess) {
		t.Fatal("acquire")
	}

	evt := ai.ExecCompletionEvent{
		SessionID: "sess_retry",
		Command:   "echo hi",
		Owner:     ai.ExecOwner{ChatKey: userID, DeliveryChatID: userID, UserID: userID, Channel: "telegram"},
		ExitCode:  0,
		Ok:        true,
	}

	// Force spawn path: not active run, but busy. handle enqueues; then we manually spawn.
	a.handleBackgroundExecCompletion(evt)
	// drain and spawn directly to exercise retry in spawnBackgroundExecNotifications
	queued := ai.DrainBackgroundExecNotices(userID)
	if len(queued) == 0 {
		a.releaseCancel(userID, sess)
		t.Fatal("expected queued")
	}
	a.spawnBackgroundExecNotifications(ai.ExecOwner{ChatKey: userID, DeliveryChatID: userID, UserID: userID, Channel: "telegram"}, queued)

	// release busy shortly after; notifier should retry and deliver
	time.Sleep(500 * time.Millisecond)
	a.releaseCancel(userID, sess)

	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if len(ai.DrainBackgroundExecNotices(userID)) == 0 {
			// may have been delivered; ensure notifier finished
			if _, ok := a.notifyRun.Load(userID); !ok {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	if leftover := ai.DrainBackgroundExecNotices(userID); len(leftover) != 0 {
		t.Fatalf("leftover notices=%d", len(leftover))
	}
}
