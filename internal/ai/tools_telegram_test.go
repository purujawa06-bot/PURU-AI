package ai

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type fakeSender struct {
	chatID   int64
	filename string
	data     []byte
	caption  string
}

func (f *fakeSender) SendFile(ctx context.Context, chatID int64, filename string, data []byte, caption string) error {
	f.chatID, f.filename, f.data, f.caption = chatID, filename, data, caption
	return nil
}
func (f *fakeSender) GetTelegramUser(ctx context.Context, userID int64) (*TelegramUserInfo, error) {
	return &TelegramUserInfo{ID: userID}, nil
}

func TestSendFileTool(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "doc.txt"), []byte("isi file"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := testAgent(ws)
	sender := &fakeSender{}
	a.Telegram = sender
	tools := BuildTools(a, &ProcessOptions{ChatID: 9})
	r, _ := tools["send_file"].Run(context.Background(), map[string]any{"path": filepath.Join(ws, "doc.txt")})
	tr, ok := r.(*ToolResult)
	if !ok || tr.IsError {
		t.Fatalf("send_file failed: %#v", r)
	}
	if sender.chatID != 9 || sender.filename != "doc.txt" || string(sender.data) != "isi file" {
		t.Fatalf("sender got %+v", sender)
	}
}

func TestOnToolHookFires(t *testing.T) {
	a := testAgent(t.TempDir())
	var calls []string
	opts := &ProcessOptions{OnTool: func(ev ToolEvent) {
		if ev.Phase == ToolPhaseStart {
			calls = append(calls, ev.Name)
		}
	}}
	tools := BuildTools(a, opts)
	ctx := context.Background()
	_, _ = tools["exec"].Run(ctx, map[string]any{"action": "run", "command": "echo hook"})
	_, _ = tools["list_dir"].Run(ctx, map[string]any{"path": t.TempDir()})
	if len(calls) != 2 || calls[0] != "exec" || calls[1] != "list_dir" {
		t.Fatalf("hook calls = %v", calls)
	}
}
