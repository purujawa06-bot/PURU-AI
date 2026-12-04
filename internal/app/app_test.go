package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/history"
	"github.com/purujawa06-bot/PURU-AI/internal/i18n"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

func TestIsCommandMenu(t *testing.T) {
	for _, c := range []string{"/help", "/menu", "/start", "/start@bot", "/help@bot", "/clear", "/token", "/stop", "/stop@bot", "/sched", "/sched remove abc", "/skills", "/model", "/model@bot", "/model gemini-flash", "/goal"} {
		if !isCommand(c) {
			t.Errorf("%q should be recognized as command", c)
		}
	}
	for _, c := range []string{"/reset", "halo"} {
		if isCommand(c) {
			t.Errorf("%q should not be recognized as command", c)
		}
	}
}

func TestTokenInfoPercent(t *testing.T) {
	got := tokenInfo(i18n.M(i18n.EN), 15000, 30000, 40000, true, 75, 10, 4000)
	if !strings.Contains(got, "15,000 / 30,000") || !strings.Contains(got, "50.0%") {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(got, "40,000") || !strings.Contains(strings.ToLower(got), "assumed") {
		t.Fatalf("missing window: %q", got)
	}
	if !strings.Contains(got, "30,000") || !strings.Contains(got, "75%") || !strings.Contains(got, "4,000") || !strings.Contains(got, "10%") {
		t.Fatalf("missing policy: %q", got)
	}
	got = tokenInfo(i18n.M(i18n.EN), 0, 30000, 40000, true, 75, 10, 4000)
	if !strings.Contains(got, "0 / 30,000") || !strings.Contains(got, "0.0%") {
		t.Fatalf("got %q", got)
	}
}

func TestFmtInt(t *testing.T) {
	cases := map[int]string{0: "0", 999: "999", 1000: "1,000", 30000: "30,000", 1234567: "1,234,567"}
	for in, want := range cases {
		if got := fmtInt(in); got != want {
			t.Errorf("fmtInt(%d) = %q, want %q", in, got, want)
		}
	}
}

func userTextMsg(s string) *messages.Message {
	m := &messages.Message{Role: "user"}
	messages.SetContentString(m, s)
	return m
}

type stubSummarizer struct{ summary string }

func (s *stubSummarizer) GenerateContent(ctx context.Context, msgs []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: s.summary}}}, nil
}

func (s *stubSummarizer) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	return s.summary, nil
}

type errSummarizer struct{}

func (errSummarizer) GenerateContent(ctx context.Context, msgs []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	return nil, errors.New("boom")
}

func (errSummarizer) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	return "", errors.New("boom")
}

func TestMaybeCompactSummarizesKeepsRecentTailInjects(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 1} // paksa trigger
	hist := history.New(t.TempDir())
	mem := memory.New(ws)
	mem.Model = &stubSummarizer{summary: "## Objective\n- bahas topik A\n\n## Requirements\n- (none)\n\n## Decisions\n- (none)\n\n## Work State\n### Completed\n- (none)\n### Active\n- (none)\n### Blocked\n- (none)\n\n## Next Move\n1. lanjut topik A\n\n## Relevant Files\n- (none)\n\n## Important Context\n- (none)"}
	a := New(cfg, nil, hist, &ai.Agent{Client: mem.Model, Config: cfg}, mem)

	assistant := &messages.Message{Role: "assistant"}
	messages.SetContentString(assistant, "jawaban lama")
	stored := []*messages.Message{
		userTextMsg("lama, harus ikut diringkas"),
		assistant,
		userTextMsg("halo, bahas topik A yang panjang"),
	}
	got := a.maybeCompact(context.Background(), 42, stored)
	if len(got) == 0 || got[len(got)-1].Text() != "halo, bahas topik A yang panjang" {
		t.Fatalf("harus sisakan tail terakhir, got %+v", got)
	}
	if saved := hist.Get(42); len(saved) == 0 || saved[len(saved)-1].Text() != "halo, bahas topik A yang panjang" {
		t.Fatalf("history harus sisakan tail terakhir, got %+v", saved)
	}
	if !memory.IsCheckpoint(got[0]) {
		t.Fatalf("history harus diawali checkpoint, got %+v", got[0])
	}
	if cp := memory.CheckpointSummary(got); !strings.Contains(cp, "## Objective") {
		t.Fatalf("checkpoint summary missing, got %q", cp)
	}
	sys := a.renderedSystem()
	if strings.Contains(sys, "CONTEXT_SUMMARY:") {
		t.Fatalf("summary tidak boleh di-inject ke system prompt: %q", sys)
	}
	if data, err := os.ReadFile(filepath.Join(ws, "memory", "MEMORY.md")); err == nil {
		if strings.Contains(string(data), "topik A") {
			t.Errorf("MEMORY.md tidak boleh disentuh compact")
		}
	}
}

func TestMaybeCompactFailsClosed(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 1}
	hist := history.New(t.TempDir())
	mem := memory.New(ws)
	mem.Model = errSummarizer{}
	a := New(cfg, nil, hist, &ai.Agent{Client: mem.Model, Config: cfg}, mem)
	stored := []*messages.Message{userTextMsg("hai yang panjang")}
	if got := a.maybeCompact(context.Background(), 1, stored); len(got) != 1 || got[0] != stored[0] {
		t.Fatalf("gagal summarize harus pertahankan history")
	}
}

func TestMaybeCompactBelowLimit(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 30000}
	hist := history.New(t.TempDir())
	a := New(cfg, nil, hist, nil, memory.New(ws))
	stored := []*messages.Message{userTextMsg("hai")}
	if got := a.maybeCompact(context.Background(), 1, stored); len(got) != 1 || got[0] != stored[0] {
		t.Fatalf("di bawah limit harus dikembalikan utuh")
	}
}

func TestHandleBlocksUnauthorized(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, TelegramAllowedUsers: []int64{111}}
	hist := history.New(t.TempDir())
	a := New(cfg, nil, hist, nil, memory.New(ws))
	upd := &telegram.Update{Message: &telegram.Message{
		MessageID: 1,
		From:      &telegram.User{ID: 999},
		Chat:      &telegram.Chat{ID: 999},
		Text:      "halo",
	}}
	if err := a.Handle(context.Background(), upd); err != nil {
		t.Fatalf("Handle unauthorized harus nil, got %v", err)
	}
	if got := hist.Get(999); len(got) != 0 {
		t.Fatalf("unauthorized tidak boleh menulis history, got %+v", got)
	}
}

// /stop with no running process should be false (nothing stopped).
func TestStopUserIdle(t *testing.T) {
	ws := t.TempDir()
	a := New(&config.Config{Workspace: ws}, nil, history.New(t.TempDir()), nil, memory.New(ws))
	if a.stopUser(7) {
		t.Fatalf("stopUser idle harus false")
	}
}

// /stop must cancel the session and release the busy guard; a newer session
// started afterwards must not be evicted by the old goroutine.
func TestStopUserCancelsAndReleases(t *testing.T) {
	ws := t.TempDir()
	a := New(&config.Config{Workspace: ws}, nil, history.New(t.TempDir()), nil, memory.New(ws))
	_, cancel := context.WithCancel(context.Background())
	old := &busySession{cancel: cancel}
	if !a.tryAcquire(7, old) {
		t.Fatalf("tryAcquire harus berhasil")
	}
	if !a.stopUser(7) {
		t.Fatalf("stopUser harus true saat ada sesi")
	}
	if _, ok := a.busy.Load(int64(7)); ok {
		t.Fatalf("busy harus dilepas setelah /stop")
	}
	// Sesi baru mulai; goroutine lama yang selesai belakangan tak boleh
	// menendang entry baru (releaseCancel hanya hapus pointer miliknya).
	_, cancel2 := context.WithCancel(context.Background())
	cur := &busySession{cancel: cancel2}
	if !a.tryAcquire(7, cur) {
		t.Fatalf("tryAcquire sesi baru harus berhasil")
	}
	a.releaseCancel(7, old)
	if v, ok := a.busy.Load(int64(7)); !ok || v != any(cur) {
		t.Fatalf("releaseCancel sesi lama tak boleh hapus sesi baru")
	}
	a.releaseCancel(7, cur)
	if _, ok := a.busy.Load(int64(7)); ok {
		t.Fatalf("releaseCancel sesi sendiri harus melepas")
	}
	if a.stopUser(7) {
		t.Fatalf("stopUser kedua harus false")
	}
}

// Round 21: groups stay silent except /ai. isCommand keeps 4 instant commands.
func TestIsCommandIgnoresAI(t *testing.T) {
	for _, c := range []string{"/ai halo", "/ai@bot halo", "/ai"} {
		if isCommand(c) {
			t.Errorf("%q bukan command instan, harus false", c)
		}
	}
}

func TestIsGroupChat(t *testing.T) {
	if !isGroupChat("group") || !isGroupChat("supergroup") {
		t.Fatalf("group/supergroup harus true")
	}
	for _, c := range []string{"private", "channel", ""} {
		if isGroupChat(c) {
			t.Errorf("%q harus false", c)
		}
	}
}

func TestParseAICommand(t *testing.T) {
	cases := map[string]struct {
		ok   bool
		rest string
	}{
		"/ai halo":        {true, "halo"},
		"/ai  halo dunia": {true, "halo dunia"},
		"/ai@bot halo":    {true, "halo"},
		"/ai@bot":         {true, ""},
		"/ai":             {true, ""},
		"/aid bukan":      {false, ""},
		"/aix":            {false, ""},
		"halo /ai":        {false, ""},
		"halo":            {false, ""},
	}
	for in, want := range cases {
		rest, ok := parseAICommand(in)
		if ok != want.ok || rest != want.rest {
			t.Errorf("parseAICommand(%q) = (%q,%v), want (%q,%v)", in, rest, ok, want.rest, want.ok)
		}
	}
}

func TestFormatSkillsList(t *testing.T) {
	installed := []workspace.SkillInfo{
		{Name: "find-skills", Description: "Discover skills"},
		{Name: "skill-creator", Description: "Author skills"},
	}
	got := FormatSkillsList(i18n.M(i18n.EN), installed, []string{"find-skills"})
	if !strings.Contains(got, "●") || !strings.Contains(got, "find-skills") || !strings.Contains(got, "○") || !strings.Contains(got, "skill-creator") {
		t.Fatalf("marks wrong: %q", got)
	}
	if !strings.Contains(got, "Active") || !strings.Contains(got, "find-skills") {
		t.Fatalf("active missing: %q", got)
	}
	if got := FormatSkillsList(i18n.M(i18n.EN), nil, nil); !strings.Contains(got, "No skills installed") {
		t.Fatalf("empty must hint install: %q", got)
	}
}

func TestModelCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ws := t.TempDir()
	cfg := &config.Config{
		Workspace:         ws,
		HistoryTokenLimit: 30000,
		Model: config.ModelConfig{
			Provider: "openai",
			BaseURL:  "http://m/v1",
			APIKey:   "k",
			Default:  "gpt-4o-mini",
			Models: []config.ModelEntry{
				{Name: "gpt-4o-mini", Model: "gpt-4o-mini", Provider: "openai"},
				{Name: "gpt-4o", Model: "gpt-4o", Provider: "openai"},
			},
		},
	}
	reg, err := ai.NewModelRegistry(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	hist := history.New(t.TempDir())
	a := New(cfg, nil, hist, &ai.Agent{Client: reg.Default(), Models: reg, Config: cfg}, memory.New(ws))

	msg := &telegram.Message{Text: "/model", From: &telegram.User{ID: 42}, Chat: &telegram.Chat{ID: 42}}
	// handleModelCommand uses safeReply which needs tg; with nil tg it may fail.
	// Instead test the helper logic directly.
	if got := loadModelName(42); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
	if err := saveModelName(42, "gpt-4o"); err != nil {
		t.Fatal(err)
	}
	if got := loadModelName(42); got != "gpt-4o" {
		t.Fatalf("got %q", got)
	}
	if err := clearModelName(42); err != nil {
		t.Fatal(err)
	}
	if got := loadModelName(42); got != "" {
		t.Fatalf("expected empty after clear, got %q", got)
	}
	_ = a
	_ = msg
}
