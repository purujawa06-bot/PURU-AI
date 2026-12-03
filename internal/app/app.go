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
	"github.com/purujawa06-bot/PURU-AI/internal/history"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/prompt"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

const maxMessageLength = 4096

// Status texts for the shared thinking message lifecycle:
// "thinking" -> "compacting" (during summarize) -> "thinking" (agent run).
const (
	thinkingText   = "🤔 ..."
	compactingText = "🗜️ Compacting memory..."
)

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
		return a.safeReply(ctx, msg, "⛔ Sorry, you are not registered to use this bot.", true)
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
			return a.safeReply(ctx, msg, "Send /ai <question>.", true)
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
			return a.safeReply(ctx, msg, "⏳ Still processing your previous message, please wait a moment...", true)
		}
		updateGoalIfTask(userID, userMessage)
		ai.EnqueueInjectedUserPrompt(userID, userMessage)
		return a.safeReply(ctx, msg, "📝 Pesan diterima, akan disisipkan ke proses yang sedang berjalan.", true)
	}
	updateGoalIfTask(userID, userMessage)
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
	case "/help", "/clear", "/token", "/stop", "/sched", "/skills", "/model", "/goal":
		return true
	}
	return false
}

func (a *App) handleCommand(ctx context.Context, msg *telegram.Message) error {
	switch commandName(msg.Text) {
	case "/stop":
		if a.stopUser(msg.From.ID) {
			return a.safeReply(ctx, msg, "⏹️ Process stopped.", true)
		}
		return a.safeReply(ctx, msg, "No process is running.", true)
	case "/token":
		modelName := loadModelName(msg.From.ID)
		used := history.TokenCountFull(a.renderedSystemFor(msg.From.ID), a.hist.Get(msg.From.ID))
		limit := a.cfg.EffectiveHistoryTokenBudgetFor(modelName)
		window, assumed := a.cfg.EffectiveContextWindowFor(modelName)
		compactAt, keep := a.cfg.CompactionPercents()
		keepBudget := a.cfg.EffectiveRecentTailBudgetFor(modelName)
		return a.safeReply(ctx, msg, tokenInfo(used, limit, window, assumed, compactAt, keep, keepBudget), true)
	case "/help":
		return a.safeReply(ctx, msg, "PURU-AI lightweight — just send any message.\n/clear = clear history.\n/token = memory token usage info.\n/stop = stop the running process.\n/sched = list scheduled jobs (ask me to schedule, e.g. \"every day 6am WIB check stocks\").\n/skills = list installed and active skills.\n/model = list or switch AI model.\n/goal = show or set the pinned task goal (/goal <text>, /goal clear).\nIn groups: call via /ai <question> (e.g. /ai explain Raft).", true)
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
		return a.safeReply(ctx, msg, "History cleared.", true)
	}
}

// tokenInfo reports history usage vs the compaction limit and the effective
// compaction policy.
func tokenInfo(used, limit, window int, assumed bool, compactAt, keep, keepBudget int) string {
	if limit <= 0 {
		limit = 30000
	}
	if used < 0 {
		used = 0
	}
	pct := float64(used) / float64(limit) * 100
	left := limit - used
	if left < 0 {
		left = 0
	}
	windowLabel := fmtInt(window)
	if assumed {
		windowLabel += " (asumsi)"
	}
	return "📊 Token memory: " + fmtInt(used) + " / " + fmtInt(limit) +
		" (" + fmtPct(pct) + ")\n" +
		"Context window: " + windowLabel + "\n" +
		"Ringkas di " + fmtInt(limit) + " (" + strconv.Itoa(compactAt) + "%) · simpan " + fmtInt(keepBudget) + " terbaru (" + strconv.Itoa(keep) + "%)\n" +
		"Sisa sebelum ringkas: " + fmtInt(left) + "."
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
// request (template + memory/MEMORY.md + latest memory/context/*.md summary)
// so token counting matches reality.
func (a *App) renderedSystem() string {
	return a.renderedSystemFor(0)
}

// renderedSystemFor renders the prompt exactly like a real request for the
// given chat: it adds that chat's runtime-active skills so the token count
// includes the injected skill bodies.
func (a *App) renderedSystemFor(chatID int64) string {
	mem := ""
	summary := ""
	workspace := ""
	if a.cfg != nil {
		if b, err := os.ReadFile(a.cfg.MemoryPath()); err == nil {
			mem = string(b)
		}
		summary = memory.LatestSummary(a.cfg.Workspace)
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
		Summary:      summary,
		ActiveSkills: ai.ActiveSkillsFor(a.agent, opts),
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
// and pins the goal. On failure history is kept as-is for retry.
func (a *App) runCompact(ctx context.Context, userID int64, stored []*messages.Message, goal string) []*messages.Message {
	if a.mem.Model == nil && a.agent != nil {
		a.mem.Model = a.agent.DefaultModel()
	}
	prevSummary := ""
	if a.cfg != nil {
		prevSummary = memory.LatestSummary(a.cfg.Workspace)
	}
	transcript := memory.BuildTranscript(memory.TranscriptInput{
		Goal:        goal,
		PrevSummary: prevSummary,
		History:     stored,
	})
	rel, err := a.mem.Compact(ctx, transcript)
	if err != nil {
		log.Printf("[memory] compact failed: %v", err)
		return stored
	}
	if rel == "" {
		return stored
	}
	kept := history.KeepRecentTail(stored, a.tailBudgetFor(loadModelName(userID)))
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
// history keeps only the last user+assistant exchange, and the new summary
// flows into the system prompt on the next request (see memory.LatestSummary).
// On summarize failure history is kept as-is and the next message retries.
func (a *App) maybeCompact(ctx context.Context, userID int64, stored []*messages.Message) []*messages.Message {
	if !a.compactNeededFor(userID, stored) {
		return stored
	}
	return a.runCompact(ctx, userID, stored, loadGoal(userID))
}

// maybeCompactWithFeedback wraps runCompact with Telegram status updates on
// the shared thinking message: it shows compactingText while the summarize
// model call runs, then edits the same message back to thinkingText when
// compaction finishes (success or failure) so the agent run continues from
// the loading state. When no compaction triggers, stored is returned
// untouched without any Telegram edit.
func (a *App) maybeCompactWithFeedback(ctx context.Context, userID int64, stored []*messages.Message, chatID, thinkingID int64, goal string) []*messages.Message {
	if !a.compactNeededFor(userID, stored) {
		return stored
	}
	a.editThinking(ctx, chatID, thinkingID, compactingText)
	kept := a.runCompact(ctx, userID, stored, goal)
	a.editThinking(ctx, chatID, thinkingID, thinkingText)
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
			return a.safeReply(ctx, msg, "⛔ Failed to download the uploaded file: "+err.Error(), true)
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

	goal := loadGoal(userID)
	// No pruning/capping — history grows until the compaction trigger.
	// The same thinking message shows compacting progress, then flips back
	// to the loading state when summarize finishes.
	stored = a.maybeCompactWithFeedback(ctx, userID, stored, msg.Chat.ID, thID, goal)

	opts := &ai.ProcessOptions{ChatID: userID, DeliveryChatID: msg.Chat.ID, Channel: "telegram", TaskGoal: goal, Model: loadModelName(userID)}
	if msg.From != nil {
		opts.User = &ai.TelegramUser{
			ID: msg.From.ID, Username: msg.From.Username,
			FirstName: msg.From.FirstName, LastName: msg.From.LastName,
		}
	}
	if a.cfg.ShowToolsPreview() {
		opts.OnTool = a.previewHook(ctx, msg.Chat.ID, thID)
	}
	opts.OnCompacting = func(start bool) {
		if start {
			a.editThinking(ctx, msg.Chat.ID, thID, compactingText)
		} else {
			a.editThinking(ctx, msg.Chat.ID, thID, thinkingText)
		}
	}
	opts.Compact = func(ctx context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		if a.mem.Model == nil && a.agent != nil {
			a.mem.Model = a.agent.DefaultModel()
		}
		if _, err := a.mem.Compact(ctx, msgs); err != nil {
			return nil, err
		}
		// msgs is the compaction transcript built by the agent; keep a recent
		// tail from it. Synthetic goal/prev-summary markers at the start are
		// dropped by the tail selector; ensureGoalKept re-adds the goal.
		kept := history.KeepRecentTail(msgs, a.tailBudgetFor(loadModelName(userID)))
		kept = ensureGoalKept(kept, goal)
		_ = a.hist.Set(userID, kept)
		return kept, nil
	}

	res := a.agent.ProcessMessage(ctx, userMessage, stored, opts)
	if ctx.Err() != nil {
		if a.tg != nil {
			_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
		}
		return ctx.Err()
	}

	var saved []*messages.Message
	if len(res.PersistHistory) > 0 {
		saved = messages.SanitizeHistoryMessages(res.PersistHistory)
	} else {
		saved = make([]*messages.Message, 0, len(stored)+1+len(res.InjectedUserMessages)+len(res.ResponseMessages))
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
	}
	_ = a.hist.Set(userID, saved)

	if err := a.safeSend(ctx, msg, res.Text); err != nil {
		log.Printf("[app] send reply failed: %v", err)
	}
	if a.tg != nil {
		_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, thID)
	}
	return nil
}

func (a *App) sendThinking(ctx context.Context, msg *telegram.Message) (int64, error) {
	if a.tg == nil {
		return 0, errors.New("telegram client not configured")
	}
	opts := map[string]any{}
	if msg != nil && msg.MessageID > 0 {
		opts["reply_to_message_id"] = msg.MessageID
	}
	return a.tg.SendMessage(ctx, msg.Chat.ID, thinkingText, opts)
}

// previewHook returns an OnTool callback that live-edits the thinking message
// with the tools being used (throttled: max ~1 edit per 1.2s).
func (a *App) previewHook(ctx context.Context, chatID, msgID int64) func(string, map[string]any) {
	var mu sync.Mutex
	lines := []string{}
	var last time.Time
	return func(name string, args map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, "🔧 "+name+" "+truncPreview(toolArgPreview(name, args)))
		if len(lines) > 6 {
			lines = lines[len(lines)-6:]
		}
		if time.Since(last) < 1200*time.Millisecond {
			return
		}
		last = time.Now()
		if a.tg == nil {
			return
		}
		if err := a.tg.EditMessage(ctx, chatID, msgID, strings.Join(lines, "\n")); err != nil {
			log.Printf("[app] preview edit: %v", err)
		}
	}
}

// toolArgPreview shows the most relevant arg for a tool call.
func toolArgPreview(name string, args map[string]any) string {
	switch name {
	case "read_file", "write_file", "list_dir", "edit_file", "edit_file_by_line", "append_file", "telegram_sendfile":
		return previewStr(args["path"])
	case "use_skill", "stop_skill":
		return previewStr(args["name"])
	case "run_shell_command":
		return previewStr(args["command"])
	case "web_search":
		return previewStr(args["query"])
	case "web_fetch":
		return previewStr(args["url"])
	default:
		return ""
	}
}

func previewStr(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func truncPreview(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

func (a *App) safeReply(ctx context.Context, msg *telegram.Message, text string, replyTo bool) error {
	opts := map[string]any{}
	if replyTo && msg.MessageID > 0 {
		opts["reply_to_message_id"] = msg.MessageID
	}
	return a.withMarkdownFallback(func(pm string) error {
		o := map[string]any{}
		for k, v := range opts {
			o[k] = v
		}
		if pm != "" {
			o["parse_mode"] = pm
		}
		_, err := a.tg.SendMessage(ctx, msg.Chat.ID, text, o)
		return err
	})
}

func (a *App) safeSend(ctx context.Context, msg *telegram.Message, text string) error {
	if len(text) > maxMessageLength {
		_ = a.safeReply(ctx, msg, "⚠️ Response too long, sent as a file.", false)
		return a.tg.SendFile(ctx, msg.Chat.ID, "response.md", []byte(text), "Full response.")
	}
	return a.safeReply(ctx, msg, text, true)
}

func (a *App) withMarkdownFallback(fn func(parseMode string) error) error {
	if err := fn("Markdown"); err == nil {
		return nil
	} else {
		var te *telegram.TelegramError
		if errors.As(err, &te) && te.Code == 400 && strings.Contains(te.Message, "parse entities") {
			return fn("")
		}
		return err
	}
}

// handleGoalCommand implements /goal: show, set, or clear the pinned task goal.
func (a *App) handleGoalCommand(ctx context.Context, msg *telegram.Message) error {
	arg := commandArg(msg.Text)
	if arg == "" {
		goal := loadGoal(msg.From.ID)
		if strings.TrimSpace(goal) == "" {
			return a.safeReply(ctx, msg, "No pinned goal. Use /goal <text> to set one.", true)
		}
		return a.safeReply(ctx, msg, "🎯 Pinned goal:\n"+goal, true)
	}
	if strings.EqualFold(arg, "clear") || strings.EqualFold(arg, "reset") {
		_ = clearGoal(msg.From.ID)
		return a.safeReply(ctx, msg, "Goal cleared.", true)
	}
	if err := saveGoal(msg.From.ID, arg); err != nil {
		return a.safeReply(ctx, msg, "Failed to save goal: "+err.Error(), true)
	}
	return a.safeReply(ctx, msg, "🎯 Goal set.", true)
}

// handleSchedCommand implements /sched: list jobs, remove one, or show help.
// Full scheduling is conversational via the schedule AI tool.
func (a *App) handleModelCommand(ctx context.Context, msg *telegram.Message) error {
	arg := commandArg(msg.Text)
	reg := a.agent.Models
	if reg == nil {
		return a.safeReply(ctx, msg, "Model registry is not configured.", true)
	}
	current := loadModelName(msg.From.ID)
	if current == "" {
		current = reg.DefaultName()
	}
	if arg == "" || strings.EqualFold(arg, "list") {
		var b strings.Builder
		b.WriteString("Models:\n")
		for _, m := range reg.Info() {
			marker := " "
			if strings.EqualFold(m.Name, current) {
				marker = "*"
			}
			def := ""
			if m.Default {
				def = " (default)"
			}
			method := string(m.ToolsMethod)
			if method == "" {
				method = "native"
			}
			fmt.Fprintf(&b, "%s %s [%s] %s tools=%s%s\n", marker, m.Name, m.Provider, m.Model, method, def)
		}
		b.WriteString("\nUse /model <name> to switch. Use /model default to reset.")
		return a.safeReply(ctx, msg, strings.TrimSpace(b.String()), true)
	}
	if strings.EqualFold(arg, "default") || strings.EqualFold(arg, "reset") {
		_ = clearModelName(msg.From.ID)
		return a.safeReply(ctx, msg, "Model reset to default: "+reg.DefaultName(), true)
	}
	if !reg.Has(arg) {
		var b strings.Builder
		b.WriteString("Unknown model: " + arg + "\nAvailable:\n")
		for _, m := range reg.Info() {
			fmt.Fprintf(&b, "- %s\n", m.Name)
		}
		return a.safeReply(ctx, msg, strings.TrimSpace(b.String()), true)
	}
	// Resolve canonical name.
	_, name, _ := reg.Resolve(arg)
	if err := saveModelName(msg.From.ID, name); err != nil {
		return a.safeReply(ctx, msg, "Failed to save model: "+err.Error(), true)
	}
	return a.safeReply(ctx, msg, "Model set to: "+name, true)
}
func (a *App) handleSchedCommand(ctx context.Context, msg *telegram.Message) error {
	text := strings.TrimSpace(msg.Text)
	fields := strings.Fields(text)
	if len(fields) >= 3 && (fields[1] == "remove" || fields[1] == "rm" || fields[1] == "del") {
		id := strings.TrimSpace(fields[2])
		store := a.ScheduleStore()
		if store == nil {
			return a.safeReply(ctx, msg, "Schedule unavailable: workspace not configured.", true)
		}
		if err := store.Remove(id); err != nil {
			return a.safeReply(ctx, msg, "Cannot remove job: "+err.Error(), true)
		}
		return a.safeReply(ctx, msg, "Removed job "+id+".", true)
	}
	store := a.ScheduleStore()
	if store == nil {
		return a.safeReply(ctx, msg, "Schedule unavailable: workspace not configured.", true)
	}
	chatID := msg.Chat.ID
	jobs, err := store.List(chatID)
	if err != nil {
		return a.safeReply(ctx, msg, "Cannot list jobs: "+err.Error(), true)
	}
	return a.safeReply(ctx, msg, FormatScheduleList(jobs), true)
}

// handleSkillsCommand implements /skills: list installed skills plus
// which ones are active for this chat (frontmatter + runtime use_skill).
func (a *App) handleSkillsCommand(ctx context.Context, msg *telegram.Message) error {
	ws := ""
	if a != nil && a.cfg != nil {
		ws = a.cfg.Workspace
	}
	if strings.TrimSpace(ws) == "" {
		return a.safeReply(ctx, msg, "Skills unavailable: workspace not configured.", true)
	}
	installed := workspace.ListSkills(ws)
	policy := workspace.SkillsPolicy{}
	if a != nil && a.cfg != nil {
		policy = a.cfg.SkillsPolicy()
	}
	installed = workspace.FilterSkills(installed, policy)
	active := []string{}
	if a != nil && a.agent != nil {
		opts := &ai.ProcessOptions{ChatID: msg.From.ID}
		frontmatter := workspace.Load(ws).FrontmatterSkills
		active = workspace.MergeActiveSkills(frontmatter, ai.ActiveSkillsFor(a.agent, opts))
		// Keep only policy-allowed + still-installed names.
		allowed := map[string]struct{}{}
		for _, s := range installed {
			allowed[strings.ToLower(s.Name)] = struct{}{}
		}
		kept := active[:0]
		for _, name := range active {
			if _, ok := allowed[strings.ToLower(strings.TrimSpace(name))]; !ok {
				continue
			}
			if !policy.Allows(name) {
				continue
			}
			kept = append(kept, name)
		}
		active = kept
	}
	return a.safeReply(ctx, msg, FormatSkillsList(installed, active), true)
}

// FormatSkillsList renders installed + active skills for /skills output.
func FormatSkillsList(installed []workspace.SkillInfo, active []string) string {
	if len(installed) == 0 {
		return "No skills installed. Ask me to find one (e.g. \"find a skill for pdf\")."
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
		if desc != "" {
			lines = append(lines, mark+" "+s.Name+" — "+desc)
		} else {
			lines = append(lines, mark+" "+s.Name)
		}
	}
	out := "🧩 Skills (" + strconv.Itoa(len(installed)) + " installed"
	if len(active) > 0 {
		out += ", " + strconv.Itoa(len(active)) + " active"
	}
	out += "):\n" + strings.Join(lines, "\n")
	if len(active) > 0 {
		out += "\n\nActive: " + strings.Join(active, ", ")
	} else {
		out += "\n\nNo active skills. Use `use_skill` or list in AGENTS.md frontmatter."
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
	updateGoalIfTask(owner.ChatKey, joined)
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
