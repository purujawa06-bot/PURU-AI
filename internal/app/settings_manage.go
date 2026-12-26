package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
)

const (
	stModelList       = "st:cat:model:list"
	stModelAdd        = "st:model:add"
	stModelPickPref   = "st:model:pick:"
	stModelDelPref    = "st:model:del:"
	stModelDelOkPref  = "st:model:delok:"
	stModelDefPref    = "st:model:def:"
	stModelCtx        = "st:cat:model:ctx"
	stModelCtxCompact = "st:field:compaction.compact_at"
	stModelCtxKeep    = "st:field:compaction.keep"
	stModelProvPref   = "st:model:prov:"
	stModelToolsPref  = "st:model:tools:"
	stModelFieldPref  = "st:model:field:"
	stDraftProvPref   = "st:draft:prov:"
	stDraftToolsPref  = "st:draft:tools:"
	stDraftSave       = "st:draft:save"
	stDraftCancel     = "st:draft:cancel"
	stCatAgent        = "st:cat:agent"
	stCatGoal         = "st:cat:goal"
	stCatUpdate       = "st:cat:update"
	stCatSearch       = "st:cat:search"
	stCancel          = "st:cancel"
)

func (a *App) renderAfterSetting(p pendingSetting) (string, *telegram.InlineKeyboard) {
	switch p.Kind {
	case pendingModelBaseURL, pendingModelAPIKey, pendingModelDefault, pendingModelTemperature:
		return a.renderModelMenu()
	case pendingAllowedUserAdd:
		return a.renderAccessMenu()
	case pendingTimezone:
		return a.renderGeneralMenu()
	case pendingModelEntryName, pendingModelEntryModel, pendingModelEntryBaseURL, pendingModelEntryAPIKey, pendingModelEntryContext:
		return a.renderModelEntryMenu(p.Index)
	case pendingCompactionCompact, pendingCompactionKeep:
		return a.renderCompactionMenu()
	case pendingAgentMaxIterations, pendingAgentLoopDelay, pendingAgentExecMemory, pendingAgentWorkspace, pendingAgentSkillsAllow:
		return a.renderAgentMenu()
	case pendingGoalMaxRounds, pendingGoalMaxStalls, pendingGoalModel:
		return a.renderGoalSettingsMenu()
	case pendingUpdateInterval, pendingUpdateChannel, pendingUpdateRepo:
		return a.renderUpdateSettingsMenu()
	case pendingSearchAIModel, pendingSearchAIKey, pendingSearchExaKey:
		return a.renderSearchMenu()
	default:
		return a.renderSettingsMenu()
	}
}

func (a *App) renderPendingPrompt(p pendingSetting, alert string) (string, *telegram.InlineKeyboard) {
	var (
		field   string
		current string
		back    string
	)
	cfg := a.getCfg()
	switch p.Kind {
	case pendingModelBaseURL:
		field, current, back = "Base URL", cfg.Model.BaseURL, "st:back:model"
	case pendingModelAPIKey:
		field, current, back = "API Key", maskSecret(cfg.Model.APIKey), "st:back:model"
	case pendingModelDefault:
		field, current, back = "Default model (name=model id)", cfg.Model.Default, "st:back:model"
	case pendingModelTemperature:
		field, current, back = "Temperature (0.7 default, 0 = provider default)", fmt.Sprintf("%v", cfg.Model.EffectiveTemperature()), "st:back:model"
	case pendingAllowedUserAdd:
		field, current, back = a.msg().SettingsAddUserPrompt, "", "st:cat:access"
	case pendingTimezone:
		field, current, back = a.msg().SettingsTimezonePrompt, cfg.EffectiveTimezone(), "st:back:general"
	case pendingModelEntryName:
		field, current, back = "Model alias/name", modelEntryName(cfg, p.Index), stModelPickPref+strconv.Itoa(p.Index)
	case pendingModelEntryModel:
		field, current, back = "Model ID", modelEntryModel(cfg, p.Index), stModelPickPref+strconv.Itoa(p.Index)
	case pendingModelEntryBaseURL:
		field, current, back = "Base URL (empty = inherit)", modelEntryBaseURL(cfg, p.Index), stModelPickPref+strconv.Itoa(p.Index)
	case pendingModelEntryAPIKey:
		field, current, back = "API Key (empty = inherit)", maskSecret(modelEntryAPIKey(cfg, p.Index)), stModelPickPref+strconv.Itoa(p.Index)
	case pendingModelEntryContext:
		field, current, back = fmt.Sprintf("Context window (tokens, 0 = default %d)", config.DefaultAssumedContextWindow), strconv.Itoa(modelEntryContext(cfg, p.Index)), stModelPickPref+strconv.Itoa(p.Index)
	case pendingCompactionCompact:
		cs := cfg.CompactionSettings()
		field, current, back = "Compaction buffer_percent (1-99)", strconv.Itoa(int(cs.BufferPercent+0.5)), stModelCtx
	case pendingCompactionKeep:
		field, current, back = "Compaction keep_tokens", strconv.Itoa(cfg.EffectiveRecentTailBudgetFor("")), stModelCtx
	case pendingAgentMaxIterations:
		field, current, back = "Max iterations", strconv.Itoa(cfg.MaxIterations), stCatAgent
	case pendingAgentLoopDelay:
		field, current, back = "Loop delay seconds (1-60)", strconv.Itoa(cfg.LoopDelaySeconds), stCatAgent
	case pendingAgentExecMemory:
		field, current, back = "Exec memory MB (>=64)", strconv.Itoa(cfg.ExecMemoryMB), stCatAgent
	case pendingAgentWorkspace:
		field, current, back = "Workspace path (existing/new path)", cfg.Workspace, stCatAgent
	case pendingAgentSkillsAllow:
		field, current, back = "Skills allowlist (comma-separated, empty to clear)", strings.Join(cfg.SkillsAllow, ","), stCatAgent
	case pendingGoalMaxRounds:
		field, current, back = "Goal max rounds", strconv.Itoa(cfg.EffectiveGoalConfig().MaxRounds), stCatGoal
	case pendingGoalMaxStalls:
		field, current, back = "Goal max stalls", strconv.Itoa(cfg.EffectiveGoalConfig().MaxStalls), stCatGoal
	case pendingGoalModel:
		field, current, back = "Goal model override (empty/default = use current)", cfg.EffectiveGoalConfig().Model, stCatGoal
	case pendingUpdateInterval:
		field, current, back = "Update check interval hours", strconv.Itoa(cfg.EffectiveUpdateConfig().CheckIntervalHours), stCatUpdate
	case pendingUpdateChannel:
		field, current, back = "Update channel", cfg.EffectiveUpdateConfig().Channel, stCatUpdate
	case pendingUpdateRepo:
		field, current, back = "Update repo (owner/name)", cfg.EffectiveUpdateConfig().Repo, stCatUpdate
	case pendingSearchAIModel:
		field, current, back = "AI Studio web search model", cfg.WebSearch.AIStudio.Model, stCatSearch
	case pendingSearchAIKey:
		field, current, back = "AI Studio web search API key", maskSecret(cfg.WebSearch.AIStudio.APIKey), stCatSearch
	case pendingSearchExaKey:
		field, current, back = "Exa API key", maskSecret(cfg.WebSearch.Exa.APIKey), stCatSearch
	case pendingModelDraftName:
		field, current, back = "New model alias/name", "", stDraftCancel
	case pendingModelDraftModel:
		d, _ := a.getModelDraft(0) // not used; caller sets text directly
		_ = d
		field, current, back = "Model ID (empty = same as alias)", "", stDraftCancel
	case pendingModelDraftBaseURL:
		field, current, back = "Base URL (optional, empty = inherit global)", "", stDraftCancel
	case pendingModelDraftAPIKey:
		field, current, back = "API key (optional, empty = inherit global)", "", stDraftCancel
	case pendingModelDraftContext:
		field, current, back = fmt.Sprintf("Context window tokens (optional, 0/empty = default %d)", config.DefaultAssumedContextWindow), "", stDraftCancel
	default:
		field, current, back = "Value", "", cbSettingsMenu
	}
	text := a.msg().SettingsAsk(field, current)
	if alert != "" {
		text = "⚠️ " + htmlEscape(alert) + "\n\n" + text
	}
	kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: a.msg().SettingsBack, Data: back}, {Text: a.msg().SettingsCancelBtn, Data: stCancel}}}}
	return text, kb
}

func modelEntryName(cfg *config.Config, idx int) string {
	if cfg == nil || idx < 0 || idx >= len(cfg.Model.Models) {
		return ""
	}
	return cfg.Model.Models[idx].Name
}
func modelEntryModel(cfg *config.Config, idx int) string {
	if cfg == nil || idx < 0 || idx >= len(cfg.Model.Models) {
		return ""
	}
	return cfg.Model.Models[idx].Model
}
func modelEntryBaseURL(cfg *config.Config, idx int) string {
	if cfg == nil || idx < 0 || idx >= len(cfg.Model.Models) {
		return ""
	}
	return cfg.Model.Models[idx].BaseURL
}
func modelEntryAPIKey(cfg *config.Config, idx int) string {
	if cfg == nil || idx < 0 || idx >= len(cfg.Model.Models) {
		return ""
	}
	return cfg.Model.Models[idx].APIKey
}
func modelEntryContext(cfg *config.Config, idx int) int {
	if cfg == nil || idx < 0 || idx >= len(cfg.Model.Models) {
		return 0
	}
	return cfg.Model.Models[idx].ContextWindow
}

func (a *App) renderModelListMenu(page int) (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	models := cfg.Model.Models
	if page < 0 {
		page = 0
	}
	const perPage = 8
	start := page * perPage
	if start > len(models) {
		start = 0
		page = 0
	}
	end := start + perPage
	if end > len(models) {
		end = len(models)
	}

	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Model list\n")
	b.WriteString("────────────────\n")
	if len(models) == 0 {
		b.WriteString("(no models configured)\n")
	} else {
		for i := start; i < end; i++ {
			e := models[i]
			name := strings.TrimSpace(e.Name)
			if name == "" {
				name = strings.TrimSpace(e.Model)
			}
			marker := "•"
			if strings.EqualFold(name, strings.TrimSpace(cfg.Model.Default)) || (strings.TrimSpace(cfg.Model.Default) == "" && i == 0) {
				marker = "★"
			}
			cw := "40k assumed"
			if e.ContextWindow > 0 {
				cw = fmt.Sprintf("%d", e.ContextWindow)
			}
			prov := string(e.Provider)
			if prov == "" {
				prov = string(cfg.Model.DefaultProvider()) + " (inherit)"
			}
			fmt.Fprintf(&b, "%s <code>%s</code>\n   id: <code>%s</code> | %s | ctx: <code>%s</code>\n", marker, htmlEscape(name), htmlEscape(strings.TrimSpace(e.Model)), htmlEscape(prov), htmlEscape(cw))
		}
	}
	b.WriteString("\n★ = default")

	rows := [][]telegram.Button{}
	for i := start; i < end; i++ {
		name := strings.TrimSpace(models[i].Name)
		if name == "" {
			name = strings.TrimSpace(models[i].Model)
		}
		label := name
		if len([]rune(label)) > 24 {
			label = string([]rune(label)[:24]) + "…"
		}
		rows = append(rows, []telegram.Button{{Text: "✏️ " + label, Data: stModelPickPref + strconv.Itoa(i)}})
	}
	nav := []telegram.Button{}
	if start > 0 {
		nav = append(nav, telegram.Button{Text: "◀️", Data: stModelList + ":" + strconv.Itoa(page-1)})
	}
	if end < len(models) {
		nav = append(nav, telegram.Button{Text: "▶️", Data: stModelList + ":" + strconv.Itoa(page+1)})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []telegram.Button{{Text: "➕ Add model", Data: stModelAdd}})
	rows = append(rows, []telegram.Button{{Text: m.SettingsBack, Data: cbSettingsCatModel}, {Text: m.BtnHome, Data: navHome}})
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderModelEntryMenu(index int) (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	if index < 0 || index >= len(cfg.Model.Models) {
		return m.SettingsTitle + "\n\nModel not found.", &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.SettingsBack, Data: stModelList}}}}
	}
	e := cfg.Model.Models[index]
	def := strings.TrimSpace(cfg.Model.Default)
	isDef := strings.EqualFold(strings.TrimSpace(e.Name), def) || (def == "" && index == 0)
	provider := string(e.Provider)
	if provider == "" {
		provider = "(inherit " + string(cfg.Model.DefaultProvider()) + ")"
	}
	tools := string(config.NormalizeToolsMethod(string(e.ToolsMethod)))
	if strings.TrimSpace(string(e.ToolsMethod)) == "" {
		tools = "(inherit " + string(config.NormalizeToolsMethod(string(cfg.Model.ToolsMethod))) + ")"
	}
	base := strings.TrimSpace(e.BaseURL)
	if base == "" {
		base = "(inherit)"
	}
	key := maskSecret(e.APIKey)
	if key == "" {
		key = "(inherit)"
	}
	cw := fmt.Sprintf("0 (default %d)", config.DefaultAssumedContextWindow)
	if e.ContextWindow > 0 {
		cw = strconv.Itoa(e.ContextWindow)
	}
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Model detail\n")
	b.WriteString("────────────────\n")
	fmt.Fprintf(&b, "Name: <code>%s</code>\n", htmlEscape(e.Name))
	fmt.Fprintf(&b, "Model ID: <code>%s</code>\n", htmlEscape(e.Model))
	fmt.Fprintf(&b, "Provider: <code>%s</code>\n", htmlEscape(provider))
	fmt.Fprintf(&b, "Base URL: <code>%s</code>\n", htmlEscape(base))
	fmt.Fprintf(&b, "API Key: <code>%s</code>\n", htmlEscape(key))
	fmt.Fprintf(&b, "Tools: <code>%s</code>\n", htmlEscape(tools))
	fmt.Fprintf(&b, "Context window: <code>%s</code>\n", htmlEscape(cw))
	fmt.Fprintf(&b, "Default: <code>%v</code>\n", isDef)

	idx := strconv.Itoa(index)
	rows := [][]telegram.Button{
		{{Text: "Name", Data: stModelFieldPref + "name:" + idx}, {Text: "Model ID", Data: stModelFieldPref + "model:" + idx}},
		{{Text: "Base URL", Data: stModelFieldPref + "base:" + idx}, {Text: "API Key", Data: stModelFieldPref + "key:" + idx}},
		{{Text: "Context", Data: stModelFieldPref + "ctx:" + idx}, {Text: "Set default", Data: stModelDefPref + idx}},
		{{Text: "Provider: inherit", Data: stModelProvPref + "inherit:" + idx}, {Text: "openai", Data: stModelProvPref + "openai:" + idx}, {Text: "genai", Data: stModelProvPref + "genai:" + idx}},
		{{Text: "Tools: inherit", Data: stModelToolsPref + "inherit:" + idx}, {Text: "native", Data: stModelToolsPref + "native:" + idx}, {Text: "puru", Data: stModelToolsPref + "puru:" + idx}, {Text: "morph", Data: stModelToolsPref + "morph:" + idx}},
		{{Text: "🗑 Remove model", Data: stModelDelPref + idx}},
		{{Text: m.SettingsBack, Data: stModelList}, {Text: m.BtnHome, Data: navHome}},
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderCompactionMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	cs := cfg.CompactionSettings()
	window, assumed := cfg.EffectiveContextWindowFor("")
	trigger := cfg.EffectiveHistoryTokenBudgetFor("")
	keepBudget := cfg.EffectiveRecentTailBudgetFor("")
	windowLabel := fmt.Sprintf("%d", window)
	if assumed {
		windowLabel += " (assumed)"
	}
	triggerLabel := fmt.Sprintf("%d tokens", trigger)
	if trigger <= 0 {
		triggerLabel = "— (auto off: window unknown or auto=false)"
	}
	modelLabel := strings.TrimSpace(cs.Model)
	if modelLabel == "" {
		modelLabel = "session model"
	}
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Context & compaction\n")
	b.WriteString("────────────────\n")
	fmt.Fprintf(&b, "Context window: <code>%s</code>\n", htmlEscape(windowLabel))
	fmt.Fprintf(&b, "Buffer: <code>%s%%</code> kept free (compact at %s)\n", strconv.FormatFloat(cs.BufferPercent, 'f', -1, 64), htmlEscape(triggerLabel))
	fmt.Fprintf(&b, "Keep recent: <code>%d tokens</code>\n", keepBudget)
	fmt.Fprintf(&b, "Auto: <code>%v</code> · Background: <code>%v</code> · Summary model: <code>%s</code>\n", cs.Auto, cs.Background, htmlEscape(modelLabel))
	b.WriteString("\nBuffer is the share of the window kept free before automatic compaction (15% = compact at 85% full, at least 16000 tokens free). Keep tokens controls how much recent history stays verbatim beside the summary.")
	rows := [][]telegram.Button{
		{{Text: "Buffer %", Data: stModelCtxCompact}, {Text: "Keep tokens", Data: stModelCtxKeep}},
		{{Text: "Preset buffer 20/15k", Data: "st:ctx:bpreset:20:15000"}, {Text: "Preset buffer 15/15k", Data: "st:ctx:bpreset:15:15000"}, {Text: "Preset buffer 10/24k", Data: "st:ctx:bpreset:10:24000"}},
		{{Text: m.SettingsBack, Data: cbSettingsCatModel}, {Text: m.BtnHome, Data: navHome}},
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderAgentMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Agent/Runtime\n")
	b.WriteString("────────────────\n")
	fmt.Fprintf(&b, "Max iterations: <code>%d</code>\n", cfg.MaxIterations)
	fmt.Fprintf(&b, "Loop delay: <code>%ds</code>\n", cfg.LoopDelaySeconds)
	fmt.Fprintf(&b, "Exec memory: <code>%d MB</code>\n", cfg.ExecMemoryMB)
	fmt.Fprintf(&b, "Workspace: <code>%s</code>\n", htmlEscape(cfg.Workspace))
	fmt.Fprintf(&b, "Restrict workspace: <code>%v</code>\n", cfg.RestrictWorkspace)
	fmt.Fprintf(&b, "Skills mode: <code>%s</code>\n", htmlEscape(cfg.SkillsMode))
	allow := "(none)"
	if len(cfg.SkillsAllow) > 0 {
		allow = strings.Join(cfg.SkillsAllow, ",")
	}
	fmt.Fprintf(&b, "Skills allow: <code>%s</code>\n", htmlEscape(allow))
	b.WriteString("\nWorkspace change updates config only; it does not move existing files/history/skills.")
	rows := [][]telegram.Button{
		{{Text: "Max iterations", Data: "st:field:agent.max_iterations"}, {Text: "Loop delay", Data: "st:field:agent.loop_delay"}},
		{{Text: "Exec memory", Data: "st:field:agent.exec_memory"}, {Text: "Workspace", Data: "st:field:agent.workspace"}},
		{{Text: "Toggle restrict_workspace", Data: "st:tog:restrict_workspace"}},
		{{Text: "Skills: default", Data: "st:field:agent.skills_mode:default"}, {Text: "off", Data: "st:field:agent.skills_mode:off"}, {Text: "custom", Data: "st:field:agent.skills_mode:custom"}},
		{{Text: "Skills allowlist", Data: "st:field:agent.skills_allow"}},
		{{Text: m.SettingsBack, Data: cbSettingsMenu}, {Text: m.BtnHome, Data: navHome}},
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderGoalSettingsMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	g := cfg.EffectiveGoalConfig()
	model := g.Model
	if strings.TrimSpace(model) == "" {
		model = "(default/current model)"
	}
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Goal\n")
	b.WriteString("────────────────\n")
	fmt.Fprintf(&b, "Enabled: <code>%v</code>\n", g.GoalEnabled())
	fmt.Fprintf(&b, "Max rounds: <code>%d</code>\n", g.MaxRounds)
	fmt.Fprintf(&b, "Max stalls: <code>%d</code>\n", g.MaxStalls)
	fmt.Fprintf(&b, "Judge model: <code>%s</code>\n", htmlEscape(model))
	rows := [][]telegram.Button{
		{{Text: "Toggle enabled", Data: "st:tog:goal.enabled"}},
		{{Text: "Max rounds", Data: "st:field:goal.max_rounds"}, {Text: "Max stalls", Data: "st:field:goal.max_stalls"}},
		{{Text: "Judge model", Data: "st:field:goal.model"}},
		{{Text: m.SettingsBack, Data: cbSettingsMenu}, {Text: m.BtnHome, Data: navHome}},
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderUpdateSettingsMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	u := cfg.EffectiveUpdateConfig()
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Update\n")
	b.WriteString("────────────────\n")
	fmt.Fprintf(&b, "Enabled: <code>%v</code>\n", u.UpdateEnabled())
	fmt.Fprintf(&b, "Auto check: <code>%v</code>\n", u.AutoCheckEnabled())
	fmt.Fprintf(&b, "Auto install: <code>%v</code>\n", u.AutoInstall)
	fmt.Fprintf(&b, "Check interval: <code>%dh</code>\n", u.CheckIntervalHours)
	fmt.Fprintf(&b, "Channel: <code>%s</code>\n", htmlEscape(u.Channel))
	fmt.Fprintf(&b, "Repo: <code>%s</code>\n", htmlEscape(u.Repo))
	rows := [][]telegram.Button{
		{{Text: "Toggle enabled", Data: "st:tog:update.enabled"}, {Text: "Toggle auto check", Data: "st:tog:update.auto_check"}},
		{{Text: "Toggle auto install", Data: "st:tog:update.auto_install"}},
		{{Text: "Interval (h)", Data: "st:field:update.interval"}, {Text: "Channel", Data: "st:field:update.channel"}},
		{{Text: "Repo", Data: "st:field:update.repo"}},
		{{Text: m.SettingsBack, Data: cbSettingsMenu}, {Text: m.BtnHome, Data: navHome}},
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderSearchMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	ai := cfg.WebSearch.AIStudio
	exa := cfg.WebSearch.Exa
	aiKey := maskSecret(ai.APIKey)
	if aiKey == "" {
		aiKey = "(empty)"
	}
	exaKey := maskSecret(exa.APIKey)
	if exaKey == "" {
		exaKey = "(empty)"
	}
	aiModel := strings.TrimSpace(ai.Model)
	if aiModel == "" {
		aiModel = "(empty)"
	}
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Web Search\n")
	b.WriteString("────────────────\n")
	fmt.Fprintf(&b, "AI Studio active: <code>%v</code>\n", ai.Active)
	fmt.Fprintf(&b, "AI Studio model: <code>%s</code>\n", htmlEscape(aiModel))
	fmt.Fprintf(&b, "AI Studio key: <code>%s</code>\n", htmlEscape(aiKey))
	fmt.Fprintf(&b, "Exa active: <code>%v</code>\n", exa.Active)
	fmt.Fprintf(&b, "Exa key: <code>%s</code>\n", htmlEscape(exaKey))
	fmt.Fprintf(&b, "web_search tool enabled: <code>%v</code>\n", cfg.WebSearchEnabled())
	rows := [][]telegram.Button{
		{{Text: "Toggle AI Studio", Data: "st:tog:search.aistudio.active"}, {Text: "Toggle Exa", Data: "st:tog:search.exa.active"}},
		{{Text: "AI Studio model", Data: "st:field:search.aistudio.model"}, {Text: "AI Studio key", Data: "st:field:search.aistudio.key"}},
		{{Text: "Exa key", Data: "st:field:search.exa.key"}},
		{{Text: m.SettingsBack, Data: cbSettingsMenu}, {Text: m.BtnHome, Data: navHome}},
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) handleSettingsExtraCallback(ctx context.Context, cb *telegram.CallbackQuery, data string) (handled bool, text string, markup *telegram.InlineKeyboard, alert string) {
	cfg := a.getCfg()
	userID := cb.From.ID
	chatID := cb.Chat.ID
	msgID := cb.MessageID

	switch {
	case strings.HasPrefix(data, stModelPickPref):
		idx, err := strconv.Atoi(strings.TrimPrefix(data, stModelPickPref))
		if err != nil {
			return true, "", nil, "invalid model"
		}
		text, markup = a.renderModelEntryMenu(idx)
		return true, text, markup, ""
	case strings.HasPrefix(data, stModelDefPref):
		idx, err := strconv.Atoi(strings.TrimPrefix(data, stModelDefPref))
		if err != nil || idx < 0 || idx >= len(cfg.Model.Models) {
			return true, "", nil, "invalid model"
		}
		name := cfg.Model.Models[idx].Name
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			if idx < 0 || idx >= len(c.Model.Models) {
				return fmt.Errorf("model not found")
			}
			n := c.Model.Models[idx].Name
			c.Model.Default = n
			return nil
		})
		if alert == "" {
			alert = "Default model: " + name
		}
		text, markup = a.renderModelEntryMenu(idx)
		return true, text, markup, alert
	case strings.HasPrefix(data, stModelDelPref) && !strings.HasPrefix(data, stModelDelOkPref):
		idx, err := strconv.Atoi(strings.TrimPrefix(data, stModelDelPref))
		if err != nil || idx < 0 || idx >= len(cfg.Model.Models) {
			return true, "", nil, "invalid model"
		}
		name := cfg.Model.Models[idx].Name
		text = a.msg().SettingsTitle + " — Remove model\n\n" + "Remove <code>" + htmlEscape(name) + "</code>? This cannot be undone."
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{
			{{Text: "🗑 Remove", Data: stModelDelOkPref + strconv.Itoa(idx)}, {Text: a.msg().BtnCancel, Data: stModelPickPref + strconv.Itoa(idx)}},
		}}
		return true, text, markup, ""
	case strings.HasPrefix(data, stModelDelOkPref):
		idx, err := strconv.Atoi(strings.TrimPrefix(data, stModelDelOkPref))
		if err != nil {
			return true, "", nil, "invalid model"
		}
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			if idx < 0 || idx >= len(c.Model.Models) {
				return fmt.Errorf("model not found")
			}
			if len(c.Model.Models) <= 1 {
				return fmt.Errorf("cannot remove the last model")
			}
			removed := c.Model.Models[idx]
			c.Model.Models = append(c.Model.Models[:idx], c.Model.Models[idx+1:]...)
			if strings.EqualFold(strings.TrimSpace(c.Model.Default), strings.TrimSpace(removed.Name)) || strings.TrimSpace(c.Model.Default) == "" {
				c.Model.Default = c.Model.Models[0].Name
			}
			return nil
		})
		if alert == "" {
			alert = "Model removed"
		}
		text, markup = a.renderModelListMenu(0)
		return true, text, markup, alert

	case strings.HasPrefix(data, stModelFieldPref):
		rest := strings.TrimPrefix(data, stModelFieldPref)
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			return true, "", nil, "invalid field"
		}
		field, idxStr := parts[0], parts[1]
		idx, err := strconv.Atoi(idxStr)
		if err != nil || idx < 0 || idx >= len(cfg.Model.Models) {
			return true, "", nil, "invalid model"
		}
		var kind pendingSettingKind
		var label, current string
		switch field {
		case "name":
			kind, label, current = pendingModelEntryName, "Model alias/name", cfg.Model.Models[idx].Name
		case "model":
			kind, label, current = pendingModelEntryModel, "Model ID", cfg.Model.Models[idx].Model
		case "base":
			kind, label, current = pendingModelEntryBaseURL, "Base URL (empty = inherit)", cfg.Model.Models[idx].BaseURL
		case "key":
			kind, label, current = pendingModelEntryAPIKey, "API Key (empty = inherit)", maskSecret(cfg.Model.Models[idx].APIKey)
		case "ctx":
			kind, label, current = pendingModelEntryContext, fmt.Sprintf("Context window (tokens, 0 = default %d)", config.DefaultAssumedContextWindow), strconv.Itoa(cfg.Model.Models[idx].ContextWindow)
		default:
			return true, "", nil, "unknown field"
		}
		a.setPending(userID, pendingSetting{Kind: kind, ChatID: chatID, MessageID: msgID, Index: idx})
		text, markup = a.renderAskInput(label, current, stModelPickPref+idxStr)
		return true, text, markup, ""

	case strings.HasPrefix(data, stModelProvPref):
		rest := strings.TrimPrefix(data, stModelProvPref) // provider:index
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			return true, "", nil, "invalid"
		}
		prov, idxStr := parts[0], parts[1]
		idx, err := strconv.Atoi(idxStr)
		if err != nil {
			return true, "", nil, "invalid model"
		}
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			if idx < 0 || idx >= len(c.Model.Models) {
				return fmt.Errorf("model not found")
			}
			if prov == "inherit" {
				c.Model.Models[idx].Provider = ""
			} else {
				c.Model.Models[idx].Provider = config.NormalizeModelProvider(prov)
			}
			return nil
		})
		text, markup = a.renderModelEntryMenu(idx)
		return true, text, markup, alert

	case strings.HasPrefix(data, stModelToolsPref):
		rest := strings.TrimPrefix(data, stModelToolsPref)
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			return true, "", nil, "invalid"
		}
		tool, idxStr := parts[0], parts[1]
		idx, err := strconv.Atoi(idxStr)
		if err != nil {
			return true, "", nil, "invalid model"
		}
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			if idx < 0 || idx >= len(c.Model.Models) {
				return fmt.Errorf("model not found")
			}
			if tool == "inherit" {
				c.Model.Models[idx].ToolsMethod = ""
			} else {
				c.Model.Models[idx].ToolsMethod = config.NormalizeToolsMethod(tool)
			}
			return nil
		})
		text, markup = a.renderModelEntryMenu(idx)
		return true, text, markup, alert

	case data == stModelAdd:
		a.clearModelDraft(userID)
		d := &modelDraft{Step: modelDraftStepName}
		a.setModelDraft(userID, d)
		a.setPending(userID, pendingSetting{Kind: pendingModelDraftName, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("New model alias/name", "", stDraftCancel)
		return true, text, markup, ""

	case data == stDraftCancel:
		a.clearPending(userID)
		a.clearModelDraft(userID)
		text, markup = a.renderModelListMenu(0)
		return true, text, markup, ""

	case strings.HasPrefix(data, stDraftProvPref):
		prov := strings.TrimPrefix(data, stDraftProvPref)
		d, ok := a.getModelDraft(userID)
		if !ok {
			text, markup = a.renderModelListMenu(0)
			return true, text, markup, "draft expired"
		}
		d.Provider = prov
		d.Step = modelDraftStepBaseURL
		a.setModelDraft(userID, d)
		a.setPending(userID, pendingSetting{Kind: pendingModelDraftBaseURL, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Base URL (optional, empty = inherit global)", "", stDraftCancel)
		return true, text, markup, ""

	case strings.HasPrefix(data, stDraftToolsPref):
		tool := strings.TrimPrefix(data, stDraftToolsPref)
		d, ok := a.getModelDraft(userID)
		if !ok {
			text, markup = a.renderModelListMenu(0)
			return true, text, markup, "draft expired"
		}
		d.ToolsMethod = tool
		d.Step = modelDraftStepConfirm
		a.clearPending(userID)
		text, markup = a.renderModelDraftConfirm(d)
		return true, text, markup, ""

	case data == stDraftSave:
		d, ok := a.getModelDraft(userID)
		if !ok {
			text, markup = a.renderModelListMenu(0)
			return true, text, markup, "draft expired"
		}
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			name := strings.TrimSpace(d.Name)
			if name == "" {
				return fmt.Errorf("name is required")
			}
			for _, e := range c.Model.Models {
				if strings.EqualFold(strings.TrimSpace(e.Name), name) {
					return fmt.Errorf("model name already exists")
				}
			}
			modelID := strings.TrimSpace(d.Model)
			if modelID == "" {
				modelID = name
			}
			entry := config.ModelEntry{Name: name, Model: modelID, ContextWindow: d.ContextWindow}
			switch d.Provider {
			case "openai":
				entry.Provider = config.ProviderOpenAI
			case "genai":
				entry.Provider = config.ProviderGenAI
			}
			if strings.TrimSpace(d.BaseURL) != "" {
				entry.BaseURL = strings.TrimSpace(d.BaseURL)
			}
			if strings.TrimSpace(d.APIKey) != "" {
				entry.APIKey = strings.TrimSpace(d.APIKey)
			}
			switch d.ToolsMethod {
			case "native":
				entry.ToolsMethod = config.ToolsNative
			case "puru":
				entry.ToolsMethod = config.ToolsPuru
			case "morph":
				entry.ToolsMethod = config.ToolsMorph
			}
			c.Model.Models = append(c.Model.Models, entry)
			if strings.TrimSpace(c.Model.Default) == "" {
				c.Model.Default = name
			}
			return nil
		})
		if alert == "" {
			a.clearModelDraft(userID)
			text, markup = a.renderModelListMenu(0)
			return true, text, markup, "Model added"
		}
		text, markup = a.renderModelDraftConfirm(d)
		return true, text, markup, alert

	case data == stModelCtxCompact:
		cs := cfg.CompactionSettings()
		a.setPending(userID, pendingSetting{Kind: pendingCompactionCompact, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Compaction buffer_percent (1-99)", strconv.Itoa(int(cs.BufferPercent+0.5)), stModelCtx)
		return true, text, markup, ""
	case data == stModelCtxKeep:
		a.setPending(userID, pendingSetting{Kind: pendingCompactionKeep, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Compaction keep_tokens", strconv.Itoa(cfg.EffectiveRecentTailBudgetFor("")), stModelCtx)
		return true, text, markup, ""
	case strings.HasPrefix(data, "st:ctx:bpreset:"):
		parts := strings.Split(strings.TrimPrefix(data, "st:ctx:bpreset:"), ":")
		if len(parts) != 2 {
			return true, "", nil, "invalid preset"
		}
		buf, _ := strconv.Atoi(parts[0])
		keepTok, _ := strconv.Atoi(parts[1])
		if buf < 1 || buf > 99 || keepTok < 0 {
			return true, "", nil, "invalid preset"
		}
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			f := float64(buf)
			c.Compaction = &config.CompactionConfig{BufferPercent: &f, KeepTokens: &keepTok}
			return nil
		})
		text, markup = a.renderCompactionMenu()
		return true, text, markup, alert
	case strings.HasPrefix(data, "st:ctx:preset:"):
		// Legacy preset callback (compact%:keep%): convert to buffer/keep_tokens
		// so stale buttons in old messages keep working.
		parts := strings.Split(strings.TrimPrefix(data, "st:ctx:preset:"), ":")
		if len(parts) != 2 {
			return true, "", nil, "invalid preset"
		}
		ca, _ := strconv.Atoi(parts[0])
		keepPct, _ := strconv.Atoi(parts[1])
		buf := 100 - ca
		if buf < 1 {
			buf = 1
		}
		if buf > 99 {
			buf = 99
		}
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			window, _ := c.EffectiveContextWindowFor("")
			keepTok := window * keepPct / 100
			f := float64(buf)
			c.Compaction = &config.CompactionConfig{BufferPercent: &f, KeepTokens: &keepTok}
			return nil
		})
		text, markup = a.renderCompactionMenu()
		return true, text, markup, alert

	case data == "st:field:agent.max_iterations":
		a.setPending(userID, pendingSetting{Kind: pendingAgentMaxIterations, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Max iterations", strconv.Itoa(cfg.MaxIterations), stCatAgent)
		return true, text, markup, ""
	case data == "st:field:agent.loop_delay":
		a.setPending(userID, pendingSetting{Kind: pendingAgentLoopDelay, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Loop delay seconds (1-60)", strconv.Itoa(cfg.LoopDelaySeconds), stCatAgent)
		return true, text, markup, ""
	case data == "st:field:agent.exec_memory":
		a.setPending(userID, pendingSetting{Kind: pendingAgentExecMemory, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Exec memory MB (>=64)", strconv.Itoa(cfg.ExecMemoryMB), stCatAgent)
		return true, text, markup, ""
	case data == "st:field:agent.workspace":
		a.setPending(userID, pendingSetting{Kind: pendingAgentWorkspace, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Workspace path", cfg.Workspace, stCatAgent)
		return true, text, markup, ""
	case data == "st:field:agent.skills_allow":
		a.setPending(userID, pendingSetting{Kind: pendingAgentSkillsAllow, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Skills allowlist (comma-separated)", strings.Join(cfg.SkillsAllow, ","), stCatAgent)
		return true, text, markup, ""
	case data == "st:tog:restrict_workspace":
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error { c.RestrictWorkspace = !c.RestrictWorkspace; return nil })
		text, markup = a.renderAgentMenu()
		return true, text, markup, alert
	case strings.HasPrefix(data, "st:field:agent.skills_mode:"):
		mode := strings.TrimPrefix(data, "st:field:agent.skills_mode:")
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error { c.SkillsMode = mode; return nil })
		text, markup = a.renderAgentMenu()
		return true, text, markup, alert

	case data == "st:tog:goal.enabled":
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			g := c.EffectiveGoalConfig()
			v := !g.GoalEnabled()
			if c.Goal == nil {
				c.Goal = &config.GoalConfig{}
			}
			c.Goal.Enabled = &v
			return nil
		})
		text, markup = a.renderGoalSettingsMenu()
		return true, text, markup, alert
	case data == "st:field:goal.max_rounds":
		a.setPending(userID, pendingSetting{Kind: pendingGoalMaxRounds, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Goal max rounds", strconv.Itoa(cfg.EffectiveGoalConfig().MaxRounds), stCatGoal)
		return true, text, markup, ""
	case data == "st:field:goal.max_stalls":
		a.setPending(userID, pendingSetting{Kind: pendingGoalMaxStalls, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Goal max stalls", strconv.Itoa(cfg.EffectiveGoalConfig().MaxStalls), stCatGoal)
		return true, text, markup, ""
	case data == "st:field:goal.model":
		a.setPending(userID, pendingSetting{Kind: pendingGoalModel, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Goal model override (empty/default = current)", cfg.EffectiveGoalConfig().Model, stCatGoal)
		return true, text, markup, ""

	case data == "st:tog:update.enabled":
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			u := c.EffectiveUpdateConfig()
			v := !u.UpdateEnabled()
			if c.Update == nil {
				c.Update = &config.UpdateConfig{}
			}
			c.Update.Enabled = &v
			return nil
		})
		text, markup = a.renderUpdateSettingsMenu()
		return true, text, markup, alert
	case data == "st:tog:update.auto_check":
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			u := c.EffectiveUpdateConfig()
			v := !u.AutoCheckEnabled()
			if c.Update == nil {
				c.Update = &config.UpdateConfig{}
			}
			c.Update.AutoCheck = &v
			return nil
		})
		text, markup = a.renderUpdateSettingsMenu()
		return true, text, markup, alert
	case data == "st:tog:update.auto_install":
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error {
			if c.Update == nil {
				c.Update = &config.UpdateConfig{}
			}
			c.Update.AutoInstall = !c.Update.AutoInstall
			return nil
		})
		text, markup = a.renderUpdateSettingsMenu()
		return true, text, markup, alert
	case data == "st:field:update.interval":
		a.setPending(userID, pendingSetting{Kind: pendingUpdateInterval, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Update check interval hours", strconv.Itoa(cfg.EffectiveUpdateConfig().CheckIntervalHours), stCatUpdate)
		return true, text, markup, ""
	case data == "st:field:update.channel":
		a.setPending(userID, pendingSetting{Kind: pendingUpdateChannel, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Update channel", cfg.EffectiveUpdateConfig().Channel, stCatUpdate)
		return true, text, markup, ""
	case data == "st:field:update.repo":
		a.setPending(userID, pendingSetting{Kind: pendingUpdateRepo, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Update repo (owner/name)", cfg.EffectiveUpdateConfig().Repo, stCatUpdate)
		return true, text, markup, ""

	case data == "st:tog:search.aistudio.active":
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error { c.WebSearch.AIStudio.Active = !c.WebSearch.AIStudio.Active; return nil })
		text, markup = a.renderSearchMenu()
		return true, text, markup, alert
	case data == "st:tog:search.exa.active":
		alert = a.applyQuickSetting(ctx, cb, func(c *config.Config) error { c.WebSearch.Exa.Active = !c.WebSearch.Exa.Active; return nil })
		text, markup = a.renderSearchMenu()
		return true, text, markup, alert
	case data == "st:field:search.aistudio.model":
		a.setPending(userID, pendingSetting{Kind: pendingSearchAIModel, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("AI Studio web search model", cfg.WebSearch.AIStudio.Model, stCatSearch)
		return true, text, markup, ""
	case data == "st:field:search.aistudio.key":
		a.setPending(userID, pendingSetting{Kind: pendingSearchAIKey, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("AI Studio web search API key", maskSecret(cfg.WebSearch.AIStudio.APIKey), stCatSearch)
		return true, text, markup, ""
	case data == "st:field:search.exa.key":
		a.setPending(userID, pendingSetting{Kind: pendingSearchExaKey, ChatID: chatID, MessageID: msgID})
		text, markup = a.renderAskInput("Exa API key", maskSecret(cfg.WebSearch.Exa.APIKey), stCatSearch)
		return true, text, markup, ""
	}
	return false, "", nil, ""
}

func (a *App) renderModelDraftConfirm(d *modelDraft) (string, *telegram.InlineKeyboard) {
	m := a.msg()
	prov := d.Provider
	if prov == "" {
		prov = "(inherit)"
	}
	tools := d.ToolsMethod
	if tools == "" {
		tools = "(inherit)"
	}
	cw := fmt.Sprintf("default (%d)", config.DefaultAssumedContextWindow)
	if d.ContextWindow > 0 {
		cw = strconv.Itoa(d.ContextWindow)
	}
	base := strings.TrimSpace(d.BaseURL)
	if base == "" {
		base = "(inherit)"
	}
	key := maskSecret(d.APIKey)
	if key == "" {
		key = "(inherit)"
	}
	modelID := strings.TrimSpace(d.Model)
	if modelID == "" {
		modelID = d.Name
	}
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Add model\n")
	b.WriteString("────────────────\n")
	fmt.Fprintf(&b, "Name: <code>%s</code>\n", htmlEscape(d.Name))
	fmt.Fprintf(&b, "Model ID: <code>%s</code>\n", htmlEscape(modelID))
	fmt.Fprintf(&b, "Provider: <code>%s</code>\n", htmlEscape(prov))
	fmt.Fprintf(&b, "Base URL: <code>%s</code>\n", htmlEscape(base))
	fmt.Fprintf(&b, "API Key: <code>%s</code>\n", htmlEscape(key))
	fmt.Fprintf(&b, "Context window: <code>%s</code>\n", htmlEscape(cw))
	fmt.Fprintf(&b, "Tools: <code>%s</code>\n", htmlEscape(tools))
	b.WriteString("\nSave this model?")
	kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: "✅ Save", Data: stDraftSave}, {Text: a.msg().BtnCancel, Data: stDraftCancel}}}}
	return b.String(), kb
}

func (a *App) maybeHandleModelDraftInput(ctx context.Context, msg *telegram.Message, p pendingSetting, value string) (bool, error) {
	userID := msg.From.ID
	chatID := msg.Chat.ID
	d, ok := a.getModelDraft(userID)
	if !ok {
		switch p.Kind {
		case pendingModelDraftName, pendingModelDraftModel, pendingModelDraftBaseURL, pendingModelDraftAPIKey, pendingModelDraftContext:
			a.clearPending(userID)
			return true, a.safeReplyHTML(ctx, msg, "Draft expired. Open Settings > Model again.", false)
		default:
			return false, nil
		}
	}
	switch p.Kind {
	case pendingModelDraftName:
		name := strings.TrimSpace(value)
		if name == "" {
			return true, a.replyPendingRetry(ctx, msg, p, "name is required")
		}
		cfg := a.getCfg()
		for _, e := range cfg.Model.Models {
			if strings.EqualFold(strings.TrimSpace(e.Name), name) {
				return true, a.replyPendingRetry(ctx, msg, p, "model name already exists")
			}
		}
		d.Name = name
		d.Step = modelDraftStepModel
		a.setModelDraft(userID, d)
		a.setPending(userID, pendingSetting{Kind: pendingModelDraftModel, ChatID: chatID, MessageID: p.MessageID})
		return a.editDraftPrompt(ctx, msg, p, "Model ID (empty = same as alias)", d.Name)
	case pendingModelDraftModel:
		v := strings.TrimSpace(value)
		if v == "" {
			v = d.Name
		}
		d.Model = v
		d.Step = modelDraftStepProvider
		a.setModelDraft(userID, d)
		a.clearPending(userID)
		_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
		text := a.msg().SettingsTitle + " — Add model\n\nChoose provider for <code>" + htmlEscape(d.Name) + "</code>:"
		kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: "inherit", Data: stDraftProvPref + "inherit"}, {Text: "openai", Data: stDraftProvPref + "openai"}, {Text: "genai", Data: stDraftProvPref + "genai"}}, {{Text: a.msg().BtnCancel, Data: stDraftCancel}}}}
		if p.MessageID > 0 {
			return true, a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, kb)
		}
		_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, kb)
		return true, err
	case pendingModelDraftBaseURL:
		d.BaseURL = strings.TrimSpace(value)
		d.Step = modelDraftStepAPIKey
		a.setModelDraft(userID, d)
		a.setPending(userID, pendingSetting{Kind: pendingModelDraftAPIKey, ChatID: chatID, MessageID: p.MessageID})
		return a.editDraftPrompt(ctx, msg, p, "API key (optional, empty = inherit global)", "")
	case pendingModelDraftAPIKey:
		d.APIKey = strings.TrimSpace(value)
		d.Step = modelDraftStepContext
		a.setModelDraft(userID, d)
		a.setPending(userID, pendingSetting{Kind: pendingModelDraftContext, ChatID: chatID, MessageID: p.MessageID})
		return a.editDraftPrompt(ctx, msg, p, fmt.Sprintf("Context window tokens (optional, 0/empty = default %d)", config.DefaultAssumedContextWindow), "0")
	case pendingModelDraftContext:
		v := strings.TrimSpace(value)
		if v == "" {
			v = "0"
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return true, a.replyPendingRetry(ctx, msg, p, "context window must be >= 0")
		}
		d.ContextWindow = n
		d.Step = modelDraftStepTools
		a.setModelDraft(userID, d)
		a.clearPending(userID)
		_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
		text := a.msg().SettingsTitle + " — Add model\n\nChoose tools method for <code>" + htmlEscape(d.Name) + "</code>:"
		kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: "inherit", Data: stDraftToolsPref + "inherit"}, {Text: "native", Data: stDraftToolsPref + "native"}, {Text: "puru", Data: stDraftToolsPref + "puru"}, {Text: "morph", Data: stDraftToolsPref + "morph"}}, {{Text: a.msg().BtnCancel, Data: stDraftCancel}}}}
		if p.MessageID > 0 {
			return true, a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, kb)
		}
		_, err2 := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, kb)
		return true, err2
	default:
		return false, nil
	}
}

func (a *App) replyPendingRetry(ctx context.Context, msg *telegram.Message, p pendingSetting, alert string) error {
	text, markup := a.renderPendingPrompt(p, alert)
	_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
	if p.MessageID > 0 {
		return a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, markup)
	}
	_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, markup)
	return err
}

func (a *App) editDraftPrompt(ctx context.Context, msg *telegram.Message, p pendingSetting, field, current string) (bool, error) {
	_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
	text := a.msg().SettingsAsk(field, current)
	kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: a.msg().SettingsBack, Data: stDraftCancel}, {Text: a.msg().SettingsCancelBtn, Data: stDraftCancel}}}}
	if p.MessageID > 0 {
		return true, a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, kb)
	}
	_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, kb)
	return true, err
}
