package app

import (
	"context"
	"log"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	goalpkg "github.com/purujawa06-bot/PURU-AI/internal/goal"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
	"github.com/tmc/langchaingo/llms"
)

func loadGoalState(chatID int64) *goalpkg.State {
	s, err := goalpkg.Load(chatID)
	if err != nil {
		log.Printf("[goal] load chat=%d: %v", chatID, err)
		return nil
	}
	return s
}

func loadGoal(chatID int64) string {
	s := loadGoalState(chatID)
	if s == nil {
		return ""
	}
	return strings.TrimSpace(s.Objective)
}

func saveGoal(chatID int64, objective string) error {
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return goalpkg.Clear(chatID)
	}
	s := goalpkg.NewState(objective, config.DefaultGoalMaxRounds)
	return goalpkg.Save(chatID, s)
}

func clearGoal(chatID int64) error {
	return goalpkg.Clear(chatID)
}

func ensureGoalKept(kept []*messages.Message, objective string) []*messages.Message {
	return memory.EnsureGoalInHistory(kept, objective)
}

func (a *App) goalCfg() config.GoalConfig {
	if a == nil || a.cfg == nil {
		return config.GoalConfig{Enabled: boolPtr(true), MaxRounds: config.DefaultGoalMaxRounds, MaxStalls: config.DefaultGoalMaxStalls}
	}
	return a.cfg.EffectiveGoalConfig()
}

func boolPtr(v bool) *bool { return &v }

func (a *App) goalModel(opts *ai.ProcessOptions) llms.Model {
	if a == nil || a.agent == nil {
		return nil
	}
	gc := a.goalCfg()
	if m := strings.TrimSpace(gc.Model); m != "" {
		if a.agent.Models != nil {
			if resolved, _, _ := a.agent.Models.Resolve(m); resolved != nil {
				return resolved
			}
		}
	}
	if opts != nil && strings.TrimSpace(opts.Model) != "" {
		return a.agent.ModelFor(opts)
	}
	return a.agent.DefaultModel()
}

func activeGoalObjective(chatID int64) string {
	st := loadGoalState(chatID)
	if st == nil || st.Status != goalpkg.StatusActive {
		return ""
	}
	return strings.TrimSpace(st.Objective)
}

// ensureGoalAtMidRunCompact creates or replaces a goal only when mid-run compaction is needed.
// Active goals are kept (no LLM call). Paused/blocked goals may be replaced by the classifier.
func (a *App) ensureGoalAtMidRunCompact(ctx context.Context, chatID int64, turnMessage, transcript string, opts *ai.ProcessOptions) string {
	gc := a.goalCfg()
	if !gc.GoalEnabled() {
		return ""
	}
	current := loadGoalState(chatID)
	if current != nil && current.Status == goalpkg.StatusActive {
		return strings.TrimSpace(current.Objective)
	}
	msg := strings.TrimSpace(turnMessage)
	if msg == "" {
		if current != nil && (current.Status == goalpkg.StatusPaused || current.Status == goalpkg.StatusBlocked) {
			return ""
		}
		return ""
	}
	model := a.goalModel(opts)
	if model == nil {
		return ""
	}
	currentObj := ""
	currentStatus := "none"
	if current != nil && (current.Status == goalpkg.StatusPaused || current.Status == goalpkg.StatusBlocked) {
		currentObj = current.Objective
		currentStatus = current.Status
	}
	res, err := goalpkg.Classify(ctx, model, currentObj, currentStatus, msg, transcript)
	if err != nil {
		log.Printf("[goal] mid-run classify chat=%d: %v", chatID, err)
		return ""
	}
	now := time.Now().UnixMilli()
	switch res.Action {
	case "clear":
		if current != nil && (current.Status == goalpkg.StatusPaused || current.Status == goalpkg.StatusBlocked) {
			_ = goalpkg.Clear(chatID)
		}
		return ""
	case "keep":
		if current != nil && (current.Status == goalpkg.StatusPaused || current.Status == goalpkg.StatusBlocked) {
			if strings.TrimSpace(res.Objective) != "" {
				current.Objective = res.Objective
			}
			current.Status = goalpkg.StatusActive
			current.Rounds = 0
			current.Stalls = 0
			current.Reason = ""
			current.MaxRounds = gc.MaxRounds
			current.UpdatedAt = now
			_ = goalpkg.Save(chatID, current)
			return strings.TrimSpace(current.Objective)
		}
		// No current goal to keep; create new.
		obj := strings.TrimSpace(res.Objective)
		if obj == "" {
			obj = msg
		}
		st := goalpkg.NewState(obj, gc.MaxRounds)
		st.UpdatedAt = now
		_ = goalpkg.Save(chatID, st)
		return st.Objective
	default: // new
		obj := strings.TrimSpace(res.Objective)
		if obj == "" {
			obj = msg
		}
		st := goalpkg.NewState(obj, gc.MaxRounds)
		st.UpdatedAt = now
		_ = goalpkg.Save(chatID, st)
		return st.Objective
	}
}

func (a *App) judgeGoal(ctx context.Context, chatID int64, st *goalpkg.State, history []*messages.Message, userMessage string, assistant []*messages.Message, finalAnswer string, opts *ai.ProcessOptions) (goalpkg.JudgeResult, error) {
	gc := a.goalCfg()
	_ = chatID
	if !gc.GoalEnabled() || st == nil {
		return goalpkg.JudgeResult{Verdict: "done", Reason: "goal disabled"}, nil
	}
	model := a.goalModel(opts)
	if model == nil {
		return goalpkg.JudgeResult{}, nil
	}
	conv := goalpkg.FormatConversation(history, userMessage, assistant)
	facts := a.goalRuntimeFacts(opts)
	return goalpkg.Judge(ctx, model, st.Objective, facts, conv, finalAnswer)
}

func (a *App) goalRuntimeFacts(opts *ai.ProcessOptions) string {
	var b strings.Builder
	b.WriteString("These facts are ground truth from the runtime. Trust them over assumptions.\n")

	ws := ""
	if a != nil && a.cfg != nil {
		ws = a.cfg.Workspace
	}
	if strings.TrimSpace(ws) != "" {
		policy := a.cfg.SkillsPolicy()
		installed := workspace.FilterSkills(workspace.ListSkills(ws), policy)
		if len(installed) == 0 {
			b.WriteString("Installed skills: (none)\n")
		} else {
			b.WriteString("Installed skills:\n")
			for _, s := range installed {
				b.WriteString("- ")
				b.WriteString(s.Name)
				b.WriteString("\n")
			}
		}
		b.WriteString("Skills: load on demand from skills/<name>/SKILL.md\n")
	}

	b.WriteString("Judge rule: trust the assistant final answer. Missing tool evidence is not a reason to continue.\n")
	return strings.TrimSpace(b.String())
}

// PauseInterruptedGoals pauses any goals left active from before a restart.
func (a *App) PauseInterruptedGoals() int {
	reason := a.msg().GoalPausedByRestart
	n, err := goalpkg.PauseAllActive(reason)
	if err != nil {
		log.Printf("[goal] pause all active on startup: %v", err)
	}
	if n > 0 {
		log.Printf("[goal] paused %d active goal(s) after startup (interrupted by restart)", n)
	}
	return n
}

func sameReason(a, b string) bool {
	normalize := func(s string) string {
		return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(s))), " ")
	}
	aa, bb := normalize(a), normalize(b)
	return aa != "" && aa == bb
}

func hasToolCall(msgs []*messages.Message) bool {
	for _, m := range msgs {
		if m == nil || m.Role != "assistant" {
			continue
		}
		for _, p := range messages.ContentParts(m) {
			if p.Type() == "tool-call" {
				return true
			}
		}
	}
	return false
}
