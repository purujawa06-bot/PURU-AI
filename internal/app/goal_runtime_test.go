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
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

func goalTextMsg(role, text string) *messages.Message {
	m := &messages.Message{Role: role}
	messages.SetContentString(m, text)
	return m
}

func TestRoundHistorySlicesFromKickoffMarker(t *testing.T) {
	history := []*messages.Message{
		goalTextMsg("user", "old request"),
		goalTextMsg("assistant", "old answer"),
		goalTextMsg("user", "A goal is now active for this session. Work toward it until it is met.\n\n<untrusted_objective>x</untrusted_objective>"),
		goalTextMsg("user", "lanjutkan"),
		goalTextMsg("assistant", "working"),
	}
	got := roundHistory(history, "lanjutkan")
	if len(got) != 3 || got[0] != history[2] {
		t.Fatalf("expected slice from kickoff marker, got %d msgs", len(got))
	}
	// Continuation marker wins as the last marker.
	history2 := append(append([]*messages.Message{}, history...), goalTextMsg("user", "Continue working toward the active goal.\n\nReviewer feedback: retry"))
	got2 := roundHistory(history2, "lanjutkan")
	if len(got2) != 1 || got2[0] != history2[len(history2)-1] {
		t.Fatalf("expected slice from continuation marker, got %d msgs", len(got2))
	}
}

func TestRoundHistoryFallsBackToLastUser(t *testing.T) {
	history := []*messages.Message{
		goalTextMsg("user", "first"),
		goalTextMsg("assistant", "answer one"),
		goalTextMsg("user", "second"),
		goalTextMsg("assistant", "answer two"),
	}
	got := roundHistory(history, "third")
	if len(got) != 2 || got[0] != history[2] {
		t.Fatalf("expected slice from last user, got %d msgs", len(got))
	}
	noUser := []*messages.Message{goalTextMsg("assistant", "only")}
	if got := roundHistory(noUser, "third"); len(got) != 1 {
		t.Fatalf("expected history as-is, got %d msgs", len(got))
	}
}

type fakeJudgeModel struct {
	resp string
	last string
}

func (m *fakeJudgeModel) Call(context.Context, string, ...llms.CallOption) (string, error) {
	return m.resp, nil
}
func (m *fakeJudgeModel) GenerateContent(_ context.Context, msgs []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	if len(msgs) > 0 && len(msgs[0].Parts) > 0 {
		if t, ok := msgs[0].Parts[0].(llms.TextContent); ok {
			m.last = t.Text
		}
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{
		ToolCalls: []llms.ToolCall{{Type: "function", FunctionCall: &llms.FunctionCall{Name: "submit_verdict", Arguments: m.resp}}},
	}}}, nil
}

func TestGoalRuntimeFactsIncludeActiveSkill(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	ws := t.TempDir()
	skillDir := filepath.Join(ws, "skills", "girlfriend")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: girlfriend\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Workspace: ws, MaxIterations: 5, Lang: "en"}
	fm := &fakeJudgeModel{resp: `{"verdict":"done","reason":"ok"}`}
	agent := &ai.Agent{Client: fm, Config: cfg}
	app := New(cfg, nil, nil, agent, nil)
	opts := &ai.ProcessOptions{ChatID: 1}
	facts := app.goalRuntimeFacts(opts, "install skill girlfriend")
	if !strings.Contains(facts, "Installed skills") || !strings.Contains(facts, "girlfriend") {
		t.Fatalf("facts missing installed skill: %s", facts)
	}
	if !strings.Contains(facts, "Verdict rules are defined in the judge prompt") {
		t.Fatalf("facts missing neutral verdict line: %s", facts)
	}
	if strings.Contains(facts, "trust the assistant final answer") {
		t.Fatalf("facts must not contain old trust rule: %s", facts)
	}
	// Unrelated hint: skills must be omitted.
	facts = app.goalRuntimeFacts(opts, "ringkas artikel ini")
	if strings.Contains(facts, "Installed skills") || strings.Contains(facts, "girlfriend") {
		t.Fatalf("skills leaked for unrelated hint: %s", facts)
	}
}

func TestJudgeGoalPassesFinalAnswerAndFacts(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	ws := t.TempDir()
	skillDir := filepath.Join(ws, "skills", "girlfriend")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: girlfriend\ndescription: test\n---\nbody\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Workspace: ws, MaxIterations: 5, Lang: "en"}
	fm := &fakeJudgeModel{resp: `{"verdict":"done","reason":"ok"}`}
	agent := &ai.Agent{Client: fm, Config: cfg}
	app := New(cfg, nil, nil, agent, nil)
	st := goal.NewState("Memasang skill girlfriend", config.DefaultGoalMaxRounds)
	res, err := app.judgeGoal(context.Background(), 1, st, nil, "pasang skill", nil, "Skill girlfriend sudah terpasang dan aktif", &ai.ProcessOptions{ChatID: 1})
	if err != nil {
		t.Fatalf("judgeGoal: %v", err)
	}
	if res.Verdict != "done" {
		t.Fatalf("verdict=%q", res.Verdict)
	}
	for _, want := range []string{"girlfriend", "Skill girlfriend sudah terpasang dan aktif", "<assistant_final_answer>", "claiming the goal is met is not evidence"} {
		if !strings.Contains(fm.last, want) {
			t.Fatalf("judge prompt missing %q:\n%s", want, fm.last)
		}
	}
	if strings.Contains(fm.last, "primary source of truth") {
		t.Fatalf("action goal must use evidence prompt, not trust-final:\n%s", fm.last)
	}
}

func TestJudgeGoalConversationalTrustsFinalAnswer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	ws := t.TempDir()
	cfg := &config.Config{Workspace: ws, MaxIterations: 5, Lang: "en"}
	fm := &fakeJudgeModel{resp: `{"verdict":"done","reason":"answered"}`}
	agent := &ai.Agent{Client: fm, Config: cfg}
	app := New(cfg, nil, nil, agent, nil)
	st := goal.NewState("Jawab sapaan user", config.DefaultGoalMaxRounds)
	res, err := app.judgeGoal(context.Background(), 1, st, nil, "halo apa kabar", nil, "Halo, kabar baik!", &ai.ProcessOptions{ChatID: 1})
	if err != nil {
		t.Fatalf("judgeGoal: %v", err)
	}
	if res.Verdict != "done" {
		t.Fatalf("verdict=%q", res.Verdict)
	}
	if !strings.Contains(fm.last, "primary source of truth") {
		t.Fatalf("conversational judge prompt missing trust-final rule:\n%s", fm.last)
	}
	if strings.Contains(fm.last, "claiming the goal is met is not evidence") {
		t.Fatalf("conversational prompt must not contain evidence rule:\n%s", fm.last)
	}
}
