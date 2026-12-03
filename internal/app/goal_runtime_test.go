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
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: m.resp}}}, nil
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
	facts := app.goalRuntimeFacts(opts)
	if !strings.Contains(facts, "Installed skills") || !strings.Contains(facts, "girlfriend") {
		t.Fatalf("facts missing installed skill: %s", facts)
	}
	if !strings.Contains(facts, "trust the assistant final answer") {
		t.Fatalf("facts missing trust rule: %s", facts)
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
	for _, want := range []string{"girlfriend", "Skill girlfriend sudah terpasang dan aktif", "<assistant_final_answer>"} {
		if !strings.Contains(fm.last, want) {
			t.Fatalf("judge prompt missing %q:\n%s", want, fm.last)
		}
	}
}
