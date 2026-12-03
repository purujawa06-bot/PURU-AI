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

func (a *App) classifyAndUpdateGoal(ctx context.Context, chatID int64, userMessage string, opts *ai.ProcessOptions) (*goalpkg.State, error) {
	gc := a.goalCfg()
	if !gc.GoalEnabled() {
		return loadGoalState(chatID), nil
	}
	msg := strings.TrimSpace(userMessage)
	if msg == "" {
		return loadGoalState(chatID), nil
	}
	current := loadGoalState(chatID)
	model := a.goalModel(opts)
	if model == nil {
		// No model available: keep existing goal, do not guess.
		return current, nil
	}
	currentObj := ""
	if current != nil {
		currentObj = current.Objective
	}
	res, err := goalpkg.Classify(ctx, model, currentObj, msg)
	if err != nil {
		log.Printf("[goal] classify chat=%d: %v", chatID, err)
		return current, nil
	}
	now := time.Now().UnixMilli()
	switch res.Action {
	case "clear":
		if err := goalpkg.Clear(chatID); err != nil {
			log.Printf("[goal] clear chat=%d: %v", chatID, err)
		}
		return nil, nil
	case "keep":
		if current == nil {
			// Classifier shouldn't return keep with no goal, but be safe.
			st := goalpkg.NewState(res.Objective, gc.MaxRounds)
			st.UpdatedAt = now
			_ = goalpkg.Save(chatID, st)
			return st, nil
		}
		if strings.TrimSpace(res.Objective) != "" {
			current.Objective = res.Objective
		}
		if current.Status != goalpkg.StatusActive {
			current.Status = goalpkg.StatusActive
			current.Rounds = 0
			current.Stalls = 0
			current.Reason = ""
		}
		current.MaxRounds = gc.MaxRounds
		current.UpdatedAt = now
		_ = goalpkg.Save(chatID, current)
		return current, nil
	default: // new
		obj := strings.TrimSpace(res.Objective)
		if obj == "" {
			obj = strings.TrimSpace(msg)
		}
		st := goalpkg.NewState(obj, gc.MaxRounds)
		st.UpdatedAt = now
		_ = goalpkg.Save(chatID, st)
		return st, nil
	}
}

func (a *App) judgeGoal(ctx context.Context, chatID int64, st *goalpkg.State, history []*messages.Message, userMessage string, assistant []*messages.Message, opts *ai.ProcessOptions) (goalpkg.JudgeResult, error) {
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
	return goalpkg.Judge(ctx, model, st.Objective, conv)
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
