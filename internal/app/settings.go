package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	goalpkg "github.com/purujawa06-bot/PURU-AI/internal/goal"
	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
)

const (
	cbSettingsMenu       = "st:menu"
	cbSettingsClose      = "st:close"
	cbSettingsRefresh    = "st:refresh"
	cbSettingsCatModel   = "st:cat:model"
	cbSettingsCatAccess  = "st:cat:access"
	cbSettingsCatGeneral = "st:cat:general"
)

func (a *App) handleSettingsCommand(ctx context.Context, msg *telegram.Message) error {
	if isGroupChat(msg.Chat.Type) {
		return a.safeReplyHTML(ctx, msg, a.msg().SettingsNotPrivate, true)
	}
	text, markup := a.renderSettingsMenu()
	return a.sendOrEditSettings(ctx, msg.Chat.ID, 0, text, markup)
}

func (a *App) sendSettingsPrompt(ctx context.Context, msg *telegram.Message, text string) error {
	if a.tg == nil {
		return nil
	}
	_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, a.settingsMainButtons())
	return err
}

func (a *App) settingsMainButtons() *telegram.InlineKeyboard {
	return &telegram.InlineKeyboard{Rows: [][]telegram.Button{
		{{Text: "⚙️ Settings", Data: cbSettingsMenu}},
	}}
}

func (a *App) handleCallback(ctx context.Context, cb *telegram.CallbackQuery) error {
	if cb == nil || cb.From == nil || cb.Chat == nil {
		return nil
	}
	// Access check.
	if a.cfg != nil && !a.cfg.IsUserAllowed(cb.From.ID) {
		_ = a.tg.AnswerCallback(ctx, cb.ID, "Access denied", true)
		return nil
	}
	data := strings.TrimSpace(cb.Data)
	if strings.HasPrefix(data, "nav:") {
		handled, err := a.handleNavCallback(ctx, cb, data)
		if handled || err != nil {
			return err
		}
	}
	if strings.HasPrefix(data, "mcp:confirm:") || strings.HasPrefix(data, "mcp:deny:") {
		ok := strings.HasPrefix(data, "mcp:confirm:")
		id := strings.TrimPrefix(strings.TrimPrefix(data, "mcp:confirm:"), "mcp:deny:")
		if a.resolveMCPConfirm(id, ok) {
			msg := "Cancelled."
			if ok {
				msg = "Approved."
			}
			_ = a.tg.AnswerCallback(ctx, cb.ID, msg, false)
			if cb.MessageID > 0 {
				_ = a.tg.EditMessageWithMarkup(ctx, cb.Chat.ID, cb.MessageID, "🔌 MCP confirmation: "+msg, nil)
			}
		} else {
			_ = a.tg.AnswerCallback(ctx, cb.ID, "Expired.", true)
		}
		return nil
	}
	if isGroupChat(cb.Chat.Type) {
		_ = a.tg.AnswerCallback(ctx, cb.ID, a.msg().MenuPrivateOnly, true)
		return nil
	}
	var (
		text   string
		markup *telegram.InlineKeyboard
		alert  string
	)
	// Navigating to another settings screen abandons any in-progress text
	// input (same as tapping Cancel): otherwise the next chat message is
	// silently consumed as the pending setting's value.
	switch data {
	case cbSettingsCatModel, cbSettingsCatAccess, cbSettingsCatGeneral, stCatAgent, stCatGoal, stCatUpdate, stCatSearch, stModelCtx, "st:back:model", "st:back:general":
		a.clearPending(cb.From.ID)
		a.clearModelDraft(cb.From.ID)
	}
	if strings.HasPrefix(data, stModelList) {
		a.clearPending(cb.From.ID)
		a.clearModelDraft(cb.From.ID)
	}
	switch {
	case data == cbSettingsClose:
		a.clearPending(cb.From.ID)
		a.clearModelDraft(cb.From.ID)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		if cb.MessageID > 0 {
			_ = a.tg.EditMessageWithMarkup(ctx, cb.Chat.ID, cb.MessageID, a.msg().SettingsClosed, nil)
		}
		return nil
	case data == stCancel:
		a.clearPending(cb.From.ID)
		a.clearModelDraft(cb.From.ID)
		text, markup = a.renderSettingsMenu()
	case data == cbSettingsMenu || data == cbSettingsRefresh || data == "st:back:menu":
		a.clearPending(cb.From.ID)
		a.clearModelDraft(cb.From.ID)
		text, markup = a.renderSettingsMenu()
	case data == cbSettingsCatModel || data == "st:back:model":
		text, markup = a.renderModelMenu()
	case data == cbSettingsCatAccess:
		text, markup = a.renderAccessMenu()
	case data == cbSettingsCatGeneral || data == "st:back:general":
		text, markup = a.renderGeneralMenu()
	case data == stCatAgent:
		text, markup = a.renderAgentMenu()
	case data == stCatGoal:
		text, markup = a.renderGoalSettingsMenu()
	case data == stCatUpdate:
		text, markup = a.renderUpdateSettingsMenu()
	case data == stCatSearch:
		text, markup = a.renderSearchMenu()
	case data == stModelList || strings.HasPrefix(data, stModelList+":"):
		page := 0
		if strings.HasPrefix(data, stModelList+":") {
			page, _ = strconv.Atoi(strings.TrimPrefix(data, stModelList+":"))
		}
		text, markup = a.renderModelListMenu(page)
	case data == stModelCtx:
		text, markup = a.renderCompactionMenu()
	case data == "st:field:model.provider.openai":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error { cfg.Model.Provider = config.ProviderOpenAI; return nil })
		text, markup = a.renderModelMenu()
	case data == "st:field:model.provider.genai":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error { cfg.Model.Provider = config.ProviderGenAI; return nil })
		text, markup = a.renderModelMenu()
	case data == "st:field:model.tools.native":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error { cfg.Model.ToolsMethod = config.ToolsNative; return nil })
		text, markup = a.renderModelMenu()
	case data == "st:field:model.tools.puru":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error { cfg.Model.ToolsMethod = config.ToolsPuru; return nil })
		text, markup = a.renderModelMenu()
	case data == "st:field:model.tools.morph":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error { cfg.Model.ToolsMethod = config.ToolsMorph; return nil })
		text, markup = a.renderModelMenu()
	case data == "st:field:general.lang.en":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error { cfg.Lang = "en"; return nil })
		text, markup = a.renderGeneralMenu()
	case data == "st:field:general.lang.id":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error { cfg.Lang = "id"; return nil })
		text, markup = a.renderGeneralMenu()
	case data == "st:tog:tools_preview":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error {
			v := !cfg.ShowToolsPreview()
			cfg.ToolsPreview = &v
			return nil
		})
		text, markup = a.renderGeneralMenu()
	case data == "st:field:model.base_url":
		a.setPending(cb.From.ID, pendingSetting{Kind: pendingModelBaseURL, ChatID: cb.Chat.ID, MessageID: cb.MessageID})
		text, markup = a.renderAskInput("Base URL", a.getCfg().Model.BaseURL, "st:back:model")
	case data == "st:field:model.api_key":
		a.setPending(cb.From.ID, pendingSetting{Kind: pendingModelAPIKey, ChatID: cb.Chat.ID, MessageID: cb.MessageID})
		text, markup = a.renderAskInput("API Key", maskSecret(a.getCfg().Model.APIKey), "st:back:model")
	case data == "st:field:model.default":
		a.setPending(cb.From.ID, pendingSetting{Kind: pendingModelDefault, ChatID: cb.Chat.ID, MessageID: cb.MessageID})
		text, markup = a.renderAskInput("Default model (name=model id)", a.getCfg().Model.Default, "st:back:model")
	case data == "st:field:model.temperature":
		a.setPending(cb.From.ID, pendingSetting{Kind: pendingModelTemperature, ChatID: cb.Chat.ID, MessageID: cb.MessageID})
		text, markup = a.renderAskInput("Temperature (0.7 default, 0 = provider default)", fmt.Sprintf("%v", a.getCfg().Model.EffectiveTemperature()), "st:back:model")
	case data == "st:field:access.add":
		a.setPending(cb.From.ID, pendingSetting{Kind: pendingAllowedUserAdd, ChatID: cb.Chat.ID, MessageID: cb.MessageID})
		text, markup = a.renderAskInput(a.msg().SettingsAddUserPrompt, "", "st:cat:access")
	case data == "st:field:access.add_me":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error {
			id := cb.From.ID
			for _, x := range cfg.TelegramAllowedUsers {
				if x == id {
					return nil
				}
			}
			cfg.TelegramAllowedUsers = append(cfg.TelegramAllowedUsers, id)
			return nil
		})
		text, markup = a.renderAccessMenu()
	case data == "st:field:access.clear":
		alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error { cfg.TelegramAllowedUsers = []int64{}; return nil })
		text, markup = a.renderAccessMenu()
	case data == "st:field:general.timezone":
		a.setPending(cb.From.ID, pendingSetting{Kind: pendingTimezone, ChatID: cb.Chat.ID, MessageID: cb.MessageID})
		text, markup = a.renderAskInput(a.msg().SettingsTimezonePrompt, a.getCfg().EffectiveTimezone(), "st:back:general")
	default:
		if strings.HasPrefix(data, "st:field:access.del:") {
			idStr := strings.TrimPrefix(data, "st:field:access.del:")
			id, _ := strconv.ParseInt(idStr, 10, 64)
			alert = a.applyQuickSetting(ctx, cb, func(cfg *config.Config) error {
				out := make([]int64, 0, len(cfg.TelegramAllowedUsers))
				for _, x := range cfg.TelegramAllowedUsers {
					if x != id {
						out = append(out, x)
					}
				}
				cfg.TelegramAllowedUsers = out
				return nil
			})
			text, markup = a.renderAccessMenu()
		} else {
			handled, nt, nm, na := a.handleSettingsExtraCallback(ctx, cb, data)
			if handled {
				text, markup, alert = nt, nm, na
				break
			}
			_ = a.tg.AnswerCallback(ctx, cb.ID, a.msg().SettingsUnknown, true)
			return nil
		}
	}

	if alert != "" {
		_ = a.tg.AnswerCallback(ctx, cb.ID, alert, true)
	} else {
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
	}
	if cb.MessageID > 0 {
		return a.tg.EditMessageWithMarkup(ctx, cb.Chat.ID, cb.MessageID, text, markup)
	}
	_, err := a.tg.SendMessageWithMarkup(ctx, cb.Chat.ID, text, markup)
	return err
}

func (a *App) renderSettingsMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	modelStatus := "⚠️ not configured"
	if cfg.ModelConfigured() {
		prov := string(cfg.Model.DefaultProvider())
		def := strings.TrimSpace(cfg.Model.Default)
		if def == "" {
			def = strings.TrimSpace(cfg.Model.Model)
		}
		modelStatus = "✅ " + def + " (" + prov + ")"
	}
	access := "⚠️ empty (all users allowed)"
	if n := len(cfg.TelegramAllowedUsers); n > 0 {
		access = fmt.Sprintf("✅ %d user(s)", n)
	}
	general := fmt.Sprintf("%s · %s", cfg.Language(), cfg.EffectiveTimezone())
	preview := "off"
	if cfg.ShowToolsPreview() {
		preview = "on"
	}
	general += " · preview " + preview

	var b strings.Builder
	b.WriteString(m.SettingsTitle + "\n")
	b.WriteString("────────────────\n")
	b.WriteString("🤖 Model: " + htmlEscape(modelStatus) + "\n")
	b.WriteString("👤 Access: " + htmlEscape(access) + "\n")
	b.WriteString("🌐 General: " + htmlEscape(general) + "\n")
	gcfg := cfg.EffectiveGoalConfig()
	ucfg := cfg.EffectiveUpdateConfig()
	b.WriteString("🧠 Agent: <code>" + htmlEscape(fmt.Sprintf("iter=%d delay=%ds mem=%dMB", cfg.MaxIterations, cfg.LoopDelaySeconds, cfg.ExecMemoryMB)) + "</code>\n")
	b.WriteString("🎯 Goal: <code>" + htmlEscape(fmt.Sprintf("on=%v rounds=%d", gcfg.GoalEnabled(), gcfg.MaxRounds)) + "</code>\n")
	b.WriteString("🔄 Update: <code>" + htmlEscape(fmt.Sprintf("on=%v auto=%v", ucfg.UpdateEnabled(), ucfg.AutoCheckEnabled())) + "</code>\n")
	b.WriteString("🔎 Web search: <code>" + htmlEscape(fmt.Sprintf("%v", cfg.WebSearchEnabled())) + "</code>\n")
	b.WriteString("────────────────\n")
	if len(cfg.TelegramAllowedUsers) == 0 {
		b.WriteString(m.SettingsAddUserWarn + "\n")
	}

	kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{
		{{Text: "🤖 Model", Data: cbSettingsCatModel}, {Text: "👤 Access", Data: cbSettingsCatAccess}},
		{{Text: "🌐 General", Data: cbSettingsCatGeneral}, {Text: "🧠 Agent", Data: stCatAgent}},
		{{Text: "🎯 Goal", Data: stCatGoal}, {Text: "🔄 Update", Data: stCatUpdate}},
		{{Text: "🔎 Web Search", Data: stCatSearch}, {Text: a.msg().SettingsRefreshBtn, Data: cbSettingsRefresh}},
		{{Text: a.msg().BtnHome, Data: navHome}, {Text: a.msg().SettingsCloseBtn, Data: cbSettingsClose}},
	}}
	return b.String(), kb
}

func (a *App) renderModelMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	provider := string(cfg.Model.DefaultProvider())
	baseURL := cfg.Model.BaseURL
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "(empty)"
	}
	apiKey := maskSecret(cfg.Model.APIKey)
	if strings.TrimSpace(apiKey) == "" {
		apiKey = "(empty)"
	}
	def := cfg.Model.Default
	if strings.TrimSpace(def) == "" {
		def = cfg.Model.Model
	}
	if strings.TrimSpace(def) == "" {
		def = "(empty)"
	}
	method := string(config.NormalizeToolsMethod(string(cfg.Model.ToolsMethod)))
	temp := fmt.Sprintf("%v", cfg.Model.EffectiveTemperature())
	cs := cfg.CompactionSettings()

	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Model\n")
	b.WriteString("────────────────\n")
	b.WriteString("Provider: <code>" + htmlEscape(provider) + "</code>\n")
	b.WriteString("Base URL: <code>" + htmlEscape(baseURL) + "</code>\n")
	b.WriteString("API Key: <code>" + htmlEscape(apiKey) + "</code>\n")
	b.WriteString("Default: <code>" + htmlEscape(def) + "</code>\n")
	b.WriteString("Tools: <code>" + htmlEscape(method) + "</code>\n")
	b.WriteString("Temperature: <code>" + htmlEscape(temp) + "</code>\n")
	b.WriteString("Configured models: <code>" + strconv.Itoa(len(cfg.Model.Models)) + "</code>\n")
	b.WriteString("Compaction: <code>buffer " + strconv.FormatFloat(cs.BufferPercent, 'f', -1, 64) + "% / keep " + fmtInt(cfg.EffectiveRecentTailBudgetFor("")) + " tok</code>\n")
	if cfg.ModelConfigured() {
		b.WriteString("\nStatus: ✅ configured")
	} else {
		b.WriteString("\nStatus: ⚠️ not configured (need provider+model+key/base_url)")
	}

	kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{
		{{Text: "Provider: OpenAI", Data: "st:field:model.provider.openai"}, {Text: "Provider: GenAI", Data: "st:field:model.provider.genai"}},
		{{Text: "Base URL", Data: "st:field:model.base_url"}, {Text: "API Key", Data: "st:field:model.api_key"}},
		{{Text: "Default model", Data: "st:field:model.default"}, {Text: "Temperature", Data: "st:field:model.temperature"}},
		{{Text: "Tools: native", Data: "st:field:model.tools.native"}, {Text: "Tools: puru", Data: "st:field:model.tools.puru"}, {Text: "Tools: morph", Data: "st:field:model.tools.morph"}},
		{{Text: "📚 Manage models (" + strconv.Itoa(len(cfg.Model.Models)) + ")", Data: stModelList}, {Text: "🧠 Context/compaction", Data: stModelCtx}},
		{{Text: a.msg().SettingsBack, Data: cbSettingsMenu}, {Text: a.msg().BtnHome, Data: navHome}, {Text: a.msg().SettingsCloseBtn, Data: cbSettingsClose}},
	}}
	return b.String(), kb
}

func (a *App) renderAccessMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — Access\n")
	b.WriteString("────────────────\n")
	if len(cfg.TelegramAllowedUsers) == 0 {
		b.WriteString("Allowlist: <b>empty</b> (all users allowed)\n")
		b.WriteString("⚠️ Tambahkan ID Telegram Anda agar settings aman.\n")
	} else {
		b.WriteString("Allowlist:\n")
		for _, id := range cfg.TelegramAllowedUsers {
			b.WriteString("• <code>" + strconv.FormatInt(id, 10) + "</code>\n")
		}
	}

	rows := [][]telegram.Button{
		{{Text: "➕ Add ID", Data: "st:field:access.add"}, {Text: "➕ Add my ID", Data: "st:field:access.add_me"}},
	}
	// Delete buttons (max 6 shown to keep message compact)
	limit := len(cfg.TelegramAllowedUsers)
	if limit > 6 {
		limit = 6
	}
	for i := 0; i < limit; i++ {
		id := cfg.TelegramAllowedUsers[i]
		rows = append(rows, []telegram.Button{{Text: "🗑 Remove " + strconv.FormatInt(id, 10), Data: "st:field:access.del:" + strconv.FormatInt(id, 10)}})
	}
	if len(cfg.TelegramAllowedUsers) > 0 {
		rows = append(rows, []telegram.Button{{Text: "🧹 Clear all", Data: "st:field:access.clear"}})
	}
	rows = append(rows, []telegram.Button{{Text: "⬅ Back", Data: cbSettingsMenu}, {Text: "✖️ Close", Data: cbSettingsClose}})
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderGeneralMenu() (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()
	preview := "OFF"
	if cfg.ShowToolsPreview() {
		preview = "ON"
	}
	var b strings.Builder
	b.WriteString(m.SettingsTitle + " — General\n")
	b.WriteString("────────────────\n")
	b.WriteString("Language: <code>" + htmlEscape(cfg.Language()) + "</code>\n")
	b.WriteString("Timezone: <code>" + htmlEscape(cfg.EffectiveTimezone()) + "</code>\n")
	b.WriteString("Tools preview: <code>" + htmlEscape(preview) + "</code>\n")
	kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{
		{{Text: "Lang: EN", Data: "st:field:general.lang.en"}, {Text: "Lang: ID", Data: "st:field:general.lang.id"}},
		{{Text: "Timezone", Data: "st:field:general.timezone"}, {Text: "Toggle preview", Data: "st:tog:tools_preview"}},
		{{Text: a.msg().BtnUpdateCheck, Data: navUpdate}},
		{{Text: a.msg().SettingsBack, Data: cbSettingsMenu}, {Text: a.msg().BtnHome, Data: navHome}, {Text: a.msg().SettingsCloseBtn, Data: cbSettingsClose}},
	}}
	return b.String(), kb
}

func (a *App) renderAskInput(field, current, backData string) (string, *telegram.InlineKeyboard) {
	text := a.msg().SettingsAsk(field, current)
	kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: a.msg().SettingsBack, Data: backData}, {Text: a.msg().SettingsCancelBtn, Data: cbSettingsMenu}}}}
	return text, kb
}

func (a *App) sendOrEditSettings(ctx context.Context, chatID int64, messageID int64, text string, markup *telegram.InlineKeyboard) error {
	if a.tg == nil {
		return nil
	}
	if messageID > 0 {
		return a.tg.EditMessageWithMarkup(ctx, chatID, messageID, text, markup)
	}
	_, err := a.tg.SendMessageWithMarkup(ctx, chatID, text, markup)
	return err
}

func (a *App) setPending(userID int64, p pendingSetting) {
	a.settingsMu.Lock()
	if a.pending == nil {
		a.pending = map[int64]pendingSetting{}
	}
	a.pending[userID] = p
	a.settingsMu.Unlock()
}

func (a *App) clearPending(userID int64) bool {
	a.settingsMu.Lock()
	_, ok := a.pending[userID]
	if ok {
		delete(a.pending, userID)
	}
	a.settingsMu.Unlock()
	return ok
}

func (a *App) getPending(userID int64) (pendingSetting, bool) {
	a.settingsMu.Lock()
	p, ok := a.pending[userID]
	a.settingsMu.Unlock()
	return p, ok
}

func (a *App) setModelDraft(userID int64, d *modelDraft) {
	a.settingsMu.Lock()
	if a.modelDrafts == nil {
		a.modelDrafts = map[int64]*modelDraft{}
	}
	a.modelDrafts[userID] = d
	a.settingsMu.Unlock()
}

func (a *App) getModelDraft(userID int64) (*modelDraft, bool) {
	a.settingsMu.Lock()
	d, ok := a.modelDrafts[userID]
	a.settingsMu.Unlock()
	return d, ok
}

func (a *App) clearModelDraft(userID int64) bool {
	a.settingsMu.Lock()
	_, ok := a.modelDrafts[userID]
	if ok {
		delete(a.modelDrafts, userID)
	}
	a.settingsMu.Unlock()
	return ok
}

func cloneConfigForUpdate(cfg *config.Config) config.Config {
	clone := *cfg
	clone.TelegramAllowedUsers = append([]int64(nil), cfg.TelegramAllowedUsers...)
	clone.Model.Models = append([]config.ModelEntry(nil), cfg.Model.Models...)
	clone.SkillsAllow = append([]string(nil), cfg.SkillsAllow...)
	if cfg.ToolsPreview != nil {
		v := *cfg.ToolsPreview
		clone.ToolsPreview = &v
	}
	if cfg.Model.Temperature != nil {
		v := *cfg.Model.Temperature
		clone.Model.Temperature = &v
	}
	if cfg.Compaction != nil {
		v := *cfg.Compaction
		clone.Compaction = &v
	}
	if cfg.Goal != nil {
		v := *cfg.Goal
		clone.Goal = &v
	}
	if cfg.Update != nil {
		v := *cfg.Update
		clone.Update = &v
	}
	return clone
}

func (a *App) maybeHandlePendingSetting(ctx context.Context, msg *telegram.Message) (bool, error) {
	p, ok := a.getPending(msg.From.ID)
	if !ok {
		return false, nil
	}
	if p.ChatID != 0 && msg.Chat != nil && p.ChatID != msg.Chat.ID {
		return false, nil
	}
	value := strings.TrimSpace(msg.Text)
	if value == "" {
		return false, nil
	}
	if strings.EqualFold(value, "/cancel") {
		a.clearPending(msg.From.ID)
		a.clearModelDraft(msg.From.ID)
		return true, a.safeReplyHTML(ctx, msg, a.msg().SettingsCancelled, true)
	}

	if p.Kind == pendingGoalObjective {
		a.clearPending(msg.From.ID)
		if a.tg != nil {
			_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
		}
		gc := a.goalCfg()
		st := goalpkg.NewState(value, gc.MaxRounds)
		if err := goalpkg.Save(msg.From.ID, st); err != nil {
			text, markup := a.renderGoalScreen(msg.From.ID)
			text = a.msg().GoalSaveFailed(err.Error()) + "\n\n" + text
			if p.MessageID > 0 && a.tg != nil {
				return true, a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, markup)
			}
			return true, a.safeReplyScreen(ctx, msg, text, markup)
		}
		text, markup := a.renderGoalScreen(msg.From.ID)
		text = a.msg().GoalSet + "\n\n" + text
		if p.MessageID > 0 && a.tg != nil {
			_ = a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, markup)
		} else {
			_ = a.safeReplyScreen(ctx, msg, text, markup)
		}
		return true, a.kickoffGoal(ctx, msg, st)
	}

	if p.Kind == pendingMCPAddServer {
		a.clearPending(msg.From.ID)
		if a.tg != nil {
			_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
		}
		go a.handleMCPAddPending(context.Background(), msg.Chat.ID, p.MessageID, value)
		return true, nil
	}

	if kind, isTimeout := mcpTimeoutKindForPending(p.Kind); isTimeout {
		secs, perr := strconv.Atoi(value)
		var serr error
		if perr != nil {
			serr = fmt.Errorf("timeout harus angka detik (1-%d)", mcp.MaxTimeoutSeconds)
		} else if mgr := a.ensureMCP(); mgr == nil {
			serr = fmt.Errorf("MCP manager not configured")
		} else {
			serr = mgr.SetTimeout(kind, secs)
		}
		if serr != nil {
			// Keep pending so the user can retry (or tap Cancel).
			text, markup := a.renderMCPTimeoutPrompt(p, serr.Error())
			if a.tg != nil {
				_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
				if p.MessageID > 0 {
					return true, a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, markup)
				}
				_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, markup)
				return true, err
			}
			return true, nil
		}
		a.clearPending(msg.From.ID)
		if a.tg != nil {
			_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
		}
		text, markup := a.renderMCPTimeoutsScreen()
		text = "✅ Timeout updated.\n\n" + text
		if a.tg != nil && p.MessageID > 0 {
			return true, a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, markup)
		}
		if a.tg != nil {
			_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, markup)
			return true, err
		}
		return true, nil
	}

	// Model wizard draft steps.
	if handled, err := a.maybeHandleModelDraftInput(ctx, msg, p, value); handled || err != nil {
		return handled, err
	}

	alert := a.applySettingValue(ctx, msg, p.Kind, value, p.Index)
	if alert != "" {
		// keep pending so user can retry; show error
		text, markup := a.renderPendingPrompt(p, alert)
		_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)
		if p.MessageID > 0 {
			return true, a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, markup)
		}
		_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, markup)
		return true, err
	}

	a.clearPending(msg.From.ID)
	_ = a.tg.DeleteMessage(ctx, msg.Chat.ID, msg.MessageID)

	text, markup := a.renderAfterSetting(p)
	text = "✅ " + a.msg().SettingsSaved + "\n\n" + text
	if p.MessageID > 0 {
		return true, a.tg.EditMessageWithMarkup(ctx, msg.Chat.ID, p.MessageID, text, markup)
	}
	_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, markup)
	return true, err
}

func (a *App) applyQuickSetting(ctx context.Context, cb *telegram.CallbackQuery, mutate func(*config.Config) error) string {
	cfg := a.getCfg()
	if cfg == nil {
		return "config not loaded"
	}
	clone := cloneConfigForUpdate(cfg)
	if err := mutate(&clone); err != nil {
		return err.Error()
	}
	if err := a.saveAndReload(&clone); err != nil {
		return err.Error()
	}
	return ""
}

func (a *App) applySettingValue(ctx context.Context, msg *telegram.Message, kind pendingSettingKind, value string, index int) string {
	cfg := a.getCfg()
	if cfg == nil {
		return "config not loaded"
	}
	clone := cloneConfigForUpdate(cfg)

	switch kind {
	case pendingModelBaseURL:
		clone.Model.BaseURL = strings.TrimSpace(value)
	case pendingModelAPIKey:
		clone.Model.APIKey = strings.TrimSpace(value)
	case pendingModelDefault:
		name := strings.TrimSpace(value)
		clone.Model.Default = name
		found := false
		for i := range clone.Model.Models {
			if strings.EqualFold(strings.TrimSpace(clone.Model.Models[i].Name), name) || strings.EqualFold(strings.TrimSpace(clone.Model.Models[i].Model), name) {
				found = true
				break
			}
		}
		if !found && name != "" {
			clone.Model.Models = append(clone.Model.Models, config.ModelEntry{Name: name, Model: name})
		}
		if len(clone.Model.Models) == 0 && name != "" {
			clone.Model.Models = []config.ModelEntry{{Name: name, Model: name}}
		}
	case pendingModelTemperature:
		v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return "temperature harus angka (contoh 0.7)"
		}
		clone.Model.Temperature = &v
	case pendingAllowedUserAdd:
		id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || id == 0 {
			return "user ID harus angka (contoh 123456789)"
		}
		exists := false
		for _, x := range clone.TelegramAllowedUsers {
			if x == id {
				exists = true
				break
			}
		}
		if !exists {
			clone.TelegramAllowedUsers = append(clone.TelegramAllowedUsers, id)
		}
	case pendingTimezone:
		tz := strings.TrimSpace(value)
		if tz == "" {
			return "timezone kosong"
		}
		if _, err := loadLocationForValidation(tz); err != nil {
			return "timezone tidak dikenal (gunakan IANA, contoh Asia/Jakarta)"
		}
		clone.Timezone = tz

	case pendingModelEntryName:
		if index < 0 || index >= len(clone.Model.Models) {
			return "model not found"
		}
		name := strings.TrimSpace(value)
		if name == "" {
			return "name is required"
		}
		for i, e := range clone.Model.Models {
			if i != index && strings.EqualFold(strings.TrimSpace(e.Name), name) {
				return "model name already exists"
			}
		}
		old := clone.Model.Models[index].Name
		clone.Model.Models[index].Name = name
		if strings.TrimSpace(clone.Model.Models[index].Model) == "" {
			clone.Model.Models[index].Model = name
		}
		if strings.EqualFold(strings.TrimSpace(clone.Model.Default), old) {
			clone.Model.Default = name
		}
	case pendingModelEntryModel:
		if index < 0 || index >= len(clone.Model.Models) {
			return "model not found"
		}
		v := strings.TrimSpace(value)
		if v == "" {
			return "model id is required"
		}
		clone.Model.Models[index].Model = v
	case pendingModelEntryBaseURL:
		if index < 0 || index >= len(clone.Model.Models) {
			return "model not found"
		}
		clone.Model.Models[index].BaseURL = strings.TrimSpace(value)
	case pendingModelEntryAPIKey:
		if index < 0 || index >= len(clone.Model.Models) {
			return "model not found"
		}
		clone.Model.Models[index].APIKey = strings.TrimSpace(value)
	case pendingModelEntryContext:
		if index < 0 || index >= len(clone.Model.Models) {
			return "model not found"
		}
		v := strings.TrimSpace(value)
		if v == "" || v == "0" || strings.EqualFold(v, "default") {
			clone.Model.Models[index].ContextWindow = 0
			break
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return "context window must be a positive integer (or 0 to use default)"
		}
		clone.Model.Models[index].ContextWindow = n

	case pendingCompactionCompact:
		// Legacy pending kind name; the field now edits buffer_percent
		// (share of the window kept free before automatic compaction).
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 1 || n > 99 {
			return "buffer_percent must be 1-99"
		}
		if clone.Compaction == nil {
			clone.Compaction = &config.CompactionConfig{}
		}
		f := float64(n)
		clone.Compaction.BufferPercent = &f
		clone.Compaction.CompactAtPercent = 0
	case pendingCompactionKeep:
		// Legacy pending kind name; the field now edits keep_tokens
		// (recent tokens kept verbatim beside the summary).
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 0 || n > 1000000 {
			return "keep_tokens must be 0-1000000"
		}
		if clone.Compaction == nil {
			clone.Compaction = &config.CompactionConfig{}
		}
		clone.Compaction.KeepTokens = &n
		clone.Compaction.KeepPercent = 0

	case pendingAgentMaxIterations:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n <= 0 {
			return "max_iterations must be a positive integer"
		}
		clone.MaxIterations = n
	case pendingAgentLoopDelay:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 1 || n > 60 {
			return "loop_delay_seconds must be 1-60"
		}
		clone.LoopDelaySeconds = n
	case pendingAgentExecMemory:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n < 64 {
			return "exec_memory_mb must be >= 64"
		}
		clone.ExecMemoryMB = n
	case pendingAgentWorkspace:
		v := strings.TrimSpace(value)
		if v == "" {
			return "workspace is required"
		}
		clone.Workspace = v
	case pendingAgentSkillsAllow:
		v := strings.TrimSpace(value)
		if v == "" || strings.EqualFold(v, "(none)") {
			clone.SkillsAllow = nil
		} else {
			parts := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '\n' || r == ';' })
			out := make([]string, 0, len(parts))
			for _, p := range parts {
				p = strings.TrimSpace(p)
				if p != "" {
					out = append(out, p)
				}
			}
			clone.SkillsAllow = out
		}

	case pendingGoalMaxRounds:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n <= 0 || n > config.MaxGoalMaxRounds {
			return fmt.Sprintf("max_rounds must be 1-%d", config.MaxGoalMaxRounds)
		}
		if clone.Goal == nil {
			clone.Goal = &config.GoalConfig{}
		}
		clone.Goal.MaxRounds = n
	case pendingGoalMaxStalls:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n <= 0 {
			return "max_stalls must be > 0"
		}
		if clone.Goal == nil {
			clone.Goal = &config.GoalConfig{}
		}
		clone.Goal.MaxStalls = n
	case pendingGoalModel:
		v := strings.TrimSpace(value)
		if strings.EqualFold(v, "default") || strings.EqualFold(v, "(default)") {
			v = ""
		}
		if clone.Goal == nil {
			clone.Goal = &config.GoalConfig{}
		}
		clone.Goal.Model = v

	case pendingUpdateInterval:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil || n <= 0 {
			return "check_interval_hours must be > 0"
		}
		if clone.Update == nil {
			clone.Update = &config.UpdateConfig{}
		}
		clone.Update.CheckIntervalHours = n
	case pendingUpdateChannel:
		v := strings.TrimSpace(value)
		if v == "" {
			return "channel is required"
		}
		if clone.Update == nil {
			clone.Update = &config.UpdateConfig{}
		}
		clone.Update.Channel = v
	case pendingUpdateRepo:
		v := strings.TrimSpace(value)
		if v == "" {
			return "repo is required"
		}
		if clone.Update == nil {
			clone.Update = &config.UpdateConfig{}
		}
		clone.Update.Repo = v

	case pendingSearchAIModel:
		clone.WebSearch.AIStudio.Model = strings.TrimSpace(value)
	case pendingSearchAIKey:
		clone.WebSearch.AIStudio.APIKey = strings.TrimSpace(value)
	case pendingSearchExaKey:
		clone.WebSearch.Exa.APIKey = strings.TrimSpace(value)
	default:
		return "unknown field"
	}

	if err := a.saveAndReload(&clone); err != nil {
		return err.Error()
	}
	return ""
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func loadLocationForValidation(tz string) (any, error) {
	return time.LoadLocation(tz)
}

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "..." + s[len(s)-4:]
}

// sameMCPRuntimePaths reports whether an MCP manager can survive a config
// reload unchanged (same config dir and workspace for ${WORKSPACE} expansion).
func sameMCPRuntimePaths(a, b *config.Config) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.TrimSpace(a.ConfigDir) == strings.TrimSpace(b.ConfigDir) &&
		strings.TrimSpace(a.Workspace) == strings.TrimSpace(b.Workspace)
}

func (a *App) saveAndReload(next *config.Config) error {
	if next == nil {
		return errors.New("nil config")
	}
	path := strings.TrimSpace(next.ConfigPath)
	if path == "" {
		path = config.ResolvePath("")
		next.ConfigPath = path
	}
	// Validate by marshaling through known structure? We rely on config.Load after write.
	// Build a canonical map using existing JSON tags by marshaling next.
	raw, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	raw = append(raw, '\n')
	raw, err = config.Normalize(raw, config.NormalizeOptions{})
	if err != nil {
		return fmt.Errorf("normalize config: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir config dir: %w", err)
	}
	// backup
	if old, err := os.ReadFile(path); err == nil {
		_ = os.WriteFile(path+".bak", old, 0o600)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename config: %w", err)
	}

	loaded, err := config.LoadFile(path)
	if err != nil {
		// try restore backup
		if bak, rerr := os.ReadFile(path + ".bak"); rerr == nil {
			_ = os.WriteFile(path, bak, 0o600)
		}
		return fmt.Errorf("saved config is invalid: %w", err)
	}

	// Rebuild runtime model/agent.
	var reg *ai.ModelRegistry
	if loaded.ModelConfigured() {
		r, err := ai.NewModelRegistry(loaded, a.httpClient())
		if err != nil {
			// restore backup
			if bak, rerr := os.ReadFile(path + ".bak"); rerr == nil {
				_ = os.WriteFile(path, bak, 0o600)
			}
			return fmt.Errorf("model config invalid: %w", err)
		}
		reg = r
	}

	newAgent := &ai.Agent{Config: loaded, HTTP: a.httpClient(), Telegram: a.tg}
	if reg != nil {
		newAgent.Client = reg.Default()
		newAgent.Models = reg
	}

	// Preserve the live MCP manager across config reloads. Replacing the agent
	// without it silently drops mcp_manage and makes /mcp report "MCP manager
	// not configured". Recreate only when the runtime paths changed.
	var oldMCP *mcp.Manager
	a.mu.Lock()
	oldCfg := a.cfg
	oldAgent := a.agent
	if oldAgent != nil {
		newAgent.ToolsBuild = oldAgent.ToolsBuild
		if oldAgent.MCP != nil && sameMCPRuntimePaths(oldCfg, loaded) {
			newAgent.MCP = oldAgent.MCP
		}
	}
	if newAgent.MCP == nil && loaded != nil {
		newAgent.MCP = mcp.NewManager(mcp.NewStore(loaded.ConfigDir), loaded.Workspace, loaded.ConfigDir)
		if oldAgent != nil && oldAgent.MCP != nil {
			oldMCP = oldAgent.MCP
		}
		created := newAgent.MCP
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_ = created.Refresh(ctx)
		}()
	}
	a.cfg = loaded
	a.agent = newAgent
	a.mu.Unlock()
	if oldMCP != nil {
		_ = oldMCP.Close()
	}

	if a.mem != nil {
		if reg != nil {
			a.mem.Model = reg.Default()
		} else {
			a.mem.Model = nil
		}
		if strings.TrimSpace(loaded.Workspace) != "" && strings.TrimSpace(loaded.Workspace) != strings.TrimSpace(a.mem.Workspace) {
			log.Printf("[settings] workspace changed: %s -> %s (restart recommended for full effect)", a.mem.Workspace, loaded.Workspace)
			a.mem.Workspace = loaded.Workspace
		}
	}

	// If language changed, update bot commands (best effort).
	if oldCfg == nil || oldCfg.Language() != loaded.Language() {
		if a.tg != nil {
			_ = a.tg.SetCommands(context.Background(), loaded.Language())
		}
	}

	log.Printf("[settings] config saved and reloaded from %s (model_configured=%v)", path, loaded.ModelConfigured())
	return nil
}
