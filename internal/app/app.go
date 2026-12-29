// Package app: slim Telegram handler for the lightweight local assistant.
// Text + user file uploads (saved to <workspace>/user_upload).
// Includes Picoclaw cron-like scheduled tasks via the schedule tool + runner.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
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
	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	profpkg "github.com/purujawa06-bot/PURU-AI/internal/profile"
	"github.com/purujawa06-bot/PURU-AI/internal/prompt"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
	"github.com/tmc/langchaingo/llms"
)

const maxMessageLength = 4096

// Status messages for the shared thinking message lifecycle are provided by i18n.

type App struct {
	mu        sync.RWMutex
	cfg       *config.Config
	tg        *telegram.API
	hist      *history.Store
	agent     *ai.Agent
	mem       *memory.Manager
	http      *http.Client
	busy      sync.Map
	notifyRun sync.Map // chatKey -> struct{}, prevents concurrent background-exec notify spawns

	botUsername string

	settingsMu  sync.Mutex
	pending     map[int64]pendingSetting
	modelDrafts map[int64]*modelDraft

	mcpConfirmMu sync.Mutex
	mcpConfirms  map[string]chan bool
	mcpRefreshWG sync.WaitGroup

	// Background compaction (in-memory only, lost on restart): held summaries
	// written ahead of the trigger or deferred async at the trigger,
	// swapped in when due.
	compactHeldMu   sync.Mutex
	compactHeld     map[int64]*heldSummary
	compactInflight map[int64]bool

	versionMu       sync.Mutex
	coreVersion     string
	launcherVersion string
	latestVersion   string
	minLauncher     string
	updateCheckedAt time.Time
	shutdownFn      func(reason string)
}

type pendingSettingKind string

const (
	pendingModelBaseURL       pendingSettingKind = "model.base_url"
	pendingModelAPIKey        pendingSettingKind = "model.api_key"
	pendingModelDefault       pendingSettingKind = "model.default"
	pendingModelTemperature   pendingSettingKind = "model.temperature"
	pendingAllowedUserAdd     pendingSettingKind = "access.add"
	pendingTimezone           pendingSettingKind = "general.timezone"
	pendingGoalObjective      pendingSettingKind = "goal.objective"
	pendingMCPAddServer       pendingSettingKind = "mcp.add"
	pendingMCPTimeoutConnect  pendingSettingKind = "mcp.timeout.connect"
	pendingMCPTimeoutCall     pendingSettingKind = "mcp.timeout.call"
	pendingMCPTimeoutInstall  pendingSettingKind = "mcp.timeout.install"
	pendingModelEntryName     pendingSettingKind = "model.entry.name"
	pendingModelEntryModel    pendingSettingKind = "model.entry.model"
	pendingModelEntryBaseURL  pendingSettingKind = "model.entry.base_url"
	pendingModelEntryAPIKey   pendingSettingKind = "model.entry.api_key"
	pendingModelEntryContext  pendingSettingKind = "model.entry.context"
	pendingModelDraftName     pendingSettingKind = "model.draft.name"
	pendingModelDraftModel    pendingSettingKind = "model.draft.model"
	pendingModelDraftBaseURL  pendingSettingKind = "model.draft.base_url"
	pendingModelDraftAPIKey   pendingSettingKind = "model.draft.api_key"
	pendingModelDraftContext  pendingSettingKind = "model.draft.context"
	pendingCompactionCompact  pendingSettingKind = "compaction.compact_at"
	pendingCompactionKeep     pendingSettingKind = "compaction.keep"
	pendingAgentMaxIterations pendingSettingKind = "agent.max_iterations"
	pendingAgentLoopDelay     pendingSettingKind = "agent.loop_delay"
	pendingAgentExecMemory    pendingSettingKind = "agent.exec_memory"
	pendingAgentWorkspace     pendingSettingKind = "agent.workspace"
	pendingAgentSkillsAllow   pendingSettingKind = "agent.skills_allow"
	pendingGoalMaxRounds      pendingSettingKind = "goal.max_rounds"
	pendingGoalMaxStalls      pendingSettingKind = "goal.max_stalls"
	pendingGoalModel          pendingSettingKind = "goal.model"
	pendingUpdateInterval     pendingSettingKind = "update.interval"
	pendingUpdateChannel      pendingSettingKind = "update.channel"
	pendingUpdateRepo         pendingSettingKind = "update.repo"
	pendingSearchAIModel      pendingSettingKind = "search.aistudio.model"
	pendingSearchAIKey        pendingSettingKind = "search.aistudio.key"
	pendingSearchExaKey       pendingSettingKind = "search.exa.key"
)

type pendingSetting struct {
	Kind      pendingSettingKind
	ChatID    int64
	MessageID int64
	Index     int
}

type modelDraft struct {
	Step          int
	Name          string
	Model         string
	Provider      string
	BaseURL       string
	APIKey        string
	ContextWindow int
	ToolsMethod   string
}

const (
	modelDraftStepName = iota
	modelDraftStepModel
	modelDraftStepProvider
	modelDraftStepBaseURL
	modelDraftStepAPIKey
	modelDraftStepContext
	modelDraftStepTools
	modelDraftStepConfirm
)

func New(cfg *config.Config, tg *telegram.API, h *history.Store, a *ai.Agent, m *memory.Manager) *App {
	app := &App{cfg: cfg, tg: tg, hist: h, agent: a, mem: m, pending: map[int64]pendingSetting{}, modelDrafts: map[int64]*modelDraft{}, mcpConfirms: map[string]chan bool{}}
	if a != nil && a.MCP == nil && cfg != nil {
		store := mcp.NewStore(cfg.ConfigDir)
		a.MCP = mcp.NewManager(store, cfg.Workspace, cfg.ConfigDir)
		// Best-effort background refresh so configured servers connect lazily.
		app.mcpRefreshWG.Add(1)
		go func() {
			defer app.mcpRefreshWG.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = a.MCP.Refresh(ctx)
		}()
	}
	app.registerBackgroundExecHandler()
	return app
}

func (a *App) Close() {
	if a == nil {
		return
	}
	a.mcpRefreshWG.Wait()
	if a.agent == nil || a.agent.MCP == nil {
		return
	}
	_ = a.agent.MCP.Close()
}

func (a *App) SetHTTPClient(hc *http.Client) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.http = hc
	a.mu.Unlock()
}

func (a *App) SetBotUsername(name string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	a.botUsername = strings.TrimPrefix(strings.TrimSpace(name), "@")
	a.mu.Unlock()
}

func (a *App) SetVersion(core, launcher string) {
	if a == nil {
		return
	}
	a.versionMu.Lock()
	a.coreVersion = strings.TrimSpace(core)
	a.launcherVersion = strings.TrimSpace(launcher)
	a.versionMu.Unlock()
}

func (a *App) SetShutdown(fn func(reason string)) {
	if a == nil {
		return
	}
	a.versionMu.Lock()
	a.shutdownFn = fn
	a.versionMu.Unlock()
}

func (a *App) requestShutdown(reason string) {
	if a == nil {
		return
	}
	a.versionMu.Lock()
	fn := a.shutdownFn
	a.versionMu.Unlock()
	if fn != nil {
		fn(reason)
	}
}

func (a *App) versionInfo() (core, launcher, latest, minLauncher string, checkedAt time.Time) {
	a.versionMu.Lock()
	defer a.versionMu.Unlock()
	return a.coreVersion, a.launcherVersion, a.latestVersion, a.minLauncher, a.updateCheckedAt
}

func (a *App) setLatestUpdate(latest, minLauncher string) {
	a.versionMu.Lock()
	a.latestVersion = strings.TrimSpace(latest)
	a.minLauncher = strings.TrimSpace(minLauncher)
	a.updateCheckedAt = time.Now()
	a.versionMu.Unlock()
}

func (a *App) botUsernameForChat() string {
	a.mu.RLock()
	name := a.botUsername
	a.mu.RUnlock()
	return name
}

func (a *App) getCfg() *config.Config {
	a.mu.RLock()
	cfg := a.cfg
	a.mu.RUnlock()
	return cfg
}

func (a *App) getAgent() *ai.Agent {
	a.mu.RLock()
	ag := a.agent
	a.mu.RUnlock()
	return ag
}

func (a *App) httpClient() *http.Client {
	a.mu.RLock()
	hc := a.http
	a.mu.RUnlock()
	if hc != nil {
		return hc
	}
	return &http.Client{}
}

func (a *App) modelReady() bool {
	ag := a.getAgent()
	cfg := a.getCfg()
	if ag == nil || cfg == nil || !cfg.ModelConfigured() {
		return false
	}
	return ag.ModelFor(nil) != nil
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
	if upd.CallbackQuery != nil {
		return a.handleCallback(ctx, upd.CallbackQuery)
	}
	if upd.Message == nil || upd.Message.From == nil || upd.Message.Chat == nil {
		return nil
	}
	msg := upd.Message
	userID := msg.From.ID

	// 1. Filter: In groups, only respond to /ai or bot commands (or unknown
	// commands addressed to this bot) to avoid spamming unauthorized users.
	userMessage := msg.Text
	if isGroupChat(msg.Chat.Type) {
		if !isCommand(msg.Text) {
			rest, ok := parseAICommand(msg.Text)
			if ok {
				userMessage = strings.TrimSpace(rest)
			} else if isUnknownCommand(msg.Text) {
				if !shouldAnnounceUnknown(msg.Text, a.botUsernameForChat()) {
					return nil
				}
				// fall through to permission + unknown-command handler.
			} else {
				return nil
			}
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

	// Unknown command: reply with a hint, never forward to AI.
	if msg.Attachment == nil && isUnknownCommand(msg.Text) {
		if isGroupChat(msg.Chat.Type) && !shouldAnnounceUnknown(msg.Text, a.botUsernameForChat()) {
			return nil
		}
		go func() {
			if err := a.safeReplyHTML(ctx, msg, a.msg().UnknownCommand(commandName(msg.Text)), true); err != nil {
				log.Printf("[app] unknown command reply user %d: %v", userID, err)
			}
		}()
		return nil
	}

	// Pending settings input (private chat text only).
	if !isGroupChat(msg.Chat.Type) && !isCommand(msg.Text) && msg.Attachment == nil {
		handled, err := a.maybeHandlePendingSetting(ctx, msg)
		if err != nil {
			return err
		}
		if handled {
			return nil
		}
	}

	// Setup session: any non-command message is an answer, never a new task.
	if !isGroupChat(msg.Chat.Type) && !isCommand(msg.Text) && profpkg.Active(userID) {
		go func() {
			if err := a.runProfileInitTurn(ctx, msg); err != nil {
				log.Printf("[app] init turn user %d: %v", userID, err)
			}
		}()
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

func commandTarget(s string) string {
	t := strings.TrimSpace(s)
	if len(t) < 2 || t[0] != '/' {
		return ""
	}
	i := 1
	for i < len(t) && isCommandChar(t[i]) {
		i++
	}
	if i >= len(t) || t[i] != '@' {
		return ""
	}
	i++
	j := i
	for j < len(t) && t[j] != ' ' && t[j] != '\t' && t[j] != '\n' {
		j++
	}
	return t[i:j]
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

var builtinCommands = map[string]struct{}{
	"/help": {}, "/menu": {}, "/clear": {}, "/token": {}, "/stop": {}, "/compact": {},
	"/sched": {}, "/skills": {}, "/model": {}, "/goal": {}, "/settings": {},
	"/start": {}, "/cancel": {}, "/update": {}, "/init": {}, "/mcp": {},
}

func isCommand(s string) bool {
	_, ok := builtinCommands[commandName(s)]
	return ok
}

// isUnknownCommand reports slash-prefixed command-like text that is not a known
// bot command and not /ai. Path-like text such as /home/user/file is ignored so
// it can still be sent to the AI as a normal message.
func isUnknownCommand(s string) bool {
	name := commandName(s)
	if name == "" || name == "/ai" {
		return false
	}
	if _, ok := builtinCommands[name]; ok {
		return false
	}
	t := strings.TrimSpace(s)
	// Path-like: the token continues with '/' (e.g. /home/user/file.txt).
	if len(t) > len(name) && t[len(name)] == '/' {
		return false
	}
	return true
}

func shouldAnnounceUnknown(text, botUsername string) bool {
	target := strings.TrimPrefix(strings.TrimSpace(commandTarget(text)), "@")
	if target == "" {
		return true
	}
	botUsername = strings.TrimPrefix(strings.TrimSpace(botUsername), "@")
	if botUsername == "" {
		return false
	}
	return strings.EqualFold(target, botUsername)
}

func (a *App) handleCommand(ctx context.Context, msg *telegram.Message) error {
	m := a.msg()
	switch commandName(msg.Text) {
	case "/stop":
		stopped := a.stopUser(msg.From.ID)
		wasInit := profpkg.Active(msg.From.ID)
		if wasInit {
			_ = profpkg.Clear(msg.From.ID)
		}
		if stopped {
			return a.safeReplyScreen(ctx, msg, m.StopStopped, a.homeOnlyMarkup())
		}
		if wasInit {
			return a.safeReplyScreen(ctx, msg, m.InitStopped, a.homeOnlyMarkup())
		}
		return a.safeReplyScreen(ctx, msg, m.StopNone, a.homeOnlyMarkup())
	case "/token":
		text, markup := a.renderTokenScreen(msg.From.ID)
		return a.safeReplyScreen(ctx, msg, text, markup)
	case "/compact":
		return a.handleCompactCommand(ctx, msg)
	case "/help", "/menu":
		text, markup := a.renderHome(msg.From.ID, msg.Chat.ID)
		return a.safeReplyScreen(ctx, msg, text, markup)
	case "/start":
		text, markup := a.renderHome(msg.From.ID, msg.Chat.ID)
		return a.safeReplyScreen(ctx, msg, text, markup)
	case "/init":
		if isGroupChat(msg.Chat.Type) {
			return a.safeReplyScreen(ctx, msg, a.msg().MenuPrivateOnly, nil)
		}
		return a.startProfileInit(ctx, msg)
	case "/settings":
		return a.handleSettingsCommand(ctx, msg)
	case "/update":
		if !a.isUpdateAllowed(msg.Chat.Type, msg.From.ID) {
			return a.safeReplyScreen(ctx, msg, a.msg().MenuPrivateOnly, nil)
		}
		text, markup := a.renderUpdateScreen()
		return a.safeReplyScreen(ctx, msg, text, markup)
	case "/cancel":
		hadPending := a.clearPending(msg.From.ID)
		wasInit := profpkg.Active(msg.From.ID)
		if wasInit {
			_ = profpkg.Clear(msg.From.ID)
		}
		if hadPending || wasInit {
			if wasInit && !hadPending {
				return a.safeReplyHTML(ctx, msg, m.InitStopped, true)
			}
			return a.safeReplyHTML(ctx, msg, m.SettingsCancelled, true)
		}
		return a.safeReplyHTML(ctx, msg, m.StopNone, true)
	case "/sched":
		if strings.TrimSpace(commandArg(msg.Text)) == "" {
			text, markup := a.renderSchedScreen(msg.Chat.ID)
			return a.safeReplyScreen(ctx, msg, text, markup)
		}
		return a.handleSchedCommand(ctx, msg)
	case "/mcp":
		return a.handleMCPCommand(ctx, msg)
	case "/skills":
		text, markup := a.renderSkillsScreen()
		return a.safeReplyScreen(ctx, msg, text, markup)
	case "/model":
		if strings.TrimSpace(commandArg(msg.Text)) == "" || strings.EqualFold(strings.TrimSpace(commandArg(msg.Text)), "list") {
			// Keep /model list as screen
			if strings.EqualFold(strings.TrimSpace(commandArg(msg.Text)), "list") || strings.TrimSpace(commandArg(msg.Text)) == "" {
				text, markup := a.renderModelScreen(msg.From.ID)
				return a.safeReplyScreen(ctx, msg, text, markup)
			}
		}
		return a.handleModelCommand(ctx, msg)
	case "/goal":
		if strings.TrimSpace(commandArg(msg.Text)) == "" {
			text, markup := a.renderGoalScreen(msg.From.ID)
			return a.safeReplyScreen(ctx, msg, text, markup)
		}
		return a.handleGoalCommand(ctx, msg)
	default: // /clear
		text, markup := a.renderClearConfirm()
		return a.safeReplyScreen(ctx, msg, text, markup)
	}
}

// tokenInfo reports history usage vs the compaction limit and the effective
// compaction policy.
func tokenInfo(m i18n.Messages, used, limit, window int, assumed bool, compactAt, keep, keepBudget int) string {
	if limit <= 0 {
		limit = config.DefaultAssumedContextWindow * config.DefaultCompactAtPercent / 100
	}
	if used < 0 {
		used = 0
	}
	pct := float64(used) / float64(limit) * 100
	left := limit - used
	if left < 0 {
		left = 0
	}
	return strings.Join([]string{
		m.TokenTitle,
		m.TokenUsage(fmtInt(used), fmtInt(limit), fmtPct(pct), fmtInt(left)),
		m.TokenWindow(fmtInt(window), assumed),
		m.TokenPolicy(fmtInt(limit), strconv.Itoa(compactAt), fmtInt(keepBudget), strconv.Itoa(keep)),
		m.TokenRemaining(fmtInt(left)),
	}, "\n")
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
	mcpCatalog := ""
	if a.agent != nil {
		toolProto = a.agent.ToolProtocolPrompt(opts)
		mcpCatalog = a.agent.MCPPromptCatalog()
	}
	req := prompt.Request{
		Workspace:    workspace,
		Memory:       mem,
		ToolProtocol: toolProto,
		MCP:          mcpCatalog,
		Policy:       a.cfg.SkillsPolicy(),
		Timezone:     a.cfg.EffectiveTimezone(),
	}
	if chatID != 0 {
		// Match the runtime session lines the agent injects so the count
		// tracks the real request (sender line remains uncounted; it is a
		// handful of tokens and not known at this layer).
		req.Channel = "telegram"
		req.ChatID = strconv.FormatInt(chatID, 10)
	}
	s, err := prompt.Build(req)
	if err != nil {
		return ""
	}
	return s
}

// requestTokens estimates the complete next-request context for a chat:
// rendered system prompt (template, workspace bootstrap, skill catalog,
// MEMORY.md, MCP catalog, runtime header) + native tool definitions +
// stored history (checkpoints, goals, tool calls/results, reasoning) +
// the incoming user input. This is the number compaction triggers and
// /token compare against the effective budget.
func (a *App) requestTokens(chatID int64, stored []*messages.Message, input string) int {
	toolDefs := ""
	if a.agent != nil {
		opts := &ai.ProcessOptions{ChatID: chatID}
		if chatID != 0 {
			opts.Model = loadModelName(chatID)
		}
		toolDefs = a.agent.ToolDefinitionsJSON(opts)
	}
	return history.TokenCountFullWithTools(a.renderedSystemFor(chatID), stored, input, toolDefs)
}

// compactNeeded reports whether stored history hits the summarize trigger.
// Single token-count check shared by maybeCompact and the feedback variant.
func (a *App) compactNeeded(stored []*messages.Message) bool {
	return a.compactNeededFor(0, stored, "")
}

// compactNeededFor is the per-chat variant: the token count includes that
// chat's runtime-active skills and the incoming message so compaction
// triggers on the real request size.
func (a *App) compactNeededFor(chatID int64, stored []*messages.Message, input string) bool {
	limit := 0
	if a.cfg != nil {
		limit = a.cfg.EffectiveHistoryTokenBudgetFor(loadModelName(chatID))
	}
	if limit <= 0 || a.mem == nil || len(stored) == 0 {
		return false
	}
	return a.requestTokens(chatID, stored, input) >= limit
}

// runCompact summarizes history into memory/context, keeps a recent token tail,
// prepends a checkpoint user message, and pins the goal. On failure history is
// kept as-is for retry. Only an explicit /goal goal is pinned; when none is
// active the incoming prompt travels as a normal user message and the
// summarizer derives ## Objective from the previous summary + conversation
// (keeping or superseding the old objective in summary text only).
func (a *App) runCompact(ctx context.Context, userID int64, stored []*messages.Message, goal, userMessage string) []*messages.Message {
	return a.runCompactBudget(ctx, userID, stored, goal, userMessage, 0)
}

// runCompactBudget is runCompact with a target token size for the returned
// history (0 = default tail). Mid-run compaction lowers the target across
// retries instead of failing when the newest turn is large.
func (a *App) runCompactBudget(ctx context.Context, userID int64, stored []*messages.Message, goal, userMessage string, budget int) []*messages.Message {
	if a.mem == nil {
		return stored
	}
	prevSummary := memory.CheckpointSummary(stored)
	if prevSummary == "" && a.cfg != nil {
		prevSummary = memory.LatestSummaryForUser(a.cfg.Workspace, userID)
	}
	// Only an explicit /goal goal is pinned for the summary. Without one,
	// no goal is invented from the incoming prompt: the summarizer reads
	// the prompt as the latest user message and decides keep-vs-supersede
	// against the previous summary's ## Objective.
	summaryGoal := strings.TrimSpace(goal)
	transcript := memory.BuildTranscript(memory.TranscriptInput{
		Goal:        summaryGoal,
		PrevSummary: prevSummary,
		History:     stored,
		UserMessage: strings.TrimSpace(userMessage),
	})
	rel, summary, err := a.compactSummarize(ctx, userID, transcript, stored, loadModelName(userID))
	if err != nil {
		log.Printf("[memory] compact failed: %v", err)
		return stored
	}
	if strings.TrimSpace(summary) == "" {
		return stored
	}
	kept := a.keepAfterCompact(stored, summary, goal, budget, loadModelName(userID))
	if err := a.hist.Set(userID, kept); err != nil {
		log.Printf("[memory] save note failed: %v", err)
	}
	log.Printf("[memory] compacted -> %s for user %d tokens=%d budget=%d", rel, userID, history.TokenCount(kept), budget)
	return kept
}

// keepAfterCompact builds checkpoint + goal + recent tail and fits the result
// into budget when one is given. The tail is reduced first; oversized message
// payloads are truncated as a last resort so a single huge turn cannot defeat
// compaction.
func (a *App) keepAfterCompact(msgs []*messages.Message, summary, goal string, budget int, model string) []*messages.Message {
	base := memory.WithoutCheckpoint(msgs)
	tail := a.tailBudgetFor(model)
	if budget > 0 {
		reserve := history.TokenCount([]*messages.Message{memory.CheckpointMessage(summary)}) + 64
		room := budget - reserve
		if room < 512 {
			room = 512
		}
		if room < tail {
			tail = room
		}
	}
	kept := history.KeepRecentTail(base, tail)
	kept = memory.PrependCheckpoint(kept, summary)
	kept = ensureGoalKept(kept, goal)
	if budget > 0 {
		kept = history.FitMessagesToBudget(kept, budget)
	}
	return kept
}

func (a *App) tailBudgetFor(model string) int {
	if a.cfg != nil {
		return a.cfg.EffectiveRecentTailBudgetFor(model)
	}
	return history.DefaultTailTokenBudget
}

// compactInputBudget is the largest summarizer request the configured window
// can take, leaving room for the reply (opencode's summaryRoom semantics,
// implemented by EffectiveSummaryInputBudgetFor).
func (a *App) compactInputBudget(model string) int {
	if a.cfg == nil {
		return 0
	}
	return a.cfg.EffectiveSummaryInputBudgetFor(model)
}

// compactionModelFor resolves the summarizer model for a user: summaries are
// generated by the main chat model for that user (the selected model or the
// default), OpenCode-style, rather than a separate auxiliary model. Passed
// per-call so concurrent users never share a mutated global model.
// compaction.model is legacy/ignored here; it is only a last-resort fallback
// when no main agent model or memory model is available.
func (a *App) compactionModelFor(userID int64) llms.Model {
	if a == nil {
		return nil
	}
	if a.agent != nil {
		if m := a.agent.ModelFor(&ai.ProcessOptions{Model: loadModelName(userID)}); m != nil {
			return m
		}
	}
	if a.mem != nil && a.mem.Model != nil {
		return a.mem.Model
	}
	if a.cfg != nil && a.agent != nil && a.agent.Models != nil {
		if name := strings.TrimSpace(a.cfg.CompactionSettings().Model); name != "" {
			if m, _, _ := a.agent.Models.Resolve(name); m != nil {
				return m
			}
		}
	}
	return nil
}

// heldSummary is a background-precomputed summary of snapshot (the
// checkpoint-free history at precompute time), held in memory until the
// automatic trigger swaps it in.
type heldSummary struct {
	summary  string
	snapshot []*messages.Message
}

// compactSummarize summarizes transcript for userID, swapping in a held
// background summary when one is still valid for stored.
func (a *App) compactSummarize(ctx context.Context, userID int64, transcript, stored []*messages.Message, modelName string) (string, string, error) {
	if held := a.takeHeldSummary(userID, stored, modelName); held != "" {
		rel, err := a.mem.SaveSummaryForUser(held, len(memory.WithoutCheckpoint(stored)), userID)
		if err == nil {
			log.Printf("[memory] using background-precomputed summary for user %d", userID)
			return rel, held, nil
		}
		log.Printf("[memory] saving held summary failed, summarizing fresh: %v", err)
	}
	return a.mem.CompactWithSummaryBudgetForUserModel(ctx, transcript, a.compactInputBudget(modelName), userID, a.compactionModelFor(userID))
}

// heldSummaryValid reports whether stored still extends the snapshot held
// was written from and the tail grown since is within 40% of the trigger
// ceiling (OpenCode's PRECOMPUTED_TAIL_SHARE).
func (a *App) heldSummaryValid(held *heldSummary, stored []*messages.Message, modelName string) bool {
	if held == nil {
		return false
	}
	base := memory.WithoutCheckpoint(stored)
	if len(base) < len(held.snapshot) {
		return false
	}
	for i, snap := range held.snapshot {
		if !sameCompactMessage(base[i], snap) {
			return false
		}
	}
	if a.cfg != nil {
		if ceiling := a.cfg.EffectiveHistoryTokenBudgetFor(modelName); ceiling > 0 {
			if tail := history.TokenCount(base[len(held.snapshot):]); tail > ceiling*2/5 {
				return false
			}
		}
	}
	return true
}

// validHeldSummary reports whether a held background summary for userID can
// still be swapped in for stored, without consuming it.
func (a *App) validHeldSummary(userID int64, stored []*messages.Message, modelName string) bool {
	a.compactHeldMu.Lock()
	held := a.compactHeld[userID]
	a.compactHeldMu.Unlock()
	return a.heldSummaryValid(held, stored, modelName)
}

// discardHeldSummary drops any held background summary for userID so a fresh
// async compaction can start (used when the held one no longer validates).
func (a *App) discardHeldSummary(userID int64) {
	a.compactHeldMu.Lock()
	delete(a.compactHeld, userID)
	a.compactHeldMu.Unlock()
}

// takeHeldSummary consumes the held background summary for userID when it is
// still valid for stored (see heldSummaryValid).
func (a *App) takeHeldSummary(userID int64, stored []*messages.Message, modelName string) string {
	a.compactHeldMu.Lock()
	held := a.compactHeld[userID]
	delete(a.compactHeld, userID)
	a.compactHeldMu.Unlock()
	if !a.heldSummaryValid(held, stored, modelName) {
		return ""
	}
	return held.summary
}

func sameCompactMessage(a, b *messages.Message) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Role != b.Role || a.Text() != b.Text() {
		return false
	}
	pa, pb := messages.ContentParts(a), messages.ContentParts(b)
	if len(pa) != len(pb) {
		return false
	}
	for i := range pa {
		if pa[i].Type() != pb[i].Type() || pa[i].Text() != pb[i].Text() ||
			pa[i].ToolCallText() != pb[i].ToolCallText() || pa[i].ResultText() != pb[i].ResultText() {
			return false
		}
	}
	return true
}

// backgroundCompactLead is how far before the trigger ceiling a background
// summary starts being written (OpenCode PRECOMPUTE_LEAD).
const backgroundCompactLead = 60000

// maybeStartBackgroundCompact kicks off a held summary when usage is within
// the lead distance below the trigger. It is a no-op at/above the trigger
// (pre-turn compaction defers async there, see preTurnCompact) and when one
// is already held or in flight for the user.
func (a *App) maybeStartBackgroundCompact(userID int64, stored []*messages.Message, goal, userMessage string) {
	if a == nil || a.mem == nil || a.cfg == nil || len(stored) == 0 {
		return
	}
	cs := a.cfg.CompactionSettings()
	if !cs.Auto || !cs.Background {
		return
	}
	limit := a.cfg.EffectiveHistoryTokenBudgetFor(loadModelName(userID))
	if limit <= 0 {
		return
	}
	used := a.requestTokens(userID, stored, userMessage)
	if used >= limit {
		return
	}
	lead := backgroundCompactLead
	if lead > limit/2 {
		lead = limit / 2
	}
	if used < limit-lead {
		return
	}
	a.startAsyncCompact(userID, stored, goal, userMessage)
}

// startAsyncCompact launches the background held-summary goroutine for
// userID unless one is already held or in flight, and reports whether async
// compaction is handling this trigger. It returns false only when async is
// unavailable (no manager/config, or compaction.background disabled) so
// callers fall back to a synchronous compact. The goroutine summarizes a
// snapshot of the checkpoint-free history (with the summarizer's own
// retries); the held summary is swapped in at the next compact trigger.
func (a *App) startAsyncCompact(userID int64, stored []*messages.Message, goal, userMessage string) bool {
	if a == nil || a.mem == nil || a.cfg == nil || len(stored) == 0 {
		return false
	}
	if !a.cfg.CompactionSettings().Background {
		return false
	}
	a.compactHeldMu.Lock()
	if a.compactHeld == nil {
		a.compactHeld = map[int64]*heldSummary{}
	}
	if a.compactInflight == nil {
		a.compactInflight = map[int64]bool{}
	}
	if a.compactHeld[userID] != nil || a.compactInflight[userID] {
		a.compactHeldMu.Unlock()
		return true
	}
	a.compactInflight[userID] = true
	a.compactHeldMu.Unlock()

	snapshot := append([]*messages.Message(nil), memory.WithoutCheckpoint(stored)...)
	modelName := loadModelName(userID)
	summaryGoal := strings.TrimSpace(goal)
	prevSummary := memory.CheckpointSummary(stored)
	if prevSummary == "" {
		prevSummary = memory.LatestSummaryForUser(a.cfg.Workspace, userID)
	}
	transcript := memory.BuildTranscript(memory.TranscriptInput{
		Goal:        summaryGoal,
		PrevSummary: prevSummary,
		History:     stored,
		UserMessage: strings.TrimSpace(userMessage),
	})
	go func() {
		defer func() {
			a.compactHeldMu.Lock()
			delete(a.compactInflight, userID)
			a.compactHeldMu.Unlock()
		}()
		summary, err := a.mem.SummarizeOnlyForUserModel(context.Background(), transcript, a.compactInputBudget(modelName), userID, a.compactionModelFor(userID))
		if err != nil || strings.TrimSpace(summary) == "" {
			if err != nil {
				log.Printf("[memory] background summary failed for user %d: %v", userID, err)
			}
			return
		}
		a.compactHeldMu.Lock()
		a.compactHeld[userID] = &heldSummary{summary: summary, snapshot: snapshot}
		a.compactHeldMu.Unlock()
		log.Printf("[memory] background summary ready for user %d (%d snapshot msgs)", userID, len(snapshot))
	}()
	return true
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

// maybeStartFileCompaction kicks background AI rewrites of oversized
// injected workspace files (AGENTS.md/SOUL.md/USER.md/memory/MEMORY.md are
// injected into every system prompt). Detection is stat-cached and de-duped
// inside the memory manager, so this is cheap to call on every message.
func (a *App) maybeStartFileCompaction(userID int64) {
	if a == nil || a.mem == nil {
		return
	}
	a.mem.MaybeStartFileCompactionAsync(config.DefaultWorkspaceFileTriggerTokens, config.DefaultWorkspaceFileTargetTokens, a.compactionModelFor(userID))
}

// preTurnCompact is the shared pre-turn compaction step. A ready held
// summary swaps in synchronously (file save only, no API call); otherwise
// compaction defers to the async held-summary goroutine and the current
// prompt proceeds with the uncompacted history — the trigger budget leaves
// buffer room in the window, and a real overflow mid-run still compacts
// synchronously (see wireMidRunCompact). A synchronous compact runs only as
// the fallback when async is unavailable (compaction.background disabled or
// no manager). onSync, when set, brackets a synchronous compact so callers
// can show status feedback. On summarize failure the synchronous path keeps
// history as-is; the async path simply yields no held summary and the next
// trigger starts it again. userMessage reaches the summarizer transcript as
// the latest user message (never promoted to a goal).
func (a *App) preTurnCompact(ctx context.Context, userID int64, stored []*messages.Message, goal, userMessage string, onSync func(bool)) []*messages.Message {
	a.maybeStartBackgroundCompact(userID, stored, goal, userMessage)
	a.maybeStartFileCompaction(userID)
	if !a.compactNeededFor(userID, stored, userMessage) {
		return stored
	}
	syncCompact := func() []*messages.Message {
		if onSync != nil {
			onSync(true)
		}
		kept := a.runCompact(ctx, userID, stored, goal, userMessage)
		if onSync != nil {
			onSync(false)
		}
		return kept
	}
	if a.validHeldSummary(userID, stored, loadModelName(userID)) {
		return syncCompact()
	}
	a.discardHeldSummary(userID)
	if a.startAsyncCompact(userID, stored, goal, userMessage) {
		log.Printf("[memory] compaction deferred async for user %d (summary in flight)", userID)
		return stored
	}
	return syncCompact()
}

// maybeCompact checks the token trigger BEFORE the new prompt (see
// preTurnCompact for the async deferral): a hit swaps in a held summary
// synchronously or defers compaction to the background, keeping a recent
// token tail for the swapped-in checkpoint.
func (a *App) maybeCompact(ctx context.Context, userID int64, stored []*messages.Message, userMessage string) []*messages.Message {
	return a.preTurnCompact(ctx, userID, stored, activeGoalObjective(userID), userMessage, nil)
}

// maybeCompactWithFeedback is preTurnCompact with Telegram status updates on
// the shared thinking message around any synchronous compact: it shows a
// compacting status while the summarize model call runs, then restores the
// thinking status when compaction finishes (success or failure) so the agent
// run continues from the loading state. An async-deferred compaction leaves
// the thinking status untouched, as does no compaction trigger.
func (a *App) maybeCompactWithFeedback(ctx context.Context, userID int64, stored []*messages.Message, chatID, thinkingID int64, goal, userMessage string) []*messages.Message {
	return a.preTurnCompact(ctx, userID, stored, goal, userMessage, func(start bool) {
		if start {
			a.editThinking(ctx, chatID, thinkingID, a.msg().Compacting)
		} else {
			a.editThinking(ctx, chatID, thinkingID, a.msg().Thinking)
		}
	})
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
	return a.processMessageWith(ctx, msg, userMessage, false)
}

func (a *App) processMessageWith(ctx context.Context, msg *telegram.Message, userMessage string, initProfile bool) error {
	userID := msg.From.ID
	if !a.modelReady() {
		return a.safeReplyHTML(ctx, msg, a.msg().ModelNotReady, true)
	}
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

	opts := &ai.ProcessOptions{ChatID: userID, DeliveryChatID: msg.Chat.ID, Channel: "telegram", Model: loadModelName(userID), Confirm: a.makeMCPConfirm(msg.Chat.ID)}
	if msg.From != nil {
		opts.User = &ai.TelegramUser{
			ID: msg.From.ID, Username: msg.From.Username,
			FirstName: msg.From.FirstName, LastName: msg.From.LastName,
		}
	}
	if a.cfg != nil && a.cfg.ShowToolsPreview() {
		opts.OnTool = a.previewHook(ctx, msg.Chat.ID, thID)
	}
	opts.OnCompacting = func(start bool) {
		if start {
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Compacting)
		} else {
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Thinking)
		}
	}

	currentObjective := ""
	if !initProfile {
		currentObjective = activeGoalObjective(userID)
		opts.TaskGoal = currentObjective
	}
	// Mid-run compaction only summarizes; it never creates or changes a
	// goal. opts.TaskGoal stays the explicit /goal objective (or empty),
	// and the compactor's goalFn re-reads that same explicit goal.
	a.wireMidRunCompact(opts, userID, func() string {
		if initProfile {
			return ""
		}
		return activeGoalObjective(userID)
	})

	stored = a.maybeCompactWithFeedback(ctx, userID, stored, msg.Chat.ID, thID, currentObjective, userMessage)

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

		if initProfile {
			opts.TaskGoal = ""
			currentObjective = ""
		} else {
			gState := loadGoalState(userID)
			if gState != nil && gState.Status == goalpkg.StatusActive {
				opts.TaskGoal = strings.TrimSpace(gState.Objective)
				currentObjective = opts.TaskGoal
			} else {
				opts.TaskGoal = ""
				currentObjective = ""
			}
		}

		opts.InitProfile = initProfile && round == 0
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

		if initProfile {
			break
		}

		// Judge only for active goals with automation enabled.
		gc := a.goalCfg()
		gState := loadGoalState(userID)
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
	withBudget := a.makeCompactFuncBudget(userID, goalFn)
	return func(ctx context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		return withBudget(ctx, msgs, 0)
	}
}

// makeCompactFuncBudget returns a compactor that aims the compacted history at
// budget tokens (0 = default tail). The agent uses it to shrink across retries.
func (a *App) makeCompactFuncBudget(userID int64, goalFn func() string) func(context.Context, []*messages.Message, int) ([]*messages.Message, error) {
	return func(ctx context.Context, msgs []*messages.Message, budget int) ([]*messages.Message, error) {
		if a.mem == nil {
			return msgs, nil
		}
		model := loadModelName(userID)
		_, summary, err := a.mem.CompactWithSummaryBudgetForUserModel(ctx, msgs, a.compactInputBudget(model), userID, a.compactionModelFor(userID))
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(summary) == "" {
			return msgs, nil
		}
		kept := a.keepAfterCompact(msgs, summary, goalFn(), budget, model)
		_ = a.hist.Set(userID, kept)
		return kept, nil
	}
}

// wireMidRunCompact installs both compact callbacks. CompactWithBudget lets the
// agent lower the target across retries; Compact stays for older callers/tests.
func (a *App) wireMidRunCompact(opts *ai.ProcessOptions, userID int64, goalFn func() string) {
	withBudget := a.makeCompactFuncBudget(userID, goalFn)
	opts.Compact = func(ctx context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		return withBudget(ctx, msgs, 0)
	}
	opts.CompactWithBudget = withBudget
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
	case "read_file", "read_image", "write_file", "list_dir", "edit_file", "append_file", "telegram_sendfile":
		return previewStr(args["path"])
	case "grep":
		return previewStr(args["pattern"])
	case "run_shell_command":
		return previewStr(args["command"])
	case "web_search":
		return previewStr(args["query"])
	case "web_fetch":
		return previewStr(args["url"])
	case "mcp_manage":
		return previewStr(args["action"]) + " " + previewStr(args["name"])
	default:
		if strings.HasPrefix(name, "mcp__") {
			// show a compact arg hint
			if q := previewStr(args["query"]); q != "" {
				return q
			}
			if p := previewStr(args["path"]); p != "" {
				return p
			}
			if u := previewStr(args["url"]); u != "" {
				return u
			}
		}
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
	if a == nil || a.tg == nil || msg == nil || msg.Chat == nil {
		return nil
	}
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

func (a *App) safeReplyHTML(ctx context.Context, msg *telegram.Message, text string, replyTo bool) error {
	if a == nil || a.tg == nil || msg == nil || msg.Chat == nil {
		return nil
	}
	opts := map[string]any{}
	if replyTo && msg.MessageID > 0 {
		opts["reply_to_message_id"] = msg.MessageID
	}
	o := map[string]any{}
	for k, v := range opts {
		o[k] = v
	}
	o["parse_mode"] = "HTML"
	_, err := a.tg.SendMessage(ctx, msg.Chat.ID, text, o)
	if err == nil {
		return nil
	}
	// Fallback to plain text if HTML parse fails.
	o2 := map[string]any{}
	for k, v := range opts {
		o2[k] = v
	}
	_, err2 := a.tg.SendMessage(ctx, msg.Chat.ID, stripHTMLTags(text), o2)
	if err2 != nil {
		return err
	}
	return nil
}

func stripHTMLTags(s string) string {
	r := strings.NewReplacer(
		"<b>", "", "</b>", "",
		"<i>", "", "</i>", "",
		"<code>", "", "</code>", "",
		"<pre>", "", "</pre>", "",
		"&lt;", "<", "&gt;", ">", "&amp;", "&",
	)
	return r.Replace(s)
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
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

// unquoteGoalObjective strips one pair of matching surrounding quotes, so
// /goal "Ship it" and /goal Ship it set the same objective (OpenCode parity).
func unquoteGoalObjective(s string) string {
	t := strings.TrimSpace(s)
	r := []rune(t)
	if len(r) < 2 {
		return t
	}
	pairs := map[rune]rune{'"': '"', '\'': '\'', '“': '”', '‘': '’'}
	if pairs[r[0]] == r[len(r)-1] {
		return strings.TrimSpace(string(r[1 : len(r)-1]))
	}
	return t
}

// handleGoalCommand implements /goal: show, set, or clear the pinned task goal.
func (a *App) handleGoalCommand(ctx context.Context, msg *telegram.Message) error {
	m := a.msg()
	arg := unquoteGoalObjective(commandArg(msg.Text))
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

	if len([]rune(arg)) > goalpkg.MaxObjectiveChars {
		return a.safeReplyHTML(ctx, msg, m.GoalObjectiveTooLong(goalpkg.MaxObjectiveChars), true)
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

// handleCompactCommand implements /compact: manual compaction on demand,
// even below the automatic threshold (and when auto-compaction is off).
// Runs async under the busy-session guard so the poll loop is not blocked.
func (a *App) handleCompactCommand(ctx context.Context, msg *telegram.Message) error {
	m := a.msg()
	userID := msg.From.ID
	stored := a.hist.Get(userID)
	if len(stored) == 0 {
		return a.safeReplyHTML(ctx, msg, m.CompactNone, true)
	}
	if !a.modelReady() {
		return a.safeReplyHTML(ctx, msg, a.msg().ModelNotReady, true)
	}
	rctx, cancel := context.WithCancel(ctx)
	sess := &busySession{cancel: cancel}
	if !a.tryAcquire(userID, sess) {
		cancel()
		return a.safeReplyHTML(ctx, msg, m.Queued, true)
	}
	beforeSummary := memory.CheckpointSummary(stored)
	beforeTokens := history.TokenCount(stored)
	go func() {
		defer cancel()
		defer a.releaseCancel(userID, sess)
		thID, _ := a.sendThinking(rctx, msg)
		kept := a.runCompact(rctx, userID, stored, activeGoalObjective(userID), "")
		if a.tg != nil && thID != 0 {
			_ = a.tg.DeleteMessage(context.Background(), msg.Chat.ID, thID)
		}
		afterTokens := history.TokenCount(kept)
		ok := memory.CheckpointSummary(kept) != "" &&
			(memory.CheckpointSummary(kept) != beforeSummary || afterTokens < beforeTokens)
		if ok {
			_ = a.safeReplyHTML(rctx, msg, m.CompactDone(afterTokens), true)
		} else {
			_ = a.safeReplyHTML(rctx, msg, m.CompactFailed, true)
		}
	}()
	return nil
}

func (a *App) profileProgressForUser(userID int64) (filled, total int) {
	_ = userID
	ws := "."
	if cfg := a.getCfg(); cfg != nil && strings.TrimSpace(cfg.Workspace) != "" {
		ws = cfg.Workspace
	}
	content, err := os.ReadFile(workspace.UserPath(ws))
	if err != nil {
		// No file yet: treat as default template state.
		return workspace.ProfileProgress(workspace.DefaultUserMD)
	}
	return workspace.ProfileProgress(string(content))
}

func profileComplete(filled, total int) bool {
	return total > 0 && filled == total
}

func (a *App) initStopMarkup() *telegram.InlineKeyboard {
	return &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: a.msg().BtnInitStop, Data: initCancel}}}}
}

func (a *App) runProfileInitTurn(ctx context.Context, msg *telegram.Message) error {
	if msg == nil || msg.From == nil || msg.Chat == nil {
		return nil
	}
	userID := msg.From.ID
	if !a.modelReady() {
		return a.safeReplyHTML(ctx, msg, a.msg().ModelNotReady, true)
	}
	filled, total := a.profileProgressForUser(userID)
	if profileComplete(filled, total) {
		_ = profpkg.Clear(userID)
		return a.safeReplyHTML(ctx, msg, a.msg().InitAlreadyComplete, true)
	}
	userMessage := msg.Text
	rctx, cancel := context.WithCancel(ctx)
	sess := &busySession{cancel: cancel}
	if !a.tryAcquire(userID, sess) {
		cancel()
		// Never enqueue during setup: queued replay would run without the setup preamble.
		return a.safeReplyHTML(ctx, msg, a.msg().InitInProgress(filled, total), true)
	}
	go func() {
		defer cancel()
		err := a.processMessageWith(rctx, msg, userMessage, true)
		a.releaseCancel(userID, sess)
		if err != nil {
			log.Printf("[app] init turn user %d: %v", userID, err)
		}
		// Do not flush queued prompts/background notices during setup: they would bypass setup mode.
		filledNow, totalNow := a.profileProgressForUser(userID)
		if profileComplete(filledNow, totalNow) {
			_ = profpkg.Clear(userID)
			text, markup := a.renderHome(userID, msg.Chat.ID)
			notice := a.msg().InitComplete
			if text != "" {
				notice = notice + "\n\n" + text
			}
			_ = a.safeReplyScreen(context.Background(), msg, notice, markup)
		}
	}()
	return nil
}

func (a *App) startProfileInit(ctx context.Context, msg *telegram.Message) error {
	if msg == nil || msg.From == nil || msg.Chat == nil {
		return nil
	}
	if !a.modelReady() {
		return a.safeReplyHTML(ctx, msg, a.msg().ModelNotReady, true)
	}
	userID := msg.From.ID
	filled, total := a.profileProgressForUser(userID)
	if profileComplete(filled, total) {
		_ = profpkg.Clear(userID)
		text, markup := a.renderHome(userID, msg.Chat.ID)
		notice := a.msg().InitAlreadyComplete
		if text != "" {
			notice = notice + "\n\n" + text
		}
		return a.safeReplyScreen(ctx, msg, notice, markup)
	}
	if profpkg.Active(userID) {
		return a.safeReplyScreen(ctx, msg, a.msg().InitInProgress(filled, total), a.initStopMarkup())
	}
	_ = profpkg.Save(userID, &profpkg.State{Active: true})
	if err := a.safeReplyScreen(ctx, msg, a.msg().InitInProgress(filled, total), a.initStopMarkup()); err != nil {
		log.Printf("[app] init intro user %d: %v", userID, err)
	}
	rctx, cancel := context.WithCancel(ctx)
	sess := &busySession{cancel: cancel}
	if !a.tryAcquire(userID, sess) {
		cancel()
		// Never enqueue during setup.
		return a.safeReplyHTML(ctx, msg, a.msg().InitInProgress(filled, total), true)
	}
	go func() {
		defer cancel()
		err := a.processMessageWith(rctx, msg, a.msg().InitUserMessage, true)
		a.releaseCancel(userID, sess)
		if err != nil {
			log.Printf("[app] init user %d: %v", userID, err)
		}
		// Do not flush queued prompts/background notices during setup.
		filledNow, totalNow := a.profileProgressForUser(userID)
		if profileComplete(filledNow, totalNow) {
			_ = profpkg.Clear(userID)
			text, markup := a.renderHome(userID, msg.Chat.ID)
			notice := a.msg().InitComplete
			if text != "" {
				notice = notice + "\n\n" + text
			}
			_ = a.safeReplyScreen(context.Background(), msg, notice, markup)
		}
	}()
	return nil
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
	// Treat kickoff as a user message through the normal path, running the
	// agent directly with the explicit /goal objective; compaction never
	// creates or replaces goals.
	userID := msg.From.ID
	stored := a.hist.Get(userID)
	thID, err := a.sendThinking(ctx, msg)
	if err != nil {
		return err
	}
	opts := &ai.ProcessOptions{ChatID: userID, DeliveryChatID: msg.Chat.ID, Channel: "telegram", Model: loadModelName(userID), TaskGoal: st.Objective, Confirm: a.makeMCPConfirm(msg.Chat.ID)}
	if msg.From != nil {
		opts.User = &ai.TelegramUser{ID: msg.From.ID, Username: msg.From.Username, FirstName: msg.From.FirstName, LastName: msg.From.LastName}
	}
	if a.cfg != nil && a.cfg.ShowToolsPreview() {
		opts.OnTool = a.previewHook(ctx, msg.Chat.ID, thID)
	}
	opts.OnCompacting = func(start bool) {
		if start {
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Compacting)
		} else {
			a.editThinking(ctx, msg.Chat.ID, thID, a.msg().Thinking)
		}
	}
	a.wireMidRunCompact(opts, userID, func() string {
		return activeGoalObjective(userID)
	})
	kickoff := goalpkg.RenderKickoff(st.Objective)
	stored = a.maybeCompactWithFeedback(ctx, userID, stored, msg.Chat.ID, thID, activeGoalObjective(userID), kickoff)

	currentInput := kickoff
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
			cw := "40k"
			if a.cfg != nil {
				w, assumed := a.cfg.EffectiveContextWindowFor(mdl.Name)
				cw = fmt.Sprintf("%d", w)
				if assumed {
					cw += "a"
				}
			}
			fmt.Fprintf(&b, "%s <code>%s</code> [%s] <code>%s</code> ctx=%s tools=%s%s\n", marker, htmlEscape(mdl.Name), htmlEscape(string(mdl.Provider)), htmlEscape(mdl.Model), htmlEscape(cw), htmlEscape(method), def)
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

// handleSkillsCommand implements /skills: list installed skills plus
// installed skills for this chat.
// handleSkillsCommand lists installed skills.
func (a *App) handleSkillsCommand(ctx context.Context, msg *telegram.Message) error {
	mm := a.msg()
	ws := ""
	if a != nil && a.cfg != nil {
		ws = a.cfg.Workspace
	}
	if strings.TrimSpace(ws) == "" {
		return a.safeReplyHTML(ctx, msg, mm.SkillsUnavailable("workspace not configured"), true)
	}
	installed := workspace.ListSkills(ws)
	policy := workspace.SkillsPolicy{}
	if a != nil && a.cfg != nil {
		policy = a.cfg.SkillsPolicy()
	}
	installed = workspace.FilterSkills(installed, policy)
	return a.safeReplyHTML(ctx, msg, FormatSkillsList(mm, installed), true)
}

// FormatSkillsList renders installed skills for /skills output.
func FormatSkillsList(mm i18n.Messages, installed []workspace.SkillInfo) string {
	if len(installed) == 0 {
		return mm.SkillsNone
	}
	lines := make([]string, 0, len(installed))
	for _, s := range installed {
		desc := strings.TrimSpace(s.Description)
		if len(desc) > 100 {
			desc = desc[:100] + "…"
		}
		name := htmlEscape(s.Name)
		if desc != "" {
			lines = append(lines, "• <code>"+name+"</code> — "+htmlEscape(desc))
		} else {
			lines = append(lines, "• <code>"+name+"</code>")
		}
	}
	return mm.SkillsTitle(len(installed)) + "\n" + strings.Join(lines, "\n")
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
