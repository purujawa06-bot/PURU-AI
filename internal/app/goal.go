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
		// No current goal to keep (Classify normally converts this to
		// "none"); do not invent a persistent goal.
		return ""
	case "new":
		obj := strings.TrimSpace(res.Objective)
		if obj == "" {
			return ""
		}
		st := goalpkg.NewState(obj, gc.MaxRounds)
		st.UpdatedAt = now
		_ = goalpkg.Save(chatID, st)
		return st.Objective
	case "none":
		// One-shot message: no persistent goal. Save and clear nothing;
		// the caller still gets its ephemeral objective via fallback.
		return ""
	default:
		return ""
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
	conv := goalpkg.FormatConversation(roundHistory(history, userMessage), userMessage, assistant)
	requireEvidence := shouldRequireEvidence(st.Objective, finalAnswer, assistant)
	facts := a.goalRuntimeFacts(opts, st.Objective+" "+finalAnswer)
	return goalpkg.JudgeEvidence(ctx, model, st.Objective, facts, conv, finalAnswer, requireEvidence)
}

// goalEvidenceKeywords are action words that make a goal evidence-backed:
// when the objective or final answer mentions one, the judge must see
// concrete evidence rather than trusting the final answer alone.
var goalEvidenceKeywords = []string{
	"install", "pasang", "fix", "perbaiki", "buat", "create", "tulis",
	"write", "edit", "hapus", "delete", "jalankan", "run", "build",
	"deploy", "kirim", "send", "update", "migras",
}

// shouldRequireEvidence reports whether the judge must demand evidence:
// the turn used tools, or the objective/final answer describes an action.
func shouldRequireEvidence(objective, finalAnswer string, assistant []*messages.Message) bool {
	for _, m := range assistant {
		if m == nil {
			continue
		}
		for _, p := range messages.ContentParts(m) {
			if t := p.Type(); t == "tool-call" || t == "tool-result" {
				return true
			}
		}
	}
	haystack := strings.ToLower(objective + " " + finalAnswer)
	for _, kw := range goalEvidenceKeywords {
		if strings.Contains(haystack, kw) {
			return true
		}
	}
	return false
}

// roundHistory limits history to the current goal round: it slices from
// the last kickoff/continuation marker, else from the last user message in
// history (previous-turn context), else returns history as-is.
func roundHistory(history []*messages.Message, userMessage string) []*messages.Message {
	_ = userMessage
	for i := len(history) - 1; i >= 0; i-- {
		text := ""
		if history[i] != nil {
			text = history[i].Text()
		}
		if strings.Contains(text, "A goal is now active for this session.") || strings.Contains(text, "Continue working toward the active goal.") {
			return history[i:]
		}
	}
	for i := len(history) - 1; i >= 0; i-- {
		if history[i] != nil && history[i].Role == "user" {
			return history[i:]
		}
	}
	return history
}

func (a *App) goalRuntimeFacts(opts *ai.ProcessOptions, hint string) string {
	var b strings.Builder
	b.WriteString("These facts are ground truth from the runtime. Trust them over assumptions.\n")

	ws := ""
	if a != nil && a.cfg != nil {
		ws = a.cfg.Workspace
	}
	h := strings.ToLower(hint)
	wantSkills := strings.Contains(h, "skill") || strings.Contains(h, "install") || strings.Contains(h, "pasang") || strings.Contains(h, "plugin")
	if strings.TrimSpace(ws) != "" && wantSkills {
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

	b.WriteString("Verdict rules are defined in the judge prompt.\n")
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
