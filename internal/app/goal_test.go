package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/goal"
)

type fakeClassifyModel struct {
	resp     string
	calls    int
	lastText string
}

func (m *fakeClassifyModel) Call(context.Context, string, ...llms.CallOption) (string, error) {
	return m.resp, nil
}
func (m *fakeClassifyModel) GenerateContent(_ context.Context, msgs []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	m.calls++
	var b strings.Builder
	for _, msg := range msgs {
		for _, p := range msg.Parts {
			if t, ok := p.(llms.TextContent); ok {
				b.WriteString(t.Text)
			}
		}
	}
	m.lastText = b.String()
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: m.resp}}}, nil
}

func TestGoalStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	chatID := int64(42)

	if err := saveGoal(chatID, "Ringkas website example.com"); err != nil {
		t.Fatalf("saveGoal: %v", err)
	}
	if got := loadGoal(chatID); got != "Ringkas website example.com" {
		t.Fatalf("loadGoal=%q", got)
	}
	st := loadGoalState(chatID)
	if st == nil || st.Status != goal.StatusActive {
		t.Fatalf("state=%+v", st)
	}
	if err := clearGoal(chatID); err != nil {
		t.Fatalf("clearGoal: %v", err)
	}
	if got := loadGoal(chatID); got != "" {
		t.Fatalf("expected empty, got %q", got)
	}
}

func TestGoalLegacyTxtMigration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	chatID := int64(7)
	goalDir := filepath.Join(dir, ".puru", "goal")
	if err := os.MkdirAll(goalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goalDir, "7.txt"), []byte("legacy goal"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := goal.Load(chatID)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if st == nil || st.Objective != "legacy goal" || st.Status != goal.StatusActive {
		t.Fatalf("state=%+v", st)
	}
	if _, err := os.Stat(filepath.Join(goalDir, "7.txt")); !os.IsNotExist(err) {
		t.Fatalf("legacy txt should be removed, err=%v", err)
	}
	// Migrated state lives in SQLite and survives a reload.
	st2, err := goal.Load(chatID)
	if err != nil || st2 == nil || st2.Objective != "legacy goal" {
		t.Fatalf("reload after migration: %v %+v", err, st2)
	}
}

func testAppWithFakeModel(t *testing.T, resp string) (*App, *fakeClassifyModel) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, MaxIterations: 5, Lang: "en"}
	fm := &fakeClassifyModel{resp: resp}
	agent := &ai.Agent{Client: fm, Config: cfg}
	return New(cfg, nil, nil, agent, nil), fm
}

func TestEnsureGoalAtMidRunCompact_CreatesWhenNone(t *testing.T) {
	a, fm := testAppWithFakeModel(t, `{"action":"new","objective":"Fix bug","reason":"task"}`)
	got := a.ensureGoalAtMidRunCompact(context.Background(), 1, "tolong fix bug", "", &ai.ProcessOptions{ChatID: 1})
	if got != "Fix bug" {
		t.Fatalf("got %q", got)
	}
	if fm.calls != 1 {
		t.Fatalf("calls=%d", fm.calls)
	}
	st := loadGoalState(1)
	if st == nil || st.Status != goal.StatusActive || st.Objective != "Fix bug" {
		t.Fatalf("state=%+v", st)
	}
}

func TestEnsureGoalAtMidRunCompact_NoneDoesNotSave(t *testing.T) {
	a, fm := testAppWithFakeModel(t, `{"action":"none","reason":"small talk"}`)
	got := a.ensureGoalAtMidRunCompact(context.Background(), 11, "apa kabar", "", &ai.ProcessOptions{ChatID: 11})
	if got != "" {
		t.Fatalf("got %q", got)
	}
	if fm.calls != 1 {
		t.Fatalf("calls=%d", fm.calls)
	}
	if st := loadGoalState(11); st != nil {
		t.Fatalf("none must not save a goal, state=%+v", st)
	}
}

func TestEnsureGoalAtMidRunCompact_NoneKeepsPaused(t *testing.T) {
	a, fm := testAppWithFakeModel(t, `{"action":"none","reason":"small talk"}`)
	st := goal.NewState("Old goal", config.DefaultGoalMaxRounds)
	st.Status = goal.StatusPaused
	if err := goal.Save(12, st); err != nil {
		t.Fatal(err)
	}
	got := a.ensureGoalAtMidRunCompact(context.Background(), 12, "apa kabar", "", &ai.ProcessOptions{ChatID: 12})
	if got != "" {
		t.Fatalf("got %q", got)
	}
	if fm.calls != 1 {
		t.Fatalf("calls=%d", fm.calls)
	}
	ns := loadGoalState(12)
	if ns == nil || ns.Status != goal.StatusPaused || ns.Objective != "Old goal" {
		t.Fatalf("none must not save/clear paused goal, state=%+v", ns)
	}
}

func TestEnsureGoalAtMidRunCompact_ActiveNoLLM(t *testing.T) {
	a, fm := testAppWithFakeModel(t, `{"action":"new","objective":"X","reason":"x"}`)
	st := goal.NewState("Keep this", config.DefaultGoalMaxRounds)
	if err := goal.Save(2, st); err != nil {
		t.Fatal(err)
	}
	got := a.ensureGoalAtMidRunCompact(context.Background(), 2, "pesan baru", "", &ai.ProcessOptions{ChatID: 2})
	if got != "Keep this" {
		t.Fatalf("got %q", got)
	}
	if fm.calls != 0 {
		t.Fatalf("expected no LLM call, got %d", fm.calls)
	}
}

func TestEnsureGoalAtMidRunCompact_PausedOverwritten(t *testing.T) {
	a, fm := testAppWithFakeModel(t, `{"action":"new","objective":"New goal","reason":"new task"}`)
	st := goal.NewState("Old goal", config.DefaultGoalMaxRounds)
	st.Status = goal.StatusPaused
	st.Rounds = 4
	st.Stalls = 2
	if err := goal.Save(3, st); err != nil {
		t.Fatal(err)
	}
	got := a.ensureGoalAtMidRunCompact(context.Background(), 3, "kerjakan hal baru", "", &ai.ProcessOptions{ChatID: 3})
	if got != "New goal" {
		t.Fatalf("got %q", got)
	}
	if fm.calls != 1 {
		t.Fatalf("calls=%d", fm.calls)
	}
	ns := loadGoalState(3)
	if ns == nil || ns.Status != goal.StatusActive || ns.Objective != "New goal" || ns.Rounds != 0 || ns.Stalls != 0 {
		t.Fatalf("state=%+v", ns)
	}
}

func TestEnsureGoalAtMidRunCompact_BlockedOverwritten(t *testing.T) {
	a, fm := testAppWithFakeModel(t, `{"action":"new","objective":"New goal","reason":"new task"}`)
	st := goal.NewState("Old goal", config.DefaultGoalMaxRounds)
	st.Status = goal.StatusBlocked
	if err := goal.Save(4, st); err != nil {
		t.Fatal(err)
	}
	got := a.ensureGoalAtMidRunCompact(context.Background(), 4, "kerjakan hal baru", "", &ai.ProcessOptions{ChatID: 4})
	if got != "New goal" {
		t.Fatalf("got %q", got)
	}
	if fm.calls != 1 {
		t.Fatalf("calls=%d", fm.calls)
	}
	ns := loadGoalState(4)
	if ns == nil || ns.Status != goal.StatusActive {
		t.Fatalf("state=%+v", ns)
	}
}

func TestEnsureGoalAtMidRunCompact_Disabled(t *testing.T) {
	a, fm := testAppWithFakeModel(t, `{"action":"new","objective":"X","reason":"x"}`)
	enabled := false
	a.cfg.Goal = &config.GoalConfig{Enabled: &enabled}
	got := a.ensureGoalAtMidRunCompact(context.Background(), 5, "do something", "", &ai.ProcessOptions{ChatID: 5})
	if got != "" {
		t.Fatalf("got %q", got)
	}
	if fm.calls != 0 {
		t.Fatalf("calls=%d", fm.calls)
	}
	if st := loadGoalState(5); st != nil {
		t.Fatalf("state=%+v", st)
	}
}

func TestEnsureGoalAtMidRunCompact_PassesTranscript(t *testing.T) {
	a, fm := testAppWithFakeModel(t, `{"action":"new","objective":"Mengirim daftar lagu On My Way yang sudah disusun ke chat user ini","reason":"context"}`)
	transcript := "user: Cari lagu On My Way\n\nassistant: 1. Alan Walker - On My Way\n2. Sabrina Carpenter - On My Way\n\nuser: kirim ke sini"
	got := a.ensureGoalAtMidRunCompact(context.Background(), 6, "kirim ke sini", transcript, &ai.ProcessOptions{ChatID: 6})
	if got == "" {
		t.Fatalf("expected objective")
	}
	if fm.calls != 1 {
		t.Fatalf("calls=%d", fm.calls)
	}
	if !strings.Contains(fm.lastText, "<conversation>") || !strings.Contains(fm.lastText, "Alan Walker - On My Way") {
		t.Fatalf("classifier prompt missing conversation transcript:\n%s", fm.lastText)
	}
	if !strings.Contains(fm.lastText, "kirim ke sini") {
		t.Fatalf("classifier prompt missing user message:\n%s", fm.lastText)
	}
}
