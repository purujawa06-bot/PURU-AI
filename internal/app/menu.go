package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	goalpkg "github.com/purujawa06-bot/PURU-AI/internal/goal"
	"github.com/purujawa06-bot/PURU-AI/internal/i18n"
	profpkg "github.com/purujawa06-bot/PURU-AI/internal/profile"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

const (
	navHome           = "nav:home"
	navClose          = "nav:close"
	navModel          = "nav:model"
	navModelReset     = "nav:model:reset"
	navModelSetPref   = "nav:model:set:"
	navGoal           = "nav:goal"
	navGoalNew        = "nav:goal:new"
	navGoalPause      = "nav:goal:pause"
	navGoalResume     = "nav:goal:resume"
	navGoalClear      = "nav:goal:clear"
	navSched          = "nav:sched"
	navSchedNew       = "nav:sched:new"
	navSchedTogglePr  = "nav:sched:toggle:"
	navSchedRmPref    = "nav:sched:rm:"
	navSchedRmOkPref  = "nav:sched:rmok:"
	navSkills         = "nav:skills"
	navToken          = "nav:token"
	navMCP            = "nav:mcp"
	navMCPAdd         = "nav:mcp:add"
	navMCPRuntimes    = "nav:mcp:runtimes"
	navMCPTogglePref  = "nav:mcp:toggle:"
	navMCPRestartPref = "nav:mcp:restart:"
	navMCPRmPref      = "nav:mcp:rm:"
	navMCPRmOkPref    = "nav:mcp:rmok:"
	navMCPTimeouts    = "nav:mcp:timeouts"
	navMCPTimeoutPref = "nav:mcp:timeout:"
	navClear          = "nav:clear"
	navClearYes       = "nav:clear:yes"
	navStop           = "nav:stop"
	navInit           = "nav:init"
	initCancel        = "init:cancel"
	navSettings       = "nav:settings"
	navCancel         = "nav:cancel"
)

func (a *App) navBackHomeRow() []telegram.Button {
	m := a.msg()
	return []telegram.Button{{Text: m.BtnBack, Data: navHome}, {Text: m.BtnClose, Data: navClose}}
}

func (a *App) renderHome(userID, chatID int64) (string, *telegram.InlineKeyboard) {
	cfg := a.getCfg()
	m := a.msg()

	modelStatus := m.MenuNoModel
	if cfg != nil && cfg.ModelConfigured() {
		name := loadModelName(userID)
		if strings.TrimSpace(name) == "" {
			if a.agent != nil && a.agent.Models != nil {
				name = a.agent.Models.DefaultName()
			} else {
				name = strings.TrimSpace(cfg.Model.Default)
			}
		}
		modelStatus = "✅ " + name
	}

	goalStatus := m.MenuGoalNoneShort
	if st := loadGoalState(userID); st != nil && strings.TrimSpace(st.Objective) != "" {
		obj := strings.TrimSpace(st.Objective)
		if len([]rune(obj)) > 40 {
			obj = string([]rune(obj)[:40]) + "…"
		}
		goalStatus = st.Status + " — " + obj
	}

	schedStatus := "0"
	if store := a.ScheduleStore(); store != nil {
		if jobs, err := store.List(chatID); err == nil {
			schedStatus = strconv.Itoa(len(jobs))
		}
	}

	skillStatus := "0"
	if cfg != nil && strings.TrimSpace(cfg.Workspace) != "" {
		skills := workspace.FilterSkills(workspace.ListSkills(cfg.Workspace), cfg.SkillsPolicy())
		skillStatus = strconv.Itoa(len(skills))
	}

	mcpStatus := "-"
	if a.agent != nil && a.agent.MCP != nil {
		n := 0
		for _, s := range a.agent.MCP.Statuses() {
			if s.Enabled {
				n++
			}
		}
		mcpStatus = strconv.Itoa(n)
	}

	tokenStatus := "-"
	if cfg != nil && a.hist != nil {
		modelName := loadModelName(userID)
		used := a.requestTokens(userID, a.hist.Get(userID), "")
		limit := cfg.EffectiveHistoryTokenBudgetFor(modelName)
		if limit <= 0 {
			limit = config.DefaultAssumedContextWindow * config.DefaultCompactAtPercent / 100
		}
		pct := float64(used) / float64(limit) * 100
		tokenStatus = fmtPct(pct) + " (" + fmtInt(used) + "/" + fmtInt(limit) + ")"
	}

	coreV, _, _, _, _ := a.versionInfo()
	verLabel := strings.TrimSpace(coreV)
	if verLabel == "" {
		verLabel = "dev"
	}

	filled, total := a.profileProgressForUser(userID)
	profileStatus := fmt.Sprintf("%d/%d", filled, total)
	if profileComplete(filled, total) {
		profileStatus += " ✅"
	}

	var b strings.Builder
	b.WriteString(m.MenuTitle + "\n")
	b.WriteString("────────────────\n")
	b.WriteString("🤖 Model: <code>" + htmlEscape(modelStatus) + "</code>\n")
	b.WriteString("🎯 Goal: <code>" + htmlEscape(goalStatus) + "</code>\n")
	b.WriteString("⏰ Sched: <code>" + htmlEscape(schedStatus) + "</code>\n")
	b.WriteString("🧩 Skills: <code>" + htmlEscape(skillStatus) + "</code>\n")
	b.WriteString("📊 Token: <code>" + htmlEscape(tokenStatus) + "</code>\n")
	b.WriteString("🔌 MCP: <code>" + htmlEscape(mcpStatus) + "</code>\n")
	b.WriteString("🧾 Profile: <code>" + htmlEscape(profileStatus) + "</code>\n")
	b.WriteString("⬆️ Version: <code>" + htmlEscape(verLabel) + "</code>\n")
	b.WriteString("────────────────\n")
	b.WriteString(m.MenuHomeHint)
	if cfg != nil && !cfg.ModelConfigured() {
		b.WriteString("\n\n" + m.ModelNotReady)
	}

	updateBtn := m.BtnUpdate
	if ok, latest := a.updateAvailable(); ok && strings.TrimSpace(latest) != "" {
		updateBtn = m.BtnUpdate + " " + latest
	}

	rows := [][]telegram.Button{
		{{Text: m.BtnModel, Data: navModel}, {Text: m.BtnGoal, Data: navGoal}},
		{{Text: m.BtnSched, Data: navSched}, {Text: m.BtnSkills, Data: navSkills}},
		{{Text: m.BtnToken, Data: navToken}, {Text: m.BtnMCP, Data: navMCP}},
		{{Text: m.BtnOpenSettings, Data: navSettings}, {Text: m.BtnClear, Data: navClear}},
		{{Text: m.BtnStop, Data: navStop}},
	}
	if !profileComplete(filled, total) {
		rows = append(rows, []telegram.Button{{Text: m.BtnInit + " " + fmt.Sprintf("%d/%d", filled, total), Data: navInit}})
	}
	rows = append(rows, []telegram.Button{{Text: updateBtn, Data: navUpdate}})
	rows = append(rows, []telegram.Button{{Text: m.BtnClose, Data: navClose}})
	kb := &telegram.InlineKeyboard{Rows: rows}
	return b.String(), kb
}

func (a *App) renderModelScreen(userID int64) (string, *telegram.InlineKeyboard) {
	m := a.msg()
	var rows [][]telegram.Button
	if a.agent == nil || a.agent.Models == nil {
		text := m.MenuModel + "\n\n" + m.ModelNotConfigured
		rows = append(rows, []telegram.Button{{Text: m.BtnOpenSettings, Data: navSettings}})
		rows = append(rows, a.navBackHomeRow())
		return text, &telegram.InlineKeyboard{Rows: rows}
	}
	modelReg := a.agent.Models
	current := loadModelName(userID)
	if strings.TrimSpace(current) == "" {
		current = modelReg.DefaultName()
	}
	var b strings.Builder
	b.WriteString(m.MenuModel + "\n")
	b.WriteString("────────────────\n")
	b.WriteString("Current: <code>" + htmlEscape(current) + "</code>\n")
	if cfg := a.getCfg(); cfg != nil {
		cw, assumed := cfg.EffectiveContextWindowFor(current)
		cs := cfg.CompactionSettings()
		cwLabel := fmtInt(cw)
		if assumed {
			cwLabel += " (assumed)"
		}
		b.WriteString("Context: <code>" + htmlEscape(cwLabel) + "</code> | Compact: <code>buffer " + strconv.FormatFloat(cs.BufferPercent, 'f', -1, 64) + "%/keep " + fmtInt(cfg.EffectiveRecentTailBudgetFor(current)) + " tok</code>\n")
	}
	b.WriteString("\n")
	infos := modelReg.Info()
	for i, mi := range infos {
		marker := ""
		if strings.EqualFold(mi.Name, current) {
			marker = "✅ "
		}
		label := marker + mi.Name
		if len([]rune(label)) > 32 {
			label = string([]rune(label)[:32]) + "…"
		}
		rows = append(rows, []telegram.Button{{Text: label, Data: navModelSetPref + strconv.Itoa(i)}})
	}
	rows = append(rows, []telegram.Button{{Text: "⚙️ Manage models", Data: stModelList}, {Text: "🧠 Context", Data: stModelCtx}})
	rows = append(rows, []telegram.Button{{Text: m.MenuModelReset, Data: navModelReset}, {Text: m.BtnRefresh, Data: navModel}})
	rows = append(rows, []telegram.Button{{Text: m.BtnBack, Data: navHome}, {Text: m.BtnOpenSettings, Data: navSettings}, {Text: m.BtnClose, Data: navClose}})
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderGoalScreen(userID int64) (string, *telegram.InlineKeyboard) {
	m := a.msg()
	gc := a.goalCfg()
	st := loadGoalState(userID)
	var b strings.Builder
	b.WriteString(m.MenuGoal + "\n")
	b.WriteString("────────────────\n")
	if st == nil || strings.TrimSpace(st.Objective) == "" {
		b.WriteString(m.MenuGoalNoneShort)
		rows := [][]telegram.Button{
			{{Text: "🎯 Set goal", Data: navGoalNew}},
			{{Text: m.BtnRefresh, Data: navGoal}},
			a.navBackHomeRow(),
		}
		if !gc.GoalEnabled() {
			b.WriteString("\n\n<i>" + htmlEscape(m.GoalDisabled) + "</i>")
		}
		return b.String(), &telegram.InlineKeyboard{Rows: rows}
	}
	b.WriteString("<b>Status:</b> <code>" + htmlEscape(st.Status) + "</code>\n")
	b.WriteString("<b>Rounds:</b> <code>" + strconv.Itoa(st.Rounds) + "/" + strconv.Itoa(st.MaxRounds) + "</code>\n")
	if strings.TrimSpace(st.Reason) != "" {
		b.WriteString("<b>Reason:</b> " + htmlEscape(truncRunes(st.Reason, 120)) + "\n")
	}
	b.WriteString("\n<b>Objective</b>\n" + htmlEscape(st.Objective))

	var rows [][]telegram.Button
	switch st.Status {
	case goalpkg.StatusActive:
		rows = append(rows, []telegram.Button{{Text: "⏸ Pause", Data: navGoalPause}, {Text: "🧹 Clear", Data: navGoalClear}})
	case goalpkg.StatusPaused, goalpkg.StatusBlocked:
		rows = append(rows, []telegram.Button{{Text: "▶️ Resume", Data: navGoalResume}, {Text: "🧹 Clear", Data: navGoalClear}})
	default:
		rows = append(rows, []telegram.Button{{Text: "🧹 Clear", Data: navGoalClear}})
	}
	rows = append(rows, []telegram.Button{{Text: "🎯 Set new", Data: navGoalNew}, {Text: m.BtnRefresh, Data: navGoal}})
	rows = append(rows, a.navBackHomeRow())
	if !gc.GoalEnabled() {
		b.WriteString("\n\n<i>" + htmlEscape(m.GoalDisabled) + "</i>")
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func truncRunes(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func (a *App) renderSchedScreen(chatID int64) (string, *telegram.InlineKeyboard) {
	m := a.msg()
	store := a.ScheduleStore()
	if store == nil {
		return m.MenuSched + "\n\n" + m.SchedUnavailable("workspace not configured"), &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
	}
	jobs, err := store.List(chatID)
	if err != nil {
		return m.MenuSched + "\n\n" + m.SchedListFail(err.Error()), &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
	}
	var b strings.Builder
	b.WriteString(m.MenuSched + "\n")
	b.WriteString("────────────────\n")
	if len(jobs) == 0 {
		b.WriteString(m.SchedNone)
	} else {
		for i, j := range jobs {
			if i >= 8 {
				b.WriteString(fmt.Sprintf("\n<i>... +%d more</i>", len(jobs)-8))
				break
			}
			status := "✅"
			if !j.Enabled {
				status = "⏸"
			}
			name := strings.TrimSpace(j.Name)
			if name == "" {
				name = j.ID
			}
			b.WriteString(status + " <b>" + htmlEscape(name) + "</b>\n")
			b.WriteString("   <code>" + htmlEscape(j.Describe()) + "</code>\n")
		}
	}
	var rows [][]telegram.Button
	limit := len(jobs)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		j := jobs[i]
		toggleLabel := m.MenuSchedToggleOff
		if !j.Enabled {
			toggleLabel = m.MenuSchedToggleOn
		}
		name := strings.TrimSpace(j.Name)
		if name == "" {
			name = j.ID
		}
		if len([]rune(name)) > 14 {
			name = string([]rune(name)[:14]) + "…"
		}
		rows = append(rows, []telegram.Button{
			{Text: toggleLabel + " " + name, Data: navSchedTogglePr + j.ID},
			{Text: m.MenuSchedDeleteBtn, Data: navSchedRmPref + j.ID},
		})
	}
	rows = append(rows, []telegram.Button{{Text: m.BtnRefresh, Data: navSched}})
	rows = append(rows, a.navBackHomeRow())
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderSkillsScreen() (string, *telegram.InlineKeyboard) {
	m := a.msg()
	cfg := a.getCfg()
	ws := ""
	if cfg != nil {
		ws = cfg.Workspace
	}
	var b strings.Builder
	b.WriteString(m.MenuSkills + "\n")
	b.WriteString("────────────────\n")
	if strings.TrimSpace(ws) == "" {
		b.WriteString(m.SkillsUnavailable("workspace not configured"))
	} else {
		installed := workspace.FilterSkills(workspace.ListSkills(ws), cfg.SkillsPolicy())
		if len(installed) == 0 {
			b.WriteString(m.SkillsNone)
		} else {
			b.WriteString(fmt.Sprintf("%d installed\n\n", len(installed)))
			for i, sk := range installed {
				if i >= 20 {
					b.WriteString(fmt.Sprintf("<i>... +%d more</i>\n", len(installed)-20))
					break
				}
				desc := strings.TrimSpace(sk.Description)
				if len([]rune(desc)) > 80 {
					desc = string([]rune(desc)[:80]) + "…"
				}
				b.WriteString("• <code>" + htmlEscape(sk.Name) + "</code>")
				if desc != "" {
					b.WriteString(" — " + htmlEscape(desc))
				}
				b.WriteString("\n")
			}
		}
	}
	rows := [][]telegram.Button{
		{{Text: m.BtnRefresh, Data: navSkills}},
		a.navBackHomeRow(),
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderTokenScreen(userID int64) (string, *telegram.InlineKeyboard) {
	m := a.msg()
	cfg := a.getCfg()
	if cfg == nil || a.hist == nil {
		return m.MenuToken + "\n\n-", &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
	}
	modelName := loadModelName(userID)
	used := a.requestTokens(userID, a.hist.Get(userID), "")
	limit := cfg.EffectiveHistoryTokenBudgetFor(modelName)
	window, assumed := cfg.EffectiveContextWindowFor(modelName)
	compactAt, keep := cfg.CompactionPercents()
	keepBudget := cfg.EffectiveRecentTailBudgetFor(modelName)
	if window > 0 && keepBudget > 0 {
		keep = keepBudget * 100 / window
	}
	var text string
	if limit <= 0 {
		text = m.TokenNoAutoLimit + "\n" + m.TokenWindow(fmtInt(window), assumed) + "\n" + m.TokenUsage(fmtInt(used), "-", "-", "-")
	} else {
		text = tokenInfo(m, used, limit, window, assumed, compactAt, keep, keepBudget)
	}
	rows := [][]telegram.Button{
		{{Text: m.BtnRefresh, Data: navToken}, {Text: "🧠 Compaction", Data: stModelCtx}},
		a.navBackHomeRow(),
	}
	return text, &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) renderClearConfirm() (string, *telegram.InlineKeyboard) {
	m := a.msg()
	return m.MenuClearConfirm, &telegram.InlineKeyboard{Rows: [][]telegram.Button{
		{{Text: m.MenuClearYes, Data: navClearYes}, {Text: m.BtnCancel, Data: navHome}},
		a.navBackHomeRow(),
	}}
}

func isNotModifiedErr(err error) bool {
	if err == nil {
		return false
	}
	var te *telegram.TelegramError
	if errors.As(err, &te) {
		return te.Code == 400 && strings.Contains(strings.ToLower(te.Message), "message is not modified")
	}
	return strings.Contains(strings.ToLower(err.Error()), "message is not modified")
}

func (a *App) editNav(ctx context.Context, cb *telegram.CallbackQuery, text string, markup *telegram.InlineKeyboard) error {
	if a == nil || a.tg == nil || cb == nil || cb.Chat == nil {
		return nil
	}
	if cb.MessageID > 0 {
		err := a.tg.EditMessageWithMarkup(ctx, cb.Chat.ID, cb.MessageID, text, markup)
		if isNotModifiedErr(err) {
			return nil
		}
		if err != nil {
			// fallback: send new message
			_, sendErr := a.tg.SendMessageWithMarkup(ctx, cb.Chat.ID, text, markup)
			return sendErr
		}
		return nil
	}
	_, err := a.tg.SendMessageWithMarkup(ctx, cb.Chat.ID, text, markup)
	return err
}

func (a *App) handleNavCallback(ctx context.Context, cb *telegram.CallbackQuery, data string) (bool, error) {
	if !strings.HasPrefix(data, "nav:") {
		return false, nil
	}
	m := a.msg()
	chatID := cb.Chat.ID
	userID := cb.From.ID
	// Most nav actions are allowed in groups; settings is private-only.
	if data == navSettings {
		if isGroupChat(cb.Chat.Type) {
			_ = a.tg.AnswerCallback(ctx, cb.ID, m.MenuPrivateOnly, true)
			return true, nil
		}
		text, markup := a.renderSettingsMenu()
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		return true, a.editNav(ctx, cb, text, markup)
	}

	var (
		text   string
		markup *telegram.InlineKeyboard
		alert  string
	)

	switch {
	case data == navHome:
		a.clearPending(userID)
		a.clearModelDraft(userID)
		text, markup = a.renderHome(userID, chatID)
	case data == navClose:
		a.clearPending(userID)
		a.clearModelDraft(userID)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		if cb.MessageID > 0 {
			_ = a.tg.EditMessageWithMarkup(ctx, chatID, cb.MessageID, m.MenuClosed, nil)
		}
		return true, nil
	case data == navModel:
		text, markup = a.renderModelScreen(userID)
	case data == navModelReset:
		if err := clearModelName(userID); err != nil {
			alert = err.Error()
		} else {
			def := ""
			if a.agent != nil && a.agent.Models != nil {
				def = a.agent.Models.DefaultName()
			}
			alert = stripHTMLTags(m.ModelReset(def))
		}
		text, markup = a.renderModelScreen(userID)
	case strings.HasPrefix(data, navModelSetPref):
		idxStr := strings.TrimPrefix(data, navModelSetPref)
		idx, err := strconv.Atoi(idxStr)
		if err != nil || a.agent == nil || a.agent.Models == nil {
			alert = m.MenuModelUnknown
			text, markup = a.renderModelScreen(userID)
			break
		}
		infos := a.agent.Models.Info()
		if idx < 0 || idx >= len(infos) {
			alert = m.MenuModelUnknown
			text, markup = a.renderModelScreen(userID)
			break
		}
		name := infos[idx].Name
		if err := saveModelName(userID, name); err != nil {
			alert = err.Error()
		} else {
			alert = stripHTMLTags(m.ModelSet(name))
		}
		text, markup = a.renderModelScreen(userID)
	case data == navGoal:
		text, markup = a.renderGoalScreen(userID)
	case data == navGoalNew:
		if isGroupChat(cb.Chat.Type) {
			_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
			text = m.MenuGoal + "\n\n" + m.MenuGoalAskGroup
			markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
			return true, a.editNav(ctx, cb, text, markup)
		}
		a.setPending(userID, pendingSetting{Kind: pendingGoalObjective, ChatID: chatID, MessageID: cb.MessageID})
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		text = m.MenuGoalAsk
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnCancel, Data: navHome}}}}
		return true, a.editNav(ctx, cb, text, markup)
	case data == navGoalPause:
		alert = a.pauseGoal(userID, m)
		text, markup = a.renderGoalScreen(userID)
	case data == navGoalResume:
		// resume needs to kickoff in background; do it via helper.
		resumed, alertMsg, st := a.resumeGoal(userID, m)
		alert = alertMsg
		if resumed && st != nil {
			_ = a.tg.AnswerCallback(ctx, cb.ID, alert, alert != "")
			text, markup = a.renderGoalScreen(userID)
			_ = a.editNav(ctx, cb, text, markup)
			// kickoff in background using a synthetic message
			msg := &telegram.Message{From: cb.From, Chat: cb.Chat}
			go func() { _ = a.kickoffGoal(context.Background(), msg, st) }()
			return true, nil
		}
		text, markup = a.renderGoalScreen(userID)
	case data == navGoalClear:
		_ = goalpkg.Clear(userID)
		alert = stripHTMLTags(m.GoalCleared)
		text, markup = a.renderGoalScreen(userID)
	case data == navSched:
		text, markup = a.renderSchedScreen(chatID)
	case data == navSchedNew:
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		text = m.MenuSched + "\n\n" + m.SchedNone
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
		return true, a.editNav(ctx, cb, text, markup)
	case strings.HasPrefix(data, navSchedTogglePr):
		id := strings.TrimPrefix(data, navSchedTogglePr)
		alert = a.toggleSched(chatID, id)
		text, markup = a.renderSchedScreen(chatID)
	case strings.HasPrefix(data, navSchedRmOkPref):
		id := strings.TrimPrefix(data, navSchedRmOkPref)
		alert = a.deleteSched(chatID, id)
		text, markup = a.renderSchedScreen(chatID)
	case strings.HasPrefix(data, navSchedRmPref):
		id := strings.TrimPrefix(data, navSchedRmPref)
		store := a.ScheduleStore()
		if store == nil {
			alert = m.SchedUnavailable("workspace not configured")
			text, markup = a.renderSchedScreen(chatID)
			break
		}
		job, err := store.Get(id)
		if err != nil || (job.ChatID != 0 && job.ChatID != chatID) {
			alert = m.MenuSchedNotFound
			text, markup = a.renderSchedScreen(chatID)
			break
		}
		name := strings.TrimSpace(job.Name)
		if name == "" {
			name = job.ID
		}
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		text = m.MenuSchedConfirmDelete(name)
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{
			{{Text: m.MenuSchedDeleteYes, Data: navSchedRmOkPref + id}, {Text: m.BtnCancel, Data: navSched}},
			{{Text: m.BtnBack, Data: navSched}},
		}}
		return true, a.editNav(ctx, cb, text, markup)
	case data == navSkills:
		text, markup = a.renderSkillsScreen()
	case data == navToken:
		text, markup = a.renderTokenScreen(userID)
	case data == navMCP:
		// Going back to the MCP list abandons any in-progress MCP-add input,
		// so the Cancel button on that prompt actually cancels.
		a.clearPending(userID)
		a.clearModelDraft(userID)
		text, markup = a.renderMCPScreen()
	case data == navMCPRuntimes:
		text, markup = a.renderMCPRuntimesScreen()
	case data == navMCPTimeouts:
		// Like navMCP: going back abandons any in-progress timeout input,
		// so the Cancel button on that prompt actually cancels.
		a.clearPending(userID)
		a.clearModelDraft(userID)
		text, markup = a.renderMCPTimeoutsScreen()
	case strings.HasPrefix(data, navMCPTimeoutPref):
		kind := strings.TrimPrefix(data, navMCPTimeoutPref)
		pk, ok := pendingKindForMCPTimeout(kind)
		if !ok {
			alert = "Unknown timeout: " + kind
			text, markup = a.renderMCPTimeoutsScreen()
			break
		}
		p := pendingSetting{Kind: pk, ChatID: chatID, MessageID: cb.MessageID}
		a.setPending(userID, p)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		text, markup = a.renderMCPTimeoutPrompt(p, "")
		return true, a.editNav(ctx, cb, text, markup)
	case data == navMCPAdd:
		if isGroupChat(cb.Chat.Type) {
			_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
			text = m.MenuMCP + "\n\nUse <code>/mcp add &lt;name&gt; &lt;command&gt; [args...]</code> in this group."
			markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
			return true, a.editNav(ctx, cb, text, markup)
		}
		a.setPending(userID, pendingSetting{Kind: pendingMCPAddServer, ChatID: chatID, MessageID: cb.MessageID})
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		text = m.MenuMCP + "\n\nSend: <code>&lt;name&gt; &lt;command&gt; [args...]</code>\nExample: <code>filesystem npx -y @modelcontextprotocol/server-filesystem ${WORKSPACE}</code>\n\nTap Cancel to abort."
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnCancel, Data: navMCP}}}}
		return true, a.editNav(ctx, cb, text, markup)
	case strings.HasPrefix(data, navMCPTogglePref):
		name := strings.TrimPrefix(data, navMCPTogglePref)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "Working...", false)
		go a.runMCPNavAction(chatID, cb.MessageID, name, "toggle")
		return true, nil
	case strings.HasPrefix(data, navMCPRestartPref):
		name := strings.TrimPrefix(data, navMCPRestartPref)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "Restarting...", false)
		go a.runMCPNavAction(chatID, cb.MessageID, name, "restart")
		return true, nil
	case strings.HasPrefix(data, navMCPRmOkPref):
		name := strings.TrimPrefix(data, navMCPRmOkPref)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "Removing...", false)
		go a.runMCPNavAction(chatID, cb.MessageID, name, "remove")
		return true, nil
	case strings.HasPrefix(data, navMCPRmPref):
		name := strings.TrimPrefix(data, navMCPRmPref)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		text = m.MenuMCP + "\n\n🗑 <b>Remove MCP server?</b>\n<code>" + htmlEscape(name) + "</code>"
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{
			{{Text: "✅ Yes, remove", Data: navMCPRmOkPref + name}, {Text: m.BtnCancel, Data: navMCP}},
			{{Text: m.BtnBack, Data: navMCP}},
		}}
		return true, a.editNav(ctx, cb, text, markup)
	case data == navUpdate:
		if !a.isUpdateAllowed(cb.Chat.Type, userID) {
			_ = a.tg.AnswerCallback(ctx, cb.ID, m.MenuPrivateOnly, true)
			return true, nil
		}
		text, markup = a.renderUpdateScreen()
	case data == navUpdateCheck:
		if !a.isUpdateAllowed(cb.Chat.Type, userID) {
			_ = a.tg.AnswerCallback(ctx, cb.ID, m.MenuPrivateOnly, true)
			return true, nil
		}
		_ = a.tg.AnswerCallback(ctx, cb.ID, m.MenuUpdateChecking, false)
		_, _, _ = a.refreshUpdateCheck(ctx)
		text, markup = a.renderUpdateScreen()
		return true, a.editNav(ctx, cb, text, markup)
	case data == navUpdateNow:
		if !a.isUpdateAllowed(cb.Chat.Type, userID) {
			_ = a.tg.AnswerCallback(ctx, cb.ID, m.MenuPrivateOnly, true)
			return true, nil
		}
		_ = a.tg.AnswerCallback(ctx, cb.ID, m.MenuUpdateChecking, false)
		var action string
		text, markup, action = a.handleUpdateNow(ctx, cb)
		_ = a.editNav(ctx, cb, text, markup)
		if action == "restart" {
			go func() {
				// give Telegram a moment to deliver the edited message
				time.Sleep(1500 * time.Millisecond)
				a.requestShutdown("update staged")
			}()
		}
		return true, nil
	case data == navClear:
		text, markup = a.renderClearConfirm()
	case data == navClearYes:
		_ = a.hist.Clear(userID)
		_ = clearGoal(userID)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		text = m.MenuClearDone
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnHome, Data: navHome}, {Text: m.BtnClose, Data: navClose}}}}
		return true, a.editNav(ctx, cb, text, markup)
	case data == navInit:
		if isGroupChat(cb.Chat.Type) {
			_ = a.tg.AnswerCallback(ctx, cb.ID, m.MenuPrivateOnly, true)
			return true, nil
		}
		if cb.Chat == nil || cb.From == nil {
			_ = a.tg.AnswerCallback(ctx, cb.ID, m.SettingsUnknown, true)
			return true, nil
		}
		filled, total := a.profileProgressForUser(userID)
		if profileComplete(filled, total) {
			_ = profpkg.Clear(userID)
			_ = a.tg.AnswerCallback(ctx, cb.ID, m.InitAlreadyComplete, true)
			return true, nil
		}
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		msg := &telegram.Message{From: cb.From, Chat: cb.Chat}
		if err := a.startProfileInit(ctx, msg); err != nil {
			_ = a.safeReplyHTML(ctx, msg, m.MenuActionFailed(err.Error()), false)
		}
		return true, nil
	case data == initCancel:
		_ = profpkg.Clear(userID)
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
		text = m.InitStopped
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnHome, Data: navHome}, {Text: m.BtnClose, Data: navClose}}}}
		return true, a.editNav(ctx, cb, text, markup)
	case data == navStop:
		if a.stopUser(userID) {
			text = m.StopStopped
		} else {
			text = m.StopNone
		}
		markup = &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnHome, Data: navHome}, {Text: m.BtnClose, Data: navClose}}}}
	case data == navCancel:
		a.clearPending(userID)
		a.clearModelDraft(userID)
		text, markup = a.renderHome(userID, chatID)
	default:
		// unknown nav
		_ = a.tg.AnswerCallback(ctx, cb.ID, m.SettingsUnknown, true)
		return true, nil
	}

	if alert != "" {
		_ = a.tg.AnswerCallback(ctx, cb.ID, alert, true)
	} else {
		_ = a.tg.AnswerCallback(ctx, cb.ID, "", false)
	}
	return true, a.editNav(ctx, cb, text, markup)
}

func (a *App) pauseGoal(userID int64, m i18n.Messages) string {
	st := loadGoalState(userID)
	if st == nil || st.Status != goalpkg.StatusActive {
		return stripHTMLTags(m.GoalNoActive)
	}
	st.Status = goalpkg.StatusPaused
	st.Reason = m.GoalPausedByUser
	st.UpdatedAt = nowMillis()
	_ = goalpkg.Save(userID, st)
	return stripHTMLTags(m.GoalPaused)
}

func (a *App) resumeGoal(userID int64, m i18n.Messages) (bool, string, *goalpkg.State) {
	st := loadGoalState(userID)
	if st == nil || (st.Status != goalpkg.StatusPaused && st.Status != goalpkg.StatusBlocked) {
		return false, stripHTMLTags(m.GoalNoPaused), nil
	}
	gc := a.goalCfg()
	st.Status = goalpkg.StatusActive
	st.Reason = ""
	st.Stalls = 0
	st.Rounds = 0
	st.MaxRounds = gc.MaxRounds
	st.UpdatedAt = nowMillis()
	if err := goalpkg.Save(userID, st); err != nil {
		return false, err.Error(), nil
	}
	return true, stripHTMLTags(m.GoalResumed), st
}

func (a *App) toggleSched(chatID int64, id string) string {
	store := a.ScheduleStore()
	if store == nil {
		return "schedule unavailable"
	}
	job, err := store.Get(id)
	if err != nil {
		return "job not found"
	}
	if job.ChatID != 0 && job.ChatID != chatID {
		return "job not found"
	}
	updated, err := store.SetEnabled(id, !job.Enabled, nowTime())
	if err != nil {
		return err.Error()
	}
	name := strings.TrimSpace(updated.Name)
	if name == "" {
		name = updated.ID
	}
	if updated.Enabled {
		return "enabled: " + name
	}
	return "paused: " + name
}

func (a *App) deleteSched(chatID int64, id string) string {
	store := a.ScheduleStore()
	if store == nil {
		return "schedule unavailable"
	}
	job, err := store.Get(id)
	if err != nil {
		return "job not found"
	}
	if job.ChatID != 0 && job.ChatID != chatID {
		return "job not found"
	}
	if err := store.Remove(id); err != nil {
		return err.Error()
	}
	return "deleted"
}

func nowTime() time.Time { return time.Now() }
func nowMillis() int64   { return time.Now().UnixMilli() }

func (a *App) safeReplyScreen(ctx context.Context, msg *telegram.Message, text string, markup *telegram.InlineKeyboard) error {
	if a == nil || a.tg == nil || msg == nil || msg.Chat == nil {
		return nil
	}
	_, err := a.tg.SendMessageWithMarkup(ctx, msg.Chat.ID, text, markup)
	return err
}

func (a *App) homeOnlyMarkup() *telegram.InlineKeyboard {
	m := a.msg()
	return &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnHome, Data: navHome}, {Text: m.BtnClose, Data: navClose}}}}
}
