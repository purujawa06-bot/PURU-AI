// Package app: slim Telegram handler for the lightweight local assistant.
// Text + user file uploads (saved to <workspace>/user_upload).
// Includes Picoclaw cron-like scheduled tasks via the schedule tool + runner.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	goalpkg "github.com/purujawa06-bot/PURU-AI/internal/goal"
	"github.com/purujawa06-bot/PURU-AI/internal/history"
	"github.com/purujawa06-bot/PURU-AI/internal/i18n"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/prompt"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
	"github.com/purujawa06-bot/PURU-AI/internal/tgfmt"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

const maxMessageLength = 4096

// Status messages for the shared thinking message lifecycle are provided by i18n.

type App struct {
	cfg       *config.Config
	tg        *telegram.API
	hist      *history.Store
	agent     *ai.Agent
	mem       *memory.Manager
	busy      sync.Map
	notifyRun sync.Map // chatKey -> struct{}, prevents concurrent background-exec notify spawns
}

func New(cfg *config.Config, tg *telegram.API, h *history.Store, a *ai.Agent, m *memory.Manager) *App {
	app := &App{cfg: cfg, tg: tg, hist: h, agent: a, mem: m}
	app.registerBackgroundExecHandler()
	return app
}

func (a *App) lang() i18n.Lang {
	if a == nil || a.cfg == nil {
		return i18n.EN
	}
	return i18n.Normalize(a.cfg.Language())
}

func (a *App) msg() i18n.Messages {
	return i18n.M(a.lang())
}

// busySession is a per-user busy-guard entry. Stored as a pointer so
// CompareAndDelete is safe: func values (context.CancelFunc) cannot be
// compared with == (panic), so the pointer is the comparable key.
type busySession struct {
	cancel context.CancelFunc
}

func (a *App) tryAcquire(userID int64, sess *busySession) bool {
	if sess == nil || sess.cancel == nil {
		_, loaded := a.busy.LoadOrStore(userID, struct{}{})
		return !loaded
	}
	_, loaded := a.busy.LoadOrStore(userID, sess)
	return !loaded
}

// releaseCancel releases only when the entry still belongs to this session
// (same sess pointer) — a late-finishing goroutine must not evict a newer
// session started after /stop.
func (a *App) releaseCancel(userID int64, sess *busySession) {
	if sess == nil {
		a.busy.Delete(userID)
		return
	}
	a.busy.CompareAndDelete(userID, sess)
}

// stopUser cancels the running agent process for that user.
// Returns true when a process was stopped, false when none.
// Uses CompareAndDelete on the Loaded value (pointer, comparable) to avoid
// deleting a new session started right after Load (/stop vs new message race).
// Safe from func-compare panic because pointers are compared.
func (a *App) stopUser(userID int64) bool {
	v, ok := a.busy.Load(userID)
	if !ok {
		return false
	}
	if sess, ok := v.(*busySession); ok && sess != nil && sess.cancel != nil {
		sess.cancel()
	}
	a.busy.CompareAndDelete(userID, v)
	return true
}

// Handle dispatches one update async per user (busy-guarded).
// In groups (group/supergroup) the bot stays silent unless called via /ai or
// instant commands (/help /clear /token /stop). In private all text is processed.
func (a *App) Handle(ctx context.Context, upd *telegram.Update) error {
	if upd.Message == nil || upd.Message.From == nil || upd.Message.Chat == nil {
		return nil
	}
	msg := upd.Message
	userID := msg.From.ID

	// 1. Filter: In groups, only respond to /ai or bot commands to avoid spamming unauthorized users.
	userMessage := msg.Text
	if isGroupChat(msg.Chat.Type) {
		if !isCommand(msg.Text) {
			rest, ok := parseAICommand(msg.Text)
			if !ok {
				return nil
			}
			userMessage = strings.TrimSpace(rest)
		}
	}

	// 2. Check permission
	if a.cfg != nil && !a.cfg.IsUserAllowed(userID) {
		log.Printf("[app] blocked unauthorized user %d", userID)
		if a.tg == nil {
			return nil
		}
		return a.safeReplyHTML(ctx, msg, a.msg().Unauthorized, true)
	}

	if strings.TrimSpace(msg.Text) == "" && msg.Attachment == nil {
		return nil
	}

	// 3. Proceed with command or AI
	if isGroupChat(msg.Chat.Type) {
		if isCommand(msg.Text) {
			go func() {
				if err := a.handleCommand(ctx, msg); err != nil {
					log.Printf("[app] command user %d: %v", userID, err)
				}
			}()
			return nil
		}
		rest, ok := parseAICommand(msg.Text)
		if !ok {
			return nil
		}
		if strings.TrimSpace(rest) == "" && msg.Attachment == nil {
			if a.tg == nil {
				return nil
			}
			return a.safeReplyHTML(ctx, msg, a.msg().GroupAIHint, true)
		}
		userMessage = strings.TrimSpace(rest)
	} else if isCommand(msg.Text) {
		go func() {
			if err := a.handleCommand(ctx, msg); err != nil {
				log.Printf("[app] command user %d: %v", userID, err)
			}
		}()
		return nil
	}
	rctx, cancel := context.WithCancel(ctx)
	sess := &busySession{cancel: cancel}
	if !a.tryAcquire(userID, sess) {
		cancel()
		if strings.TrimSpace(userMessage) == "" {
			return a.safeReplyHTML(ctx, msg, a.msg().Busy, true)
		}
		ai.EnqueueInjectedUserPrompt(userID, userMessage)
		return a.safeReplyHTML(ctx, msg, a.msg().Queued, true)
	}
	go func() {
		defer cancel()
		err := a.processMessage(rctx, msg, userMessage)
		a.releaseCancel(userID, sess)
		if err != nil {
			log.Printf("[app] handle user %d: %v", userID, err)
		}
		owner := ai.ExecOwner{
			ChatKey:        userID,
			DeliveryChatID: msg.Chat.ID,
			UserID:         userID,
			Channel:        "telegram",
		}
		a.flushPendingBackgroundExecNotices(owner)
		a.flushPendingInjectedPrompts(owner)
	}()
	return nil
}

// isGroupChat reports Telegram group chats (group/supergroup).
func isGroupChat(t string) bool {
	return t == "group" || t == "supergroup"
}

// parseAICommand matches /ai and /ai@botname at the start of the text.
// Returns the remainder + true on match; /aid and friends are not /ai.
func parseAICommand(s string) (string, bool) {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "/ai") {
		return "", false
	}
	rest := strings.TrimPrefix(t, "/ai")
	if rest == "" || strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t") || strings.HasPrefix(rest, "\n") {
		return strings.TrimSpace(rest), true
	}
	if strings.HasPrefix(rest, "@") {
		if i := strings.IndexAny(rest, " \t\n"); i >= 0 {
			return strings.TrimSpace(rest[i:]), true
		}
		return "", true
	}
	return "", false
}

// commandName extracts the bot command token from message text ("/stop@bot"
// -> "/stop"). It reads letters/digits/underscore after "/" so trailing
// punctuation ("/stop.") still matches while longer words ("/stopwatch")
// do not. Returns "" when the text is not a slash command.
func commandName(s string) string {
	t := strings.TrimSpace(s)
	if len(t) < 2 || t[0] != '/' {
		return ""
	}
	i := 1
	for i < len(t) && isCommandChar(t[i]) {
		i++
	}
	if i == 1 {
		return ""
	}
	return t[:i]
}

func commandArg(s string) string {
	t := strings.TrimSpace(s)
	if len(t) < 2 || t[0] != '/' {
		return ""
	}
	i := 1
	for i < len(t) && isCommandChar(t[i]) {
		i++
	}
	// skip optional @botname
	if i < len(t) && t[i] == '@' {
		for i < len(t) && t[i] != ' ' && t[i] != '\t' && t[i] != '\n' {
			i++
		}
	}
	return strings.TrimSpace(t[i:])
}
func isCommandChar(c byte) bool {
	return c == '_' ||
		(c >= 'a' && c <= 'z') ||
		(c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9')
}

func isCommand(s string) bool {
	switch commandName(s) {
	case "/help", "/menu", "/start", "/clear", "/token", "/stop", "/status", "/sched", "/skills", "/model", "/goal":
		return true
	}
	return false
}

func (a *App) handleCommand(ctx context.Context, msg *telegram.Message) error {
	m := a.msg()
	switch commandName(msg.Text) {
	case "/start":
		return a.handleStartCommand(ctx, msg)
	case "/status":
		return a.handleStatusCommand(ctx, msg)
	case "/stop":
		if a.stopUser(msg.From.ID) {
			return a.safeReplyHTML(ctx, msg, m.StopStopped, true)
		}
		return a.safeReplyHTML(ctx, msg, m.StopNone, true)
	case "/token":
		modelName := loadModelName(msg.From.ID)
		used := history.TokenCountFull(a.renderedSystemFor(msg.From.ID), a.hist.Get(msg.From.ID))
		limit := a.cfg.EffectiveHistoryTokenBudgetFor(modelName)
		window, assumed := a.cfg.EffectiveContextWindowFor(modelName)
		compactAt, keep := a.cfg.CompactionPercents()
		keepBudget := a.cfg.EffectiveRecentTailBudgetFor(modelName)
		return a.safeReplyHTML(ctx, msg, tokenInfo(m, used, limit, window, assumed, compactAt, keep, keepBudget), true)
	case "/help", "/menu":
		return a.safeReplyHTML(ctx, msg, m.Help, true)
	case "/sched":
		return a.handleSchedCommand(ctx, msg)
	case "/skills":
		return a.handleSkillsCommand(ctx, msg)
	case "/model":
		return a.handleModelCommand(ctx, msg)
	case "/goal":
		return a.handleGoalCommand(ctx, msg)
	default: // /clear
		_ = a.hist.Clear(msg.From.ID)
		_ = clearGoal(msg.From.ID)
		return a.safeReplyHTML(ctx, msg, m.HistoryCleared, true)
	}
}

// tokenInfo reports history usage vs the compaction limit and the effective
// compaction policy.
func tokenInfo(m i18n.Messages, used, limit, window int, assumed bool, compactAt, keep, keepBudget int) string {
	if limit <= 0 {
		limit = 30000
	}
	if used < 0 {
		used = 0
	}
	pct := float64(used) / float64(limit) * 100
	if pct > 100 {
		pct = 100
	}
	left := limit - used
	if left < 0 {
		left = 0
	}
	bar := progressBar(pct, 10)
	return strings.Join([]string{
		m.TokenTitle,
		"",
		"<code>" + bar + "</code> " + fmtPct(pct),
		m.TokenUsage(fmtInt(used), fmtInt(limit), fmtPct(pct), fmtInt(left)),
		m.TokenWindow(fmtInt(window), assumed),
		m.TokenPolicy(fmtInt(limit), strconv.Itoa(compactAt), fmtInt(keepBudget), strconv.Itoa(keep)),
		m.TokenRemaining(fmtInt(left)),
		"",
		"<i>/clear to reset history</i>",
	}, "\n")
}

func progressBar(pct float64, width int) string {
	if width <= 0 {
		width = 10
	}
	filled := int(pct / 100 * float64(width))
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat("▓", filled) + strings.Repeat("░", width-filled)
}

// fmtInt formats n with ',' thousands separator: 30000 -> "30,000".
func fmtInt(n int) string {
	s := strconv.Itoa(n)
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// fmtPct formats a percent with one decimal: 4.06 -> "4.1%".
func fmtPct(p float64) string {
	return strconv.FormatFloat(p, 'f', 1, 64) + "%"
}

// renderedSystem renders the same system prompt the agent sends on every
// request (template + memory/MEMORY.md) so token counting matches reality.
// Compaction summaries live in history as checkpoint user messages, not in
// the system prompt.
func (a *App) renderedSystem() string {
	return a.renderedSystemFor(0)
}

// renderedSystemFor renders the prompt exactly like a real request for the
// given chat: it adds that chat's runtime-active skills so the token count
// includes the injected skill bodies.
func (a *App) renderedSystemFor(chatID int64) string {
	mem := ""
	workspace := ""
	if a.cfg != nil {
		if b, err := os.ReadFile(a.cfg.MemoryPath()); err == nil {
			mem = string(b)
		}
		workspace = a.cfg.Workspace
	}
	var opts *ai.ProcessOptions
	if chatID != 0 && a.agent != nil {
		opts = &ai.ProcessOptions{ChatID: chatID, Model: loadModelName(chatID)}
	}
	toolProto := ""
	if a.agent != nil {
		toolProto = a.agent.ToolProtocolPrompt(opts)
	}
	s, err := prompt.Build(prompt.Request{
		Workspace:    workspace,
		Memory:       mem,
		ToolProtocol: toolProto,
		Policy:       a.cfg.SkillsPolicy(),
	})
	if err != nil {
		return ""
	}
	return s
}

// compactNeeded reports whether stored history hits the summarize trigger.
// Single token-count check shared by maybeCompact and the feedback variant.
func (a *App) compactNeeded(stored []*messages.Message) bool {
	return a.compactNeededFor(0, stored)
}

// compactNeededFor is the per-chat variant: the token count includes that
// chat's runtime-active skills so compaction triggers on the real size.
func (a *App) compactNeededFor(chatID int64, stored []*messages.Message) bool {
	limit := 0
	if a.cfg != nil {
		limit = a.cfg.EffectiveHistoryTokenBudgetFor(loadModelName(chatID))
	}
	if limit <= 0 || a.mem == nil || len(stored) == 0 {
		return false
	}
	return history.TokenCountFull(a.renderedSystemFor(chatID), stored) >= limit
}

// runCompact summarizes history into memory/context, keeps a recent token tail,
// prepends a checkpoint user message, and pins the goal. On failure history is
// kept as-is for retry.
func (a *App) runCompact(ctx context.Context, userID int64, stored []*messages.Message, goal string) []*messages.Message {
	if a.mem == nil {
		return stored
	}
	if a.mem.Model == nil && a.agent != nil {
		a.mem.Model = a.agent.DefaultModel()
	}
	prevSummary := memory.CheckpointSummary(stored)
	if prevSummary == "" && a.cfg != nil {
		prevSummary = memory.LatestSummary(a.cfg.Workspace)
	}
	transcript := memory.BuildTranscript(memory.TranscriptInput{
		Goal:        goal,
		PrevSummary: prevSummary,
		History:     stored,
	})
	rel, summary, err := a.mem.CompactWithSummary(ctx, transcript)
	if err != nil {
		log.Printf("[memory] compact failed: %v", err)
		return stored
	}
	if strings.TrimSpace(summary) == "" {
		return stored
	}
	base := memory.WithoutCheckpoint(stored)
	kept := history.KeepRecentTail(base, a.tailBudgetFor(loadModelName(userID)))
	kept = memory.PrependCheckpoint(kept, summary)
	kept = ensureGoalKept(kept, goal)
	if err := a.hist.Set(userID, kept); err != nil {
		log.Printf("[memory] save note failed: %v", err)
	}
	log.Printf("[memory] compacted -> %s for user %d", rel, userID)
	return kept
}

func (a *App) tailBudgetFor(model string) int {
	if a.cfg != nil {
		return a.cfg.EffectiveRecentTailBudgetFor(model)
	}
	return history.DefaultTailTokenBudget
}

// editThinking updates the shared status message, ignoring nil Telegram.
func (a *App) editThinking(ctx context.Context, chatID, msgID int64, text string) {
	if a.tg == nil || chatID == 0 || msgID == 0 {
		return
	}
	if err := a.tg.EditMessage(ctx, chatID, msgID, text); err != nil {
		log.Printf("[app] thinking edit: %v", err)
	}
}

// maybeCompact checks the token trigger BEFORE the new prompt: when hit,
// the model summarizes full history into memory/context/YYYY-MM-DD_HH-MM-SS.md,
// keeps a recent token tail, and prepends a checkpoint user message to history.
// On summarize failure history is kept as-is and the next message retries.
func (a *App) maybeCompact(ctx context.Context, userID int64, stored []*messages.Message) []*messages.Message {
	if !a.compactNeededFor(userID, stored) {
		return stored
	}
	return a.runCompact(ctx, userID, stored, activeGoalObjective(userID))
}

// maybeCompactWithFeedback wraps runCompact with Telegram status updates on
// the shared thinking message: it shows a compacting status while the summarize
// model call runs, then restores the thinking status when
// compaction finishes (success or failure) so the agent run continues from
// the loading state. When no compaction triggers, stored is returned
// untouched without any Telegram edit.
func (a *App) maybeCompactWithFeedback(ctx context.Context, userID int64, stored []*messages.Message, chatID, thinkingID int64, goal string) []*messages.Message {
	if !a.compactNeededFor(userID, stored) {
		return stored
	}
	a.editThinking(ctx, chatID, thinkingID, a.msg().Compacting)
	kept := a.runCompact(ctx, userID, stored, goal)
	a.editThinking(ctx, chatID, thinkingID, a.msg().Thinking)
	return kept
}

// uniqueUploadName sanitizes a user filename (strips path components) and
// picks a non-colliding name inside <workspace>/user_upload by appending
// "-N" before the extension.
func uniqueUploadName(workspace, name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == string(filepath.Separator) {
		name = "upload.bin"
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	dir := filepath.Join(workspace, "user_upload")
	for i := 0; ; i++ {
		candidate := name
		if i > 0 {
			candidate = stem + "-" + strconv.Itoa(i) + ext
		}
		if _, err := os.Stat(filepath.Join(dir, candidate)); os.IsNotExist(err) {
			return candidate
		}
	}
}

func (a *App) processMessage(ctx context.Context, msg *telegram.Message, userMessage string) error {
	userID := msg.From.ID
	stored := a.hist.Get(userID)

	if msg.Attachment != nil && a.tg != nil && a.cfg != nil {
		ws := a.cfg.Workspace
		if strings.TrimSpace(ws) == "" {
			ws = "."
		}
		dest := filepath.Join(ws, "user_upload", uniqueUploadName(ws, msg.Attachment.Filename))
		if abs, err := filepath.Abs(dest); err == nil {
			dest = abs
		}
		if err := a.tg.DownloadFile(ctx, msg.Attachment.FileID, dest); err != nil {
			log.Printf("[app] download attachment user %d: %v", userID, err)
			return a.safeReplyHTML(ctx, msg, a.msg().DownloadFailed(err.Error()), true)
		}
		if strings.TrimSpace(userMessage) != "" {
			userMessage += "\n\n"
		}
		userMessage += "User uploaded file in " + dest
	}

	thID, err := a.sendThinking(ctx, msg)
	if err != nil {
		return err
	}
	typingCtx, stopTyping := context.WithCancel(ctx)
	go a.typingLoop(typingCtx, msg.Chat.ID)
	defer stopTyping()

	opts := &ai.ProcessOptions{ChatID: userID, DeliveryChatID: msg.Chat.ID, Channel: "telegram", Model: loadModelName(userID)}
	if msg.From != nil {
		opts.User = &ai.TelegramUser{
			ID: msg.From.ID, Username: msg.From.Username,
			FirstName: msg.From.FirstName, LastName: msg.From.LastName,
		}
	}
	if a.cfg != nil && a.cfg.ToolsPreviewModeValue() != "off" {
		opts.OnTool = a.previewHook(ctx, msg.Chat.ID, thID)
	}
	opts.OnCompacting = func(start bool) {
		if start {
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Compacting)
		} else {
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Thinking)
		}
	}

	currentObjective := activeGoalObjective(userID)
	opts.TaskGoal = currentObjective
	opts.Compact = a.makeCompactFunc(userID, func() string {
		return activeGoalObjective(userID)
	})
	goalEnsured := false
	opts.OnMidRunCompact = func(ctx context.Context) string {
		if goalEnsured {
			return activeGoalObjective(userID)
		}
		goalEnsured = true
		obj := a.ensureGoalAtMidRunCompact(ctx, userID, userMessage, opts)
		if strings.TrimSpace(obj) != "" {
			opts.TaskGoal = obj
		}
		return obj
	}

	stored = a.maybeCompactWithFeedback(ctx, userID, stored, msg.Chat.ID, thID, currentObjective)

	currentInput := userMessage
	roundsBefore := 0
	if st := loadGoalState(userID); st != nil && st.Status == goalpkg.StatusActive {
		roundsBefore = st.Rounds
	}

	for round := 0; ; round++ {
		if ctx.Err() != nil {
			if a.tg != nil {
				_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
			}
			return ctx.Err()
		}

		gState := loadGoalState(userID)
		if gState != nil {
			opts.TaskGoal = strings.TrimSpace(gState.Objective)
			currentObjective = opts.TaskGoal
		} else {
			opts.TaskGoal = ""
			currentObjective = ""
		}

		res := a.agent.ProcessMessage(ctx, currentInput, stored, opts)
		if ctx.Err() != nil {
			if a.tg != nil {
				_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
			}
			return ctx.Err()
		}

		historyBefore := stored
		saved := persistResultHistory(stored, currentInput, res)
		_ = a.hist.Set(userID, saved)
		stored = saved

		if err := a.safeSend(ctx, msg, res.Text); err != nil {
			log.Printf("[app] send reply failed: %v", err)
		}

		// Judge only for active goals with automation enabled.
		gc := a.goalCfg()
		gState = loadGoalState(userID)
		if !gc.GoalEnabled() || gState == nil || gState.Status != goalpkg.StatusActive {
			break
		}

		judge, jerr := a.judgeGoal(ctx, userID, gState, historyBefore, currentInput, res.ResponseMessages, res.Text, opts)
		if jerr != nil {
			log.Printf("[goal] judge chat=%d: %v", userID, jerr)
			break
		}
		if strings.TrimSpace(judge.Verdict) == "" {
			break
		}

		gState = loadGoalState(userID)
		if gState == nil || gState.Status != goalpkg.StatusActive {
			break
		}

		switch judge.Verdict {
		case "done":
			gState.Status = goalpkg.StatusComplete
			gState.Reason = judge.Reason
			gState.UpdatedAt = time.Now().UnixMilli()
			_ = goalpkg.Save(userID, gState)
			if roundsBefore > 0 || round > 0 || gState.Rounds > 0 {
				_ = a.safeReplyHTML(ctx, msg, a.msg().GoalComplete, false)
			}
			_ = goalpkg.Clear(userID)
			goto done
		case "paused":
			gState.Status = goalpkg.StatusPaused
			gState.Reason = judge.Reason
			gState.UpdatedAt = time.Now().UnixMilli()
			_ = goalpkg.Save(userID, gState)
			_ = a.safeReplyHTML(ctx, msg, a.msg().GoalPaused, false)
			goto done
		case "blocked":
			gState.Status = goalpkg.StatusBlocked
			gState.Reason = judge.Reason
			gState.UpdatedAt = time.Now().UnixMilli()
			_ = goalpkg.Save(userID, gState)
			_ = a.safeReplyHTML(ctx, msg, a.msg().GoalBlocked(judge.Reason), false)
			goto done
		case "continue":
			stalled := sameReason(gState.Reason, judge.Reason) || !hasToolCall(res.ResponseMessages)
			if stalled {
				gState.Stalls++
			} else {
				gState.Stalls = 0
			}
			gState.Reason = judge.Reason
			gState.Rounds++
			gState.MaxRounds = gc.MaxRounds
			gState.UpdatedAt = time.Now().UnixMilli()
			if gState.Rounds >= gState.MaxRounds {
				gState.Status = goalpkg.StatusPaused
				_ = goalpkg.Save(userID, gState)
				_ = a.safeReplyHTML(ctx, msg, a.msg().GoalLimit(gState.MaxRounds), false)
				goto done
			}
			if gState.Stalls >= gc.MaxStalls {
				gState.Status = goalpkg.StatusPaused
				_ = goalpkg.Save(userID, gState)
				_ = a.safeReplyHTML(ctx, msg, a.msg().GoalStalled(judge.Reason), false)
				goto done
			}
			_ = goalpkg.Save(userID, gState)
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Thinking)
			currentInput = goalpkg.RenderContinuation(gState.Objective, judge.Reason+"\n"+judge.NextStep)
			continue
		default:
			goto done
		}
	}
done:
	if a.tg != nil {
		_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
	}
	return nil
}

func persistResultHistory(stored []*messages.Message, userMessage string, res *ai.ProcessResult) []*messages.Message {
	if len(res.PersistHistory) > 0 {
		return messages.SanitizeHistoryMessages(res.PersistHistory)
	}
	saved := make([]*messages.Message, 0, len(stored)+1+len(res.InjectedUserMessages)+len(res.ResponseMessages))
	saved = append(saved, stored...)
	u := &messages.Message{Role: "user"}
	messages.SetContentString(u, userMessage)
	saved = append(saved, u)
	for _, injected := range res.InjectedUserMessages {
		m := &messages.Message{Role: "user"}
		messages.SetContentString(m, injected)
		saved = append(saved, m)
	}
	saved = append(saved, messages.SanitizeHistoryMessages(res.ResponseMessages)...)
	return saved
}

func (a *App) makeCompactFunc(userID int64, goalFn func() string) func(context.Context, []*messages.Message) ([]*messages.Message, error) {
	return func(ctx context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		if a.mem == nil {
			return msgs, nil
		}
		if a.mem.Model == nil && a.agent != nil {
			a.mem.Model = a.agent.DefaultModel()
		}
		_, summary, err := a.mem.CompactWithSummary(ctx, msgs)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(summary) == "" {
			return msgs, nil
		}
		base := memory.WithoutCheckpoint(msgs)
		kept := history.KeepRecentTail(base, a.tailBudgetFor(loadModelName(userID)))
		kept = memory.PrependCheckpoint(kept, summary)
		kept = ensureGoalKept(kept, goalFn())
		_ = a.hist.Set(userID, kept)
		return kept, nil
	}
}

func (a *App) sendThinking(ctx context.Context, msg *telegram.Message) (int64, error) {
	if a.tg == nil {
		return 0, errors.New("telegram client not configured")
	}
	opts := map[string]any{}
	if msg != nil && msg.MessageID > 0 {
		opts["reply_to_message_id"] = msg.MessageID
	}
	return a.tg.SendMessage(ctx, msg.Chat.ID, a.msg().Thinking, opts)
}

func (a *App) typingLoop(ctx context.Context, chatID int64) {
	if a == nil || a.tg == nil || chatID == 0 {
		return
	}
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	_ = a.tg.SendChatAction(ctx, chatID, "typing")
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = a.tg.SendChatAction(ctx, chatID, "typing")
		}
	}
}

// previewHook returns an OnTool callback that live-edits the thinking message
// with tool start/end status (throttled: max ~1 edit per 1.2s).
func (a *App) previewHook(ctx context.Context, chatID, msgID int64) func(ai.ToolEvent) {
	var mu sync.Mutex
	type step struct {
		id     string
		name   string
		args   map[string]any
		status string
		detail string
		dur    time.Duration
	}
	steps := []step{}
	var last time.Time
	render := func() string {
		lines := make([]string, 0, len(steps)+1)
		lines = append(lines, "⏳ <b>Bekerja…</b>")
		start := 0
		if len(steps) > 8 {
			start = len(steps) - 8
			lines = append(lines, fmt.Sprintf("<i>…dan %d langkah sebelumnya</i>", start))
		}
		for _, s := range steps[start:] {
			icon, desc := describeToolPreview(s.name, s.args)
			status := s.status
			if status == "" {
				status = "🔄"
			}
			line := status + " " + icon + " " + desc
			if s.dur > time.Second {
				line += fmt.Sprintf(" <i>(%.1fs)</i>", s.dur.Seconds())
			}
			lines = append(lines, line)
		}
		return strings.Join(lines, "\n")
	}
	flush := func(force bool) {
		if a.tg == nil || msgID == 0 {
			return
		}
		if !force && time.Since(last) < 1200*time.Millisecond {
			return
		}
		last = time.Now()
		text := render()
		if err := a.tg.EditMessage(ctx, chatID, msgID, text, "HTML"); err != nil {
			if !isMessageNotModified(err) {
				log.Printf("[app] preview edit: %v", err)
			}
		}
	}
	return func(ev ai.ToolEvent) {
		mu.Lock()
		defer mu.Unlock()
		switch ev.Phase {
		case ai.ToolPhaseStart:
			steps = append(steps, step{id: ev.ID, name: ev.Name, args: ev.Args, status: "🔄"})
		case ai.ToolPhaseEnd:
			found := false
			for i := len(steps) - 1; i >= 0; i-- {
				if steps[i].id == ev.ID {
					if ev.Err != nil {
						steps[i].status = "❌"
					} else {
						steps[i].status = "✅"
					}
					steps[i].dur = ev.Duration
					found = true
					break
				}
			}
			if !found {
				st := "✅"
				if ev.Err != nil {
					st = "❌"
				}
				steps = append(steps, step{id: ev.ID, name: ev.Name, args: ev.Args, status: st, dur: ev.Duration})
			}
		default:
			steps = append(steps, step{id: ev.ID, name: ev.Name, args: ev.Args, status: "🔄"})
		}
		flush(ev.Phase == ai.ToolPhaseEnd)
	}
}

func isMessageNotModified(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "message is not modified")
}

func describeToolPreview(name string, args map[string]any) (icon, desc string) {
	path := func() string {
		s, _ := args["path"].(string)
		return tgfmt.Trunc(strings.TrimSpace(s), 60)
	}
	switch name {
	case "read_file":
		return "📖", "Membaca <code>" + htmlEscape(path()) + "</code>"
	case "write_file":
		content, _ := args["content"].(string)
		return "📝", fmt.Sprintf("Menulis <code>%s</code> <i>(%s)</i>", htmlEscape(path()), humanBytes(len(content)))
	case "edit_file":
		return "✏️", "Mengubah <code>" + htmlEscape(path()) + "</code>"
	case "append_file":
		content, _ := args["content"].(string)
		return "➕", fmt.Sprintf("Menambah ke <code>%s</code> <i>(%s)</i>", htmlEscape(path()), humanBytes(len(content)))
	case "list_dir":
		return "📂", "Melihat folder <code>" + htmlEscape(path()) + "</code>"
	case "exec":
		action, _ := args["action"].(string)
		action = strings.ToLower(strings.TrimSpace(action))
		switch action {
		case "poll", "read":
			sid, _ := args["sessionId"].(string)
			return "📟", "Memeriksa proses <code>" + htmlEscape(tgfmt.Trunc(sid, 30)) + "</code>"
		case "write", "send-keys":
			sid, _ := args["sessionId"].(string)
			return "⌨️", "Mengirim input ke <code>" + htmlEscape(tgfmt.Trunc(sid, 30)) + "</code>"
		case "kill":
			sid, _ := args["sessionId"].(string)
			return "🛑", "Menghentikan proses <code>" + htmlEscape(tgfmt.Trunc(sid, 30)) + "</code>"
		case "list":
			return "📋", "Daftar proses"
		default:
			cmd, _ := args["command"].(string)
			cmd = tgfmt.Trunc(strings.TrimSpace(cmd), 80)
			if cmd == "" {
				cmd = "(command)"
			}
			return "⚙️", "Menjalankan: <code>" + htmlEscape(cmd) + "</code>"
		}
	case "web_search":
		q, _ := args["query"].(string)
		return "🔎", "Mencari: <i>" + htmlEscape(tgfmt.Trunc(strings.TrimSpace(q), 80)) + "</i>"
	case "web_fetch":
		u, _ := args["url"].(string)
		return "🌐", "Membuka <code>" + htmlEscape(tgfmt.Trunc(strings.TrimSpace(u), 80)) + "</code>"
	case "send_file":
		return "📤", "Mengirim file <code>" + htmlEscape(path()) + "</code>"
	case "cron":
		action, _ := args["action"].(string)
		expr, _ := args["cron_expr"].(string)
		msg, _ := args["message"].(string)
		detail := strings.TrimSpace(action)
		if expr != "" {
			detail += " " + tgfmt.Trunc(expr, 30)
		} else if msg != "" {
			detail += " " + tgfmt.Trunc(msg, 30)
		}
		return "⏰", "Jadwal: " + htmlEscape(strings.TrimSpace(detail))
	default:
		return "🔧", htmlEscape(name)
	}
}

func humanBytes(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	kb := float64(n) / 1024
	if kb < 1024 {
		return fmt.Sprintf("%.1f KB", kb)
	}
	return fmt.Sprintf("%.1f MB", kb/1024)
}

func (a *App) replyToOpts(msg *telegram.Message, replyTo bool) map[string]any {
	opts := map[string]any{}
	if replyTo && msg != nil && msg.MessageID > 0 {
		opts["reply_to_message_id"] = msg.MessageID
	}
	opts["link_preview_options"] = map[string]any{"is_disabled": !(a != nil && a.cfg != nil && a.cfg.TelegramLinkPreviewEnabled())}
	return opts
}

func (a *App) sendHTML(ctx context.Context, chatID int64, html string, opts map[string]any) error {
	parts := tgfmt.Split(html, 3900)
	if len(parts) > 8 {
		summary := parts[0]
		if tgfmt.UTF16Len(summary) > 3500 {
			summary = tgfmt.Escape(tgfmt.Trunc(tgfmt.ToPlain(html), 3000))
		}
		summary += "\n\n<i>Respons terlalu panjang, dikirim sebagai file.</i>"
		if err := a.sendHTMLPart(ctx, chatID, summary, opts); err != nil {
			return err
		}
		return a.tg.SendFile(ctx, chatID, "response.md", []byte(tgfmt.ToPlain(html)), "Full response.")
	}
	for i, p := range parts {
		sendOpts := opts
		if i > 0 {
			// only first message replies
			sendOpts = map[string]any{"link_preview_options": map[string]any{"is_disabled": !(a != nil && a.cfg != nil && a.cfg.TelegramLinkPreviewEnabled())}}
		}
		if err := a.sendHTMLPart(ctx, chatID, p, sendOpts); err != nil {
			return err
		}
		if i < len(parts)-1 {
			time.Sleep(300 * time.Millisecond)
		}
	}
	return nil
}

func (a *App) sendHTMLPart(ctx context.Context, chatID int64, html string, opts map[string]any) error {
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		o := map[string]any{}
		for k, v := range opts {
			o[k] = v
		}
		o["parse_mode"] = "HTML"
		_, err := a.tg.SendMessage(ctx, chatID, html, o)
		if err == nil {
			return nil
		}
		lastErr = err
		var te *telegram.TelegramError
		if errors.As(err, &te) {
			if te.Code == 429 {
				wait := te.RetryAfter
				if wait <= 0 {
					wait = 1
				}
				if wait > 30 {
					wait = 30
				}
				time.Sleep(time.Duration(wait) * time.Second)
				continue
			}
			if te.Code == 400 && strings.Contains(strings.ToLower(te.Message), "can't parse") {
				plain := tgfmt.ToPlain(html)
				o2 := map[string]any{}
				for k, v := range opts {
					o2[k] = v
				}
				delete(o2, "parse_mode")
				_, err2 := a.tg.SendMessage(ctx, chatID, plain, o2)
				if err2 == nil {
					return nil
				}
				return err2
			}
		}
		return err
	}
	return lastErr
}

func (a *App) safeReplyHTML(ctx context.Context, msg *telegram.Message, text string, replyTo bool) error {
	if msg == nil || msg.Chat == nil {
		return errors.New("missing message chat")
	}
	return a.sendHTML(ctx, msg.Chat.ID, text, a.replyToOpts(msg, replyTo))
}

func (a *App) safeSend(ctx context.Context, msg *telegram.Message, text string) error {
	if msg == nil || msg.Chat == nil {
		return errors.New("missing message chat")
	}
	html := tgfmt.MarkdownToHTML(text)
	parts := tgfmt.Split(html, 3900)
	if len(parts) > 8 {
		summary := tgfmt.Escape(tgfmt.Trunc(tgfmt.ToPlain(html), 3000))
		summary += "\n\n<i>Respons terlalu panjang, dikirim sebagai file.</i>"
		if err := a.sendHTMLPart(ctx, msg.Chat.ID, summary, a.replyToOpts(msg, true)); err != nil {
			return err
		}
		return a.tg.SendFile(ctx, msg.Chat.ID, "response.md", []byte(text), "Full response.")
	}
	return a.sendHTML(ctx, msg.Chat.ID, html, a.replyToOpts(msg, true))
}

func htmlEscape(s string) string {
	return tgfmt.Escape(s)
}

func (a *App) handleStatusCommand(ctx context.Context, msg *telegram.Message) error {
	model := "default"
	if a != nil && a.cfg != nil {
		if m, err := a.cfg.Model.DefaultModelName(); err == nil && m != "" {
			model = m
		}
	}
	if msg != nil && msg.From != nil {
		if u := strings.TrimSpace(loadModelName(msg.From.ID)); u != "" {
			model = u
		}
	}
	activeSkills := []string{}
	if a != nil && a.cfg != nil {
		names, _ := workspace.ReadActiveSkillsFile(a.cfg.Workspace)
		activeSkills = workspace.MergeActiveSkills(names)
	}
	goal := "none"
	if msg != nil && msg.From != nil {
		if st := loadGoalState(msg.From.ID); st != nil && strings.TrimSpace(st.Objective) != "" {
			goal = st.Status + " (" + fmt.Sprintf("%d/%d", st.Rounds, st.MaxRounds) + ")"
		}
	}
	schedCount := 0
	if store := a.ScheduleStore(); store != nil && msg != nil && msg.Chat != nil {
		if jobs, err := store.List(msg.Chat.ID); err == nil {
			schedCount = len(jobs)
		}
	}
	lines := []string{
		"📌 <b>Status</b>",
		"",
		"<b>Model:</b> <code>" + htmlEscape(model) + "</code>",
		"<b>Active skills:</b> <code>" + htmlEscape(fmt.Sprintf("%d", len(activeSkills))) + "</code>",
		"<b>Goal:</b> <code>" + htmlEscape(goal) + "</code>",
		"<b>Schedules:</b> <code>" + fmt.Sprintf("%d", schedCount) + "</code>",
	}
	if len(activeSkills) > 0 {
		lines = append(lines, "<b>Skills:</b> "+htmlEscape(strings.Join(activeSkills, ", ")))
	}
	return a.safeReplyHTML(ctx, msg, strings.Join(lines, "\n"), true)
}
func (a *App) handleStartCommand(ctx context.Context, msg *telegram.Message) error {
	name := ""
	if msg != nil && msg.From != nil {
		name = strings.TrimSpace(msg.From.FirstName)
	}
	if name == "" {
		name = "there"
	}
	name = htmlEscape(name)
	welcome := strings.Join([]string{
		"Halo, <b>" + name + "</b>! 👋",
		"Aku <b>PuruClaw</b> 🦞 — asisten pribadimu di Telegram.",
		"",
		"Aku bisa bantu cari info di web, kelola file, jalankan perintah,",
		"bikin pengingat, dan ingat hal-hal penting tentangmu.",
		"",
		"Biar kenal lebih dekat: <b>mau dipanggil apa?</b>",
		"Dan kamu lebih nyaman ngobrol santai atau formal?",
		"<i>(Ketik /help kapan saja untuk lihat menu.)</i>",
	}, "\n")
	return a.safeReplyHTML(ctx, msg, welcome, true)
}

// handleGoalCommand implements /goal: show, set, or clear the pinned task goal.
func (a *App) handleGoalCommand(ctx context.Context, msg *telegram.Message) error {
	m := a.msg()
	arg := strings.TrimSpace(commandArg(msg.Text))
	gc := a.goalCfg()
	if arg == "" {
		st := loadGoalState(msg.From.ID)
		if st == nil || strings.TrimSpace(st.Objective) == "" {
			return a.safeReplyHTML(ctx, msg, m.GoalNone, true)
		}
		return a.safeReplyHTML(ctx, msg, m.GoalShow(st.Objective, st.Status, st.Reason, st.Rounds, st.MaxRounds), true)
	}
	lower := strings.ToLower(arg)
	switch lower {
	case "clear", "reset":
		_ = goalpkg.Clear(msg.From.ID)
		return a.safeReplyHTML(ctx, msg, m.GoalCleared, true)
	case "pause", "stop-goal":
		st := loadGoalState(msg.From.ID)
		if st == nil || st.Status != goalpkg.StatusActive {
			return a.safeReplyHTML(ctx, msg, m.GoalNoActive, true)
		}
		st.Status = goalpkg.StatusPaused
		st.Reason = m.GoalPausedByUser
		st.UpdatedAt = time.Now().UnixMilli()
		_ = goalpkg.Save(msg.From.ID, st)
		return a.safeReplyHTML(ctx, msg, m.GoalPaused, true)
	case "resume", "continue":
		st := loadGoalState(msg.From.ID)
		if st == nil || (st.Status != goalpkg.StatusPaused && st.Status != goalpkg.StatusBlocked) {
			return a.safeReplyHTML(ctx, msg, m.GoalNoPaused, true)
		}
		st.Status = goalpkg.StatusActive
		st.Reason = ""
		st.Stalls = 0
		st.Rounds = 0
		st.MaxRounds = gc.MaxRounds
		st.UpdatedAt = time.Now().UnixMilli()
		_ = goalpkg.Save(msg.From.ID, st)
		if err := a.safeReplyHTML(ctx, msg, m.GoalResumed, true); err != nil {
			log.Printf("[goal] resume reply: %v", err)
		}
		return a.kickoffGoal(ctx, msg, st)
	}

	if !gc.GoalEnabled() {
		// Manual goal still stored, but no auto loop/judge. Keep simple.
		st := goalpkg.NewState(arg, gc.MaxRounds)
		if err := goalpkg.Save(msg.From.ID, st); err != nil {
			return a.safeReplyHTML(ctx, msg, m.GoalSaveFailed(err.Error()), true)
		}
		return a.safeReplyHTML(ctx, msg, m.GoalSet, true)
	}

	st := goalpkg.NewState(arg, gc.MaxRounds)
	if err := goalpkg.Save(msg.From.ID, st); err != nil {
		return a.safeReplyHTML(ctx, msg, m.GoalSaveFailed(err.Error()), true)
	}
	if err := a.safeReplyHTML(ctx, msg, m.GoalSet, true); err != nil {
		log.Printf("[goal] set reply: %v", err)
	}
	return a.kickoffGoal(ctx, msg, st)
}

func (a *App) kickoffGoal(ctx context.Context, msg *telegram.Message, st *goalpkg.State) error {
	if st == nil || strings.TrimSpace(st.Objective) == "" {
		return nil
	}
	userID := msg.From.ID
	rctx, cancel := context.WithCancel(ctx)
	sess := &busySession{cancel: cancel}
	if !a.tryAcquire(userID, sess) {
		cancel()
		ai.EnqueueInjectedUserPrompt(userID, goalpkg.RenderKickoff(st.Objective))
		return a.safeReplyHTML(ctx, msg, a.msg().Queued, true)
	}
	go func() {
		defer cancel()
		kickMsg := &telegram.Message{
			MessageID: 0,
			From:      msg.From,
			Chat:      msg.Chat,
			Text:      goalpkg.RenderKickoff(st.Objective),
		}
		err := a.processGoalKickoff(rctx, kickMsg, st)
		a.releaseCancel(userID, sess)
		if err != nil {
			log.Printf("[goal] kickoff chat=%d: %v", userID, err)
		}
		owner := ai.ExecOwner{ChatKey: userID, DeliveryChatID: msg.Chat.ID, UserID: userID, Channel: "telegram"}
		a.flushPendingBackgroundExecNotices(owner)
		a.flushPendingInjectedPrompts(owner)
	}()
	return nil
}

func (a *App) processGoalKickoff(ctx context.Context, msg *telegram.Message, st *goalpkg.State) error {
	if st == nil {
		return nil
	}
	// Treat kickoff as a user message through the normal path, but without re-classifying
	// the goal (classifier would see kickoff text). So run agent directly with existing goal.
	userID := msg.From.ID
	stored := a.hist.Get(userID)
	thID, err := a.sendThinking(ctx, msg)
	if err != nil {
		return err
	}
	typingCtx, stopTyping := context.WithCancel(ctx)
	go a.typingLoop(typingCtx, msg.Chat.ID)
	defer stopTyping()
	opts := &ai.ProcessOptions{ChatID: userID, DeliveryChatID: msg.Chat.ID, Channel: "telegram", Model: loadModelName(userID), TaskGoal: st.Objective}
	if msg.From != nil {
		opts.User = &ai.TelegramUser{ID: msg.From.ID, Username: msg.From.Username, FirstName: msg.From.FirstName, LastName: msg.From.LastName}
	}
	if a.cfg != nil && a.cfg.ToolsPreviewModeValue() != "off" {
		opts.OnTool = a.previewHook(ctx, msg.Chat.ID, thID)
	}
	opts.OnCompacting = func(start bool) {
		if start {
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Compacting)
		} else {
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Thinking)
		}
	}
	opts.Compact = a.makeCompactFunc(userID, func() string {
		return activeGoalObjective(userID)
	})
	opts.OnMidRunCompact = func(ctx context.Context) string {
		return activeGoalObjective(userID)
	}
	stored = a.maybeCompactWithFeedback(ctx, userID, stored, msg.Chat.ID, thID, activeGoalObjective(userID))

	currentInput := goalpkg.RenderKickoff(st.Objective)
	for {
		if ctx.Err() != nil {
			if a.tg != nil {
				_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
			}
			return ctx.Err()
		}
		gState := loadGoalState(userID)
		if gState == nil || gState.Status != goalpkg.StatusActive {
			break
		}
		opts.TaskGoal = gState.Objective
		res := a.agent.ProcessMessage(ctx, currentInput, stored, opts)
		if ctx.Err() != nil {
			if a.tg != nil {
				_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
			}
			return ctx.Err()
		}
		historyBefore := stored
		saved := persistResultHistory(stored, currentInput, res)
		_ = a.hist.Set(userID, saved)
		stored = saved
		if err := a.safeSend(ctx, msg, res.Text); err != nil {
			log.Printf("[app] send reply failed: %v", err)
		}

		gState = loadGoalState(userID)
		gc := a.goalCfg()
		if gState == nil || gState.Status != goalpkg.StatusActive || !gc.GoalEnabled() {
			break
		}
		judge, jerr := a.judgeGoal(ctx, userID, gState, historyBefore, currentInput, res.ResponseMessages, res.Text, opts)
		if jerr != nil || strings.TrimSpace(judge.Verdict) == "" {
			if jerr != nil {
				log.Printf("[goal] judge chat=%d: %v", userID, jerr)
			}
			break
		}
		gState = loadGoalState(userID)
		if gState == nil || gState.Status != goalpkg.StatusActive {
			break
		}
		switch judge.Verdict {
		case "done":
			gState.Status = goalpkg.StatusComplete
			gState.Reason = judge.Reason
			gState.UpdatedAt = time.Now().UnixMilli()
			_ = goalpkg.Save(userID, gState)
			if gState.Rounds > 0 {
				_ = a.safeReplyHTML(ctx, msg, a.msg().GoalComplete, false)
			}
			_ = goalpkg.Clear(userID)
			if a.tg != nil {
				_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
			}
			return nil
		case "paused":
			gState.Status = goalpkg.StatusPaused
			gState.Reason = judge.Reason
			gState.UpdatedAt = time.Now().UnixMilli()
			_ = goalpkg.Save(userID, gState)
			_ = a.safeReplyHTML(ctx, msg, a.msg().GoalPaused, false)
			if a.tg != nil {
				_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
			}
			return nil
		case "blocked":
			gState.Status = goalpkg.StatusBlocked
			gState.Reason = judge.Reason
			gState.UpdatedAt = time.Now().UnixMilli()
			_ = goalpkg.Save(userID, gState)
			_ = a.safeReplyHTML(ctx, msg, a.msg().GoalBlocked(judge.Reason), false)
			if a.tg != nil {
				_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
			}
			return nil
		case "continue":
			stalled := sameReason(gState.Reason, judge.Reason) || !hasToolCall(res.ResponseMessages)
			if stalled {
				gState.Stalls++
			} else {
				gState.Stalls = 0
			}
			gState.Reason = judge.Reason
			gState.Rounds++
			gState.MaxRounds = a.goalCfg().MaxRounds
			gState.UpdatedAt = time.Now().UnixMilli()
			if gState.Rounds >= gState.MaxRounds {
				gState.Status = goalpkg.StatusPaused
				_ = goalpkg.Save(userID, gState)
				_ = a.safeReplyHTML(ctx, msg, a.msg().GoalLimit(gState.MaxRounds), false)
				if a.tg != nil {
					_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
				}
				return nil
			}
			if gState.Stalls >= a.goalCfg().MaxStalls {
				gState.Status = goalpkg.StatusPaused
				_ = goalpkg.Save(userID, gState)
				_ = a.safeReplyHTML(ctx, msg, a.msg().GoalStalled(judge.Reason), false)
				if a.tg != nil {
					_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
				}
				return nil
			}
			_ = goalpkg.Save(userID, gState)
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Thinking)
			currentInput = goalpkg.RenderContinuation(gState.Objective, judge.Reason+"\n"+judge.NextStep)
		default:
			if a.tg != nil {
				_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
			}
			return nil
		}
	}
	if a.tg != nil {
		_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
	}
	return nil
}

// handleSchedCommand implements /sched: list jobs, remove one, or show help.
// Full scheduling is conversational via the schedule AI tool.
func (a *App) handleModelCommand(ctx context.Context, msg *telegram.Message) error {
	mm := a.msg()
	arg := commandArg(msg.Text)
	reg := a.agent.Models
	if reg == nil {
		return a.safeReplyHTML(ctx, msg, mm.ModelNotConfigured, true)
	}
	current := loadModelName(msg.From.ID)
	if current == "" {
		current = reg.DefaultName()
	}
	if arg == "" || strings.EqualFold(arg, "list") {
		var b strings.Builder
		b.WriteString(mm.ModelListTitle + "\n")
		for _, mdl := range reg.Info() {
			marker := "•"
			if strings.EqualFold(mdl.Name, current) {
				marker = "→"
			}
			def := ""
			if mdl.Default {
				def = " (default)"
			}
			method := string(mdl.ToolsMethod)
			if method == "" {
				method = "puru"
			}
			fmt.Fprintf(&b, "%s <code>%s</code> [%s] <code>%s</code> tools=%s%s\n", marker, htmlEscape(mdl.Name), htmlEscape(string(mdl.Provider)), htmlEscape(mdl.Model), htmlEscape(method), def)
		}
		b.WriteString("\n" + mm.ModelListHint)
		return a.safeReplyHTML(ctx, msg, strings.TrimSpace(b.String()), true)
	}
	if strings.EqualFold(arg, "default") || strings.EqualFold(arg, "reset") {
		_ = clearModelName(msg.From.ID)
		return a.safeReplyHTML(ctx, msg, mm.ModelReset(reg.DefaultName()), true)
	}
	if !reg.Has(arg) {
		var b strings.Builder
		b.WriteString(mm.ModelUnknown(arg) + "\n")
		for _, mdl := range reg.Info() {
			fmt.Fprintf(&b, "• <code>%s</code>\n", htmlEscape(mdl.Name))
		}
		return a.safeReplyHTML(ctx, msg, strings.TrimSpace(b.String()), true)
	}
	_, name, _ := reg.Resolve(arg)
	if err := saveModelName(msg.From.ID, name); err != nil {
		return a.safeReplyHTML(ctx, msg, mm.ModelSaveFailed(err.Error()), true)
	}
	return a.safeReplyHTML(ctx, msg, mm.ModelSet(name), true)
}

func (a *App) handleSchedCommand(ctx context.Context, msg *telegram.Message) error {
	mm := a.msg()
	text := strings.TrimSpace(msg.Text)
	fields := strings.Fields(text)
	if len(fields) >= 3 && (fields[1] == "remove" || fields[1] == "rm" || fields[1] == "del") {
		id := strings.TrimSpace(fields[2])
		store := a.ScheduleStore()
		if store == nil {
			return a.safeReplyHTML(ctx, msg, mm.SchedUnavailable("workspace not configured"), true)
		}
		if err := store.Remove(id); err != nil {
			return a.safeReplyHTML(ctx, msg, mm.SchedRemoveFail(err.Error()), true)
		}
		return a.safeReplyHTML(ctx, msg, mm.SchedRemoved(id), true)
	}
	store := a.ScheduleStore()
	if store == nil {
		return a.safeReplyHTML(ctx, msg, mm.SchedUnavailable("workspace not configured"), true)
	}
	chatID := msg.Chat.ID
	jobs, err := store.List(chatID)
	if err != nil {
		return a.safeReplyHTML(ctx, msg, mm.SchedListFail(err.Error()), true)
	}
	return a.safeReplyHTML(ctx, msg, FormatScheduleList(mm, jobs), true)
}

// handleSkillsCommand implements /skills: list and manage workspace active skills.
func (a *App) handleSkillsCommand(ctx context.Context, msg *telegram.Message) error {
	mm := a.msg()
	ws := ""
	if a != nil && a.cfg != nil {
		ws = a.cfg.Workspace
	}
	if strings.TrimSpace(ws) == "" {
		return a.safeReplyHTML(ctx, msg, mm.SkillsUnavailable("workspace not configured"), true)
	}
	policy := workspace.SkillsPolicy{}
	if a != nil && a.cfg != nil {
		policy = a.cfg.SkillsPolicy()
	}
	installed := workspace.FilterSkills(workspace.ListSkills(ws), policy)

	arg := strings.TrimSpace(commandArg(msg.Text))
	if arg != "" {
		fields := strings.Fields(arg)
		sub := strings.ToLower(fields[0])
		name := ""
		if len(fields) > 1 {
			name = strings.TrimSpace(strings.Join(fields[1:], " "))
		}
		switch sub {
		case "on", "enable":
			if name == "" {
				return a.safeReplyHTML(ctx, msg, "🧩 <b>Skills</b>\n\nUsage: <code>/skills on &lt;name&gt;</code>", true)
			}
			info, ok := workspace.GetSkillInfo(ws, name)
			if !ok {
				return a.safeReplyHTML(ctx, msg, "🧩 <b>Skills</b>\n\nSkill not found: <code>"+htmlEscape(name)+"</code>", true)
			}
			if !policy.Allows(info.Name) {
				return a.safeReplyHTML(ctx, msg, "🧩 <b>Skills</b>\n\nSkill is blocked by policy: <code>"+htmlEscape(info.Name)+"</code>", true)
			}
			active, _ := workspace.ReadActiveSkillsFile(ws)
			active = workspace.MergeActiveSkills(active, []string{info.Name})
			if err := workspace.WriteActiveSkillsFile(ws, active); err != nil {
				return a.safeReplyHTML(ctx, msg, mm.SkillsUnavailable(err.Error()), true)
			}
			return a.safeReplyHTML(ctx, msg, "🧩 <b>Skill activated</b>\n\n<code>"+htmlEscape(info.Name)+"</code> is now active (global workspace).", true)
		case "off", "disable":
			if name == "" {
				return a.safeReplyHTML(ctx, msg, "🧩 <b>Skills</b>\n\nUsage: <code>/skills off &lt;name&gt;</code>", true)
			}
			active, _ := workspace.ReadActiveSkillsFile(ws)
			next := make([]string, 0, len(active))
			removed := false
			for _, n := range active {
				if strings.EqualFold(strings.TrimSpace(n), name) {
					removed = true
					continue
				}
				next = append(next, n)
			}
			if err := workspace.WriteActiveSkillsFile(ws, next); err != nil {
				return a.safeReplyHTML(ctx, msg, mm.SkillsUnavailable(err.Error()), true)
			}
			if !removed {
				return a.safeReplyHTML(ctx, msg, "🧩 <b>Skills</b>\n\nSkill was not active: <code>"+htmlEscape(name)+"</code>", true)
			}
			return a.safeReplyHTML(ctx, msg, "🧩 <b>Skill deactivated</b>\n\n<code>"+htmlEscape(name)+"</code> removed from active skills (global workspace).", true)
		case "info":
			if name == "" {
				return a.safeReplyHTML(ctx, msg, "🧩 <b>Skills</b>\n\nUsage: <code>/skills info &lt;name&gt;</code>", true)
			}
			info, ok := workspace.GetSkillInfo(ws, name)
			if !ok {
				return a.safeReplyHTML(ctx, msg, "🧩 <b>Skills</b>\n\nSkill not found: <code>"+htmlEscape(name)+"</code>", true)
			}
			body, _ := workspace.LoadSkill(ws, info.Name)
			body = strings.TrimSpace(body)
			if len([]rune(body)) > 500 {
				body = string([]rune(body)[:500]) + "…"
			}
			card := "🧩 <b>Skill</b>\n\n<b>Name:</b> <code>" + htmlEscape(info.Name) + "</code>"
			if strings.TrimSpace(info.Description) != "" {
				card += "\n<b>Description:</b> " + htmlEscape(info.Description)
			}
			if body != "" {
				card += "\n\n<pre>" + htmlEscape(body) + "</pre>"
			}
			return a.safeReplyHTML(ctx, msg, card, true)
		default:
			// fall through to list
		}
	}

	activeNames, _ := workspace.ReadActiveSkillsFile(ws)
	activeNames = workspace.MergeActiveSkills(activeNames)
	active := make([]string, 0, len(activeNames))
	for _, name := range activeNames {
		if info, ok := workspace.GetSkillInfo(ws, name); ok && policy.Allows(info.Name) {
			active = append(active, info.Name)
		}
	}
	return a.safeReplyHTML(ctx, msg, FormatSkillsList(mm, installed, active), true)
}

// FormatSkillsList renders installed + active skills for /skills output.
func FormatSkillsList(mm i18n.Messages, installed []workspace.SkillInfo, active []string) string {
	if len(installed) == 0 {
		return mm.SkillsNone
	}
	isActive := map[string]bool{}
	for _, name := range active {
		isActive[strings.ToLower(strings.TrimSpace(name))] = true
	}
	lines := make([]string, 0, len(installed))
	for _, s := range installed {
		mark := "○"
		if isActive[strings.ToLower(s.Name)] {
			mark = "●"
		}
		desc := strings.TrimSpace(s.Description)
		if len(desc) > 100 {
			desc = desc[:100] + "…"
		}
		name := htmlEscape(s.Name)
		if desc != "" {
			lines = append(lines, mark+" <code>"+name+"</code> — "+htmlEscape(desc))
		} else {
			lines = append(lines, mark+" <code>"+name+"</code>")
		}
	}
	out := mm.SkillsTitle(len(installed), len(active)) + "\n" + strings.Join(lines, "\n")
	if len(active) > 0 {
		out += "\n\n" + mm.SkillsActive(strings.Join(active, ", "))
	} else {
		out += "\n\n" + mm.SkillsNoActive
	}
	return out
}

func (a *App) flushPendingInjectedPrompts(owner ai.ExecOwner) {
	if a == nil || owner.ChatKey == 0 {
		return
	}
	if ai.HasActiveAgentRun(owner.ChatKey) {
		return
	}
	if _, busy := a.busy.Load(owner.UserID); busy {
		return
	}
	prompts := ai.DrainInjectedUserPrompts(owner.ChatKey)
	if len(prompts) == 0 {
		return
	}
	deliveryChatID := owner.DeliveryChatID
	if deliveryChatID == 0 {
		deliveryChatID = owner.ChatKey
	}
	userID := owner.UserID
	if userID == 0 {
		userID = owner.ChatKey
	}
	joined := strings.Join(prompts, "\n\n")
	msg := &telegram.Message{
		MessageID: 0,
		From:      &telegram.User{ID: userID},
		Chat:      &telegram.Chat{ID: deliveryChatID},
		Text:      joined,
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		sess := &busySession{cancel: cancel}
		if !a.tryAcquire(userID, sess) {
			for _, p := range prompts {
				ai.EnqueueInjectedUserPrompt(owner.ChatKey, p)
			}
			return
		}
		err := a.processMessage(ctx, msg, joined)
		a.releaseCancel(userID, sess)
		if err != nil {
			log.Printf("[app] injected prompt flush chat %d: %v", deliveryChatID, err)
		}
		a.flushPendingBackgroundExecNotices(owner)
		a.flushPendingInjectedPrompts(owner)
	}()
}
