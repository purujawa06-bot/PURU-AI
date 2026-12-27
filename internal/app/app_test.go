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
	for _, c := range []string{"/help", "/menu", "/help@bot", "/clear", "/token", "/stop", "/stop@bot", "/sched", "/sched remove abc", "/skills", "/model", "/model@bot", "/model gemini-flash", "/goal", "/settings", "/settings@bot", "/start", "/cancel", "/init", "/init@bot"} {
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

// recordingSummarizer captures the flattened summarizer request so tests can
// assert which objective/context a compaction transcript carried.
type recordingSummarizer struct {
	summary string
	input   string
}

func (s *recordingSummarizer) GenerateContent(ctx context.Context, msgs []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	s.input = transcriptText(msgs)
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: s.summary}}}, nil
}

func (s *recordingSummarizer) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	return s.summary, nil
}

func transcriptText(msgs []llms.MessageContent) string {
	var b strings.Builder
	for _, m := range msgs {
		for _, p := range m.Parts {
			if t, ok := p.(llms.TextContent); ok {
				b.WriteString(t.Text)
				b.WriteString("\n")
			}
		}
	}
	return b.String()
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
	got := a.maybeCompact(context.Background(), 42, stored, "halo, bahas topik A yang panjang")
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
	if got := a.maybeCompact(context.Background(), 1, stored, "hai yang panjang"); len(got) != 1 || got[0] != stored[0] {
		t.Fatalf("gagal summarize harus pertahankan history")
	}
}

func TestMaybeCompactBelowLimit(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 30000}
	hist := history.New(t.TempDir())
	a := New(cfg, nil, hist, nil, memory.New(ws))
	stored := []*messages.Message{userTextMsg("hai")}
	if got := a.maybeCompact(context.Background(), 1, stored, "hai"); len(got) != 1 || got[0] != stored[0] {
		t.Fatalf("di bawah limit harus dikembalikan utuh")
	}
}

const testSummary = "## Objective\n- hapus semua lagu\n\n## Requirements\n- (none)\n\n## Decisions\n- (none)\n\n## Work State\n### Completed\n- (none)\n### Active\n- (none)\n### Blocked\n- (none)\n\n## Next Move\n1. (none)\n\n## Relevant Files\n- (none)\n\n## Important Context\n- (none)"

// Pre-turn compaction without an active /goal goal must not pin the
// incoming prompt as a goal: the prompt reaches the summarizer as the
// latest user message, alongside the previous summary, so the summarizer
// itself decides whether the objective is kept or superseded.
func TestPreTurnCompactWithoutGoalDoesNotPinIncomingPrompt(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ws := t.TempDir()
	// Legacy limit 5000: the long assistant message below forces the trigger,
	// while the summarizer input budget (min(75% window, trigger)) stays wide
	// enough that the transcript keeps every entry instead of collapsing to
	// the pinned prefix at the omit-oldest level.
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 5000}
	hist := history.New(t.TempDir())
	mem := memory.New(ws)
	rec := &recordingSummarizer{summary: testSummary}
	mem.Model = rec
	a := New(cfg, nil, hist, &ai.Agent{Client: mem.Model, Config: cfg}, mem)

	stale := memory.CheckpointMessage("## Objective\n- download lagu\n\n## Work State\n### Completed\n- lagu terunduh")
	assistant := &messages.Message{Role: "assistant"}
	messages.SetContentString(assistant, "lagu sudah diunduh "+strings.Repeat("panjang sekali ", 2500))
	stored := []*messages.Message{stale, userTextMsg("download lagu"), assistant}

	a.maybeCompact(context.Background(), 987654321, stored, "hapus semua lagu")

	// Neither the incoming prompt nor the old objective may be pinned as a
	// /goal goal: there is no active goal, so nothing gets the pinned marker.
	if strings.Contains(rec.input, memory.PinnedGoalPrefix+"hapus semua lagu") {
		t.Fatalf("prompt baru tidak boleh dipin sebagai goal:\n%s", rec.input)
	}
	if strings.Contains(rec.input, memory.PinnedGoalPrefix+"download lagu") {
		t.Fatalf("objective lama tidak boleh dipin sebagai goal aktif:\n%s", rec.input)
	}
	// Both must reach the summarizer as readable context: the previous
	// summary (for merge/keep-vs-supersede) and the latest user message.
	if !strings.Contains(rec.input, memory.PreviousSummaryPrefix) || !strings.Contains(rec.input, "download lagu") {
		t.Fatalf("ringkasan sebelumnya harus ikut ke transcript summarizer:\n%s", rec.input)
	}
	if !strings.Contains(rec.input, "hapus semua lagu") {
		t.Fatalf("prompt baru harus ikut sebagai pesan user terakhir:\n%s", rec.input)
	}
	// And no persistent goal may appear from compaction.
	if st := loadGoalState(987654321); st != nil {
		t.Fatalf("compaction must not create a goal, state=%+v", st)
	}
}

// An active goal stays authoritative for the summary; the incoming prompt must
// not replace it.
func TestPreTurnCompactPrefersActiveGoalOverPrompt(t *testing.T) {
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, HistoryTokenLimit: 1}
	hist := history.New(t.TempDir())
	mem := memory.New(ws)
	rec := &recordingSummarizer{summary: testSummary}
	mem.Model = rec
	a := New(cfg, nil, hist, &ai.Agent{Client: mem.Model, Config: cfg}, mem)

	stored := []*messages.Message{userTextMsg("kerja sebelumnya")}
	a.runCompact(context.Background(), 987654322, stored, "goal aktif", "prompt baru")

	if !strings.Contains(rec.input, memory.PinnedGoalPrefix+"goal aktif") {
		t.Fatalf("goal aktif harus jadi objective summary:\n%s", rec.input)
	}
	if strings.Contains(rec.input, memory.PinnedGoalPrefix+"prompt baru") {
		t.Fatalf("prompt tidak boleh menggantikan goal aktif:\n%s", rec.input)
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
	got := FormatSkillsList(i18n.M(i18n.EN), installed)
	if !strings.Contains(got, "find-skills") || !strings.Contains(got, "skill-creator") {
		t.Fatalf("skills missing: %q", got)
	}
	if strings.Contains(got, "Active") {
		t.Fatalf("active must not be shown: %q", got)
	}
	if got := FormatSkillsList(i18n.M(i18n.EN), nil); !strings.Contains(got, "No skills installed") {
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
