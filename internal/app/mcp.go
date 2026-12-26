package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
)

func (a *App) makeMCPConfirm(chatID int64) func(context.Context, string, string) (bool, error) {
	return func(ctx context.Context, title, detail string) (bool, error) {
		if a == nil || a.tg == nil || chatID == 0 {
			return false, fmt.Errorf("confirmation unavailable")
		}
		id := randomID()
		ch := make(chan bool, 1)
		a.mcpConfirmMu.Lock()
		if a.mcpConfirms == nil {
			a.mcpConfirms = map[string]chan bool{}
		}
		a.mcpConfirms[id] = ch
		a.mcpConfirmMu.Unlock()
		defer func() {
			a.mcpConfirmMu.Lock()
			delete(a.mcpConfirms, id)
			a.mcpConfirmMu.Unlock()
		}()

		detailShow := detail
		if len(detailShow) > 3500 {
			detailShow = detailShow[:3500] + "..."
		}
		msg := fmt.Sprintf("🔌 <b>MCP confirmation</b>\n\n<b>%s</b>\n<pre>%s</pre>\n\nApprove this action? Cancel skips only this attempt; PuruClaw can ask again later.", htmlEscape(title), htmlEscape(detailShow))
		markup := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{
			{Text: "✅ Approve", Data: "mcp:confirm:" + id},
			{Text: "❌ Cancel", Data: "mcp:deny:" + id},
		}}}
		if _, err := a.tg.SendMessageWithMarkup(ctx, chatID, msg, markup); err != nil {
			return false, fmt.Errorf("send confirmation: %w", err)
		}

		timer := time.NewTimer(2 * time.Minute)
		defer timer.Stop()
		select {
		case v := <-ch:
			return v, nil
		case <-timer.C:
			return false, fmt.Errorf("confirmation timed out")
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
}

func (a *App) resolveMCPConfirm(id string, ok bool) bool {
	a.mcpConfirmMu.Lock()
	ch := a.mcpConfirms[id]
	a.mcpConfirmMu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- ok:
	default:
	}
	return true
}

func randomID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ensureMCP lazily wires the MCP manager if a config reload (or a partially
// initialized app) left it nil. Keeps /mcp and mcp_manage usable.
func (a *App) ensureMCP() *mcp.Manager {
	if a == nil || a.agent == nil || a.cfg == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.agent.MCP != nil {
		return a.agent.MCP
	}
	mgr := mcp.NewManager(mcp.NewStore(a.cfg.ConfigDir), a.cfg.Workspace, a.cfg.ConfigDir)
	a.agent.MCP = mgr
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = mgr.Refresh(ctx)
	}()
	return mgr
}

func (a *App) handleMCPCommand(ctx context.Context, msg *telegram.Message) error {
	if a == nil || msg == nil || msg.Chat == nil {
		return nil
	}
	if a.cfg == nil || msg.From == nil || !a.cfg.IsUserAllowed(msg.From.ID) {
		return a.safeReplyHTML(ctx, msg, "Access denied.", true)
	}
	if a.agent == nil || a.ensureMCP() == nil {
		return a.safeReplyHTML(ctx, msg, "MCP manager not configured.", true)
	}
	parts := strings.Fields(strings.TrimSpace(msg.Text))
	// /mcp [list|runtimes|mode|timeout|repair|remove|enable|disable|restart|add ...]
	if len(parts) <= 1 || parts[1] == "list" {
		return a.replyMCPStatus(ctx, msg)
	}
	switch parts[1] {
	case "mode":
		mode := ""
		if len(parts) > 2 {
			mode = parts[2]
		}
		if mode == "" {
			return a.safeReplyHTML(ctx, msg, "MCP ai_install mode: <code>"+htmlEscape(a.agent.MCP.AIInstallMode())+"</code>\nUsage: <code>/mcp mode confirm|auto|off</code>", true)
		}
		if err := a.agent.MCP.SetAIInstallMode(mode); err != nil {
			return a.safeReplyHTML(ctx, msg, "MCP error: "+htmlEscape(err.Error()), true)
		}
		return a.replyMCPStatus(ctx, msg)
	case "timeout":
		// /mcp timeout           -> show current values (menu with buttons)
		// /mcp timeout <connect|call|install> <seconds>
		if len(parts) < 4 {
			text, markup := a.renderMCPTimeoutsScreen()
			return a.safeReplyScreen(ctx, msg, text, markup)
		}
		secs, err := strconv.Atoi(parts[3])
		if err != nil {
			return a.safeReplyHTML(ctx, msg, "MCP error: timeout must be seconds (1-"+strconv.Itoa(mcp.MaxTimeoutSeconds)+")", true)
		}
		if err := a.agent.MCP.SetTimeout(parts[2], secs); err != nil {
			return a.safeReplyHTML(ctx, msg, "MCP error: "+htmlEscape(err.Error()), true)
		}
		text, markup := a.renderMCPTimeoutsScreen()
		return a.safeReplyScreen(ctx, msg, "✅ Timeout updated.\n\n"+text, markup)
	case "repair":
		if err := a.agent.MCP.RestoreBackup(); err != nil {
			return a.safeReplyHTML(ctx, msg, "MCP repair failed: "+htmlEscape(err.Error()), true)
		}
		return a.replyMCPStatus(ctx, msg)
	case "runtimes":
		rt := a.agent.MCP.Runtimes()
		if len(rt) == 0 {
			return a.safeReplyHTML(ctx, msg, "No MCP runtimes found (npx/node/uvx/python/docker).", true)
		}
		var b strings.Builder
		b.WriteString("<b>MCP runtimes</b>\n")
		keys := make([]string, 0, len(rt))
		for k := range rt {
			keys = append(keys, k)
		}
		sortStrings(keys)
		for _, k := range keys {
			b.WriteString("• <code>")
			b.WriteString(htmlEscape(k))
			b.WriteString("</code> = <code>")
			b.WriteString(htmlEscape(rt[k]))
			b.WriteString("</code>\n")
		}
		return a.safeReplyHTML(ctx, msg, b.String(), true)
	case "remove", "enable", "disable", "restart":
		if len(parts) < 3 {
			return a.safeReplyHTML(ctx, msg, "Usage: /mcp "+htmlEscape(parts[1])+" &lt;name&gt;", true)
		}
		name := parts[2]
		var err error
		switch parts[1] {
		case "remove":
			err = a.agent.MCP.RemoveServer(name)
		case "enable":
			_, err = a.agent.MCP.SetEnabled(ctx, name, true)
		case "disable":
			_, err = a.agent.MCP.SetEnabled(ctx, name, false)
		case "restart":
			_, err = a.agent.MCP.Restart(ctx, name)
		}
		if err != nil {
			return a.safeReplyHTML(ctx, msg, "MCP error: "+htmlEscape(err.Error()), true)
		}
		return a.replyMCPStatus(ctx, msg)
	case "add":
		// /mcp add <name> <command> [args...]
		if len(parts) < 4 {
			return a.safeReplyHTML(ctx, msg, "Usage: /mcp add &lt;name&gt; &lt;command&gt; [args...]\nExample: <code>/mcp add filesystem npx -y @modelcontextprotocol/server-filesystem ${WORKSPACE}</code>", true)
		}
		name := parts[2]
		cmd := parts[3]
		var args []string
		if len(parts) > 4 {
			args = parts[4:]
		}
		cfg := mcp.ServerConfig{Transport: "stdio", Command: cmd, Args: args}
		st, err := a.agent.MCP.AddServer(ctx, name, cfg)
		if err != nil {
			// show status anyway (config may be saved with last_error)
			return a.safeReplyHTML(ctx, msg, "MCP add: "+htmlEscape(err.Error())+"\n\n"+htmlEscape(mcpStatusLine(st)), true)
		}
		return a.replyMCPStatus(ctx, msg)
	default:
		return a.safeReplyHTML(ctx, msg, "Usage: /mcp [list|runtimes|mode|timeout|repair|add|remove|enable|disable|restart]", true)
	}
}

func (a *App) replyMCPStatus(ctx context.Context, msg *telegram.Message) error {
	text, markup := a.renderMCPScreen()
	if markup == nil {
		return a.safeReplyHTML(ctx, msg, text, true)
	}
	return a.safeReplyScreen(ctx, msg, text, markup)
}

func (a *App) renderMCPRuntimesScreen() (string, *telegram.InlineKeyboard) {
	m := a.msg()
	if a == nil || a.agent == nil || a.ensureMCP() == nil {
		return m.MenuMCP + "\n\nMCP manager not configured.", &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
	}
	rt := a.agent.MCP.Runtimes()
	var b strings.Builder
	b.WriteString(m.MenuMCP + " — Runtimes\n")
	b.WriteString("────────────────\n")
	if len(rt) == 0 {
		b.WriteString("No MCP runtimes found (npx/node/uvx/python/docker).")
	} else {
		keys := make([]string, 0, len(rt))
		for k := range rt {
			keys = append(keys, k)
		}
		sortStrings(keys)
		for _, k := range keys {
			b.WriteString("• <code>")
			b.WriteString(htmlEscape(k))
			b.WriteString("</code> = <code>")
			b.WriteString(htmlEscape(rt[k]))
			b.WriteString("</code>\n")
		}
	}
	rows := [][]telegram.Button{
		{{Text: m.BtnRefresh, Data: navMCPRuntimes}},
		{{Text: m.BtnBack, Data: navMCP}, {Text: m.BtnClose, Data: navClose}},
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

// mcpTimeoutLabel describes one timeout kind for menu/prompt text.
func mcpTimeoutLabel(kind string) string {
	switch kind {
	case "connect":
		return "Connect (server handshake)"
	case "call":
		return "Call (per tool call)"
	case "install":
		return "Install (first connect on add)"
	default:
		return kind
	}
}

func pendingKindForMCPTimeout(kind string) (pendingSettingKind, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "connect":
		return pendingMCPTimeoutConnect, true
	case "call":
		return pendingMCPTimeoutCall, true
	case "install":
		return pendingMCPTimeoutInstall, true
	default:
		return "", false
	}
}

func mcpTimeoutKindForPending(pk pendingSettingKind) (string, bool) {
	switch pk {
	case pendingMCPTimeoutConnect:
		return "connect", true
	case pendingMCPTimeoutCall:
		return "call", true
	case pendingMCPTimeoutInstall:
		return "install", true
	default:
		return "", false
	}
}

func (a *App) mcpTimeoutSeconds(kind string) int {
	if a == nil || a.agent == nil || a.ensureMCP() == nil {
		return 0
	}
	to := a.agent.MCP.Timeouts()
	switch kind {
	case "connect":
		return to.ConnectTimeoutSeconds
	case "call":
		return to.CallTimeoutSeconds
	case "install":
		return to.InstallTimeoutSeconds
	default:
		return 0
	}
}

func (a *App) renderMCPTimeoutsScreen() (string, *telegram.InlineKeyboard) {
	m := a.msg()
	if a == nil || a.agent == nil || a.ensureMCP() == nil {
		return m.MenuMCP + "\n\nMCP manager not configured.", &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
	}
	to := a.agent.MCP.Timeouts()
	var b strings.Builder
	b.WriteString(m.MenuMCP + " — Timeouts\n")
	b.WriteString("────────────────\n")
	b.WriteString(fmt.Sprintf("🔌 Connect: <code>%ds</code> — next server connect/reconnect\n", to.ConnectTimeoutSeconds))
	b.WriteString(fmt.Sprintf("🛠 Call: <code>%ds</code> — per MCP tool call, applies immediately\n", to.CallTimeoutSeconds))
	b.WriteString(fmt.Sprintf("📦 Install: <code>%ds</code> — floor for the connect window when adding a server\n", to.InstallTimeoutSeconds))
	b.WriteString(fmt.Sprintf("\nRange: 1–%d seconds. Defaults: connect %ds · call %ds · install %ds.\n", mcp.MaxTimeoutSeconds, mcp.DefaultConnectTimeoutSeconds, mcp.DefaultCallTimeoutSeconds, mcp.DefaultInstallTimeoutSeconds))
	b.WriteString("Or use <code>/mcp timeout &lt;connect|call|install&gt; &lt;seconds&gt;</code>.")
	rows := [][]telegram.Button{
		{{Text: fmt.Sprintf("🔌 Connect %ds", to.ConnectTimeoutSeconds), Data: navMCPTimeoutPref + "connect"}},
		{{Text: fmt.Sprintf("🛠 Call %ds", to.CallTimeoutSeconds), Data: navMCPTimeoutPref + "call"}},
		{{Text: fmt.Sprintf("📦 Install %ds", to.InstallTimeoutSeconds), Data: navMCPTimeoutPref + "install"}},
		{{Text: m.BtnBack, Data: navMCP}, {Text: m.BtnClose, Data: navClose}},
	}
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

// renderMCPTimeoutPrompt renders the typed-input prompt for one MCP timeout.
// alert is shown when a previous value was rejected (input stays pending).
func (a *App) renderMCPTimeoutPrompt(p pendingSetting, alert string) (string, *telegram.InlineKeyboard) {
	m := a.msg()
	kind, _ := mcpTimeoutKindForPending(p.Kind)
	current := a.mcpTimeoutSeconds(kind)
	var b strings.Builder
	if alert != "" {
		b.WriteString("⚠️ <code>" + htmlEscape(alert) + "</code>\n\n")
	}
	b.WriteString(m.MenuMCP + " — Timeout: <b>" + htmlEscape(mcpTimeoutLabel(kind)) + "</b>\n")
	b.WriteString(fmt.Sprintf("Current: <code>%ds</code>\n\nSend seconds (1–%d), e.g. <code>120</code>.\nTap Cancel to abort.", current, mcp.MaxTimeoutSeconds))
	markup := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnCancel, Data: navMCPTimeouts}}}}
	return b.String(), markup
}

func (a *App) handleMCPAddPending(ctx context.Context, chatID int64, menuMessageID int64, value string) {
	if a == nil || a.agent == nil || a.ensureMCP() == nil {
		return
	}
	outer := 3 * time.Minute
	if d := a.agent.MCP.Timeouts().InstallTimeout(); d > outer {
		outer = d
	}
	if d := a.agent.MCP.Timeouts().ConnectTimeout(); d > outer {
		outer = d
	}
	ctx, cancel := context.WithTimeout(ctx, outer)
	defer cancel()
	parts := strings.Fields(strings.TrimSpace(value))
	if len(parts) < 2 {
		text := a.msg().MenuMCP + "\n\n⚠️ Format: <code>&lt;name&gt; &lt;command&gt; [args...]</code>\nExample: <code>filesystem npx -y @modelcontextprotocol/server-filesystem ${WORKSPACE}</code>"
		markup := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: a.msg().BtnBack, Data: navMCP}, {Text: a.msg().BtnClose, Data: navClose}}}}
		if a.tg != nil && menuMessageID > 0 {
			_ = a.tg.EditMessageWithMarkup(ctx, chatID, menuMessageID, text, markup)
		}
		return
	}
	name := parts[0]
	cmd := parts[1]
	var args []string
	if len(parts) > 2 {
		args = parts[2:]
	}
	cfg := mcp.ServerConfig{Transport: "stdio", Command: cmd, Args: args}
	_, err := a.agent.MCP.AddServer(ctx, name, cfg)
	text, markup := a.renderMCPScreen()
	if err != nil {
		text = a.msg().MenuMCP + "\n\n⚠️ <b>Add failed:</b> <code>" + htmlEscape(err.Error()) + "</code>\n\n" + strings.TrimPrefix(text, a.msg().MenuMCP+"\n")
	}
	if a.tg != nil && menuMessageID > 0 {
		editCtx, editCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer editCancel()
		_ = a.tg.EditMessageWithMarkup(editCtx, chatID, menuMessageID, text, markup)
	}
}

func (a *App) runMCPNavAction(chatID int64, messageID int64, name, action string) {
	if a == nil || a.agent == nil || a.ensureMCP() == nil || a.tg == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var err error
	switch action {
	case "toggle":
		statuses := a.agent.MCP.Statuses()
		enabled := false
		found := false
		for _, s := range statuses {
			if s.Name == name {
				enabled = s.Enabled
				found = true
				break
			}
		}
		if !found {
			err = fmt.Errorf("server not found: %s", name)
		} else {
			_, err = a.agent.MCP.SetEnabled(ctx, name, !enabled)
		}
	case "restart":
		_, err = a.agent.MCP.Restart(ctx, name)
	case "remove":
		err = a.agent.MCP.RemoveServer(name)
	default:
		err = fmt.Errorf("unknown action")
	}
	text, markup := a.renderMCPScreen()
	if err != nil {
		text = a.msg().MenuMCP + "\n\n⚠️ <b>Error:</b> <code>" + htmlEscape(err.Error()) + "</code>\n\n" + strings.TrimPrefix(text, a.msg().MenuMCP+"\n")
	}
	if messageID > 0 {
		editCtx, editCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer editCancel()
		_ = a.tg.EditMessageWithMarkup(editCtx, chatID, messageID, text, markup)
	}
}

func (a *App) renderMCPScreen() (string, *telegram.InlineKeyboard) {
	m := a.msg()
	if a == nil || a.agent == nil || a.ensureMCP() == nil {
		return m.MenuMCP + "\n\nMCP manager not configured.", &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
	}
	statuses := a.agent.MCP.Statuses()
	var b strings.Builder
	b.WriteString(m.MenuMCP + "\n")
	b.WriteString("────────────────\n")
	cfgErr := a.agent.MCP.ConfigError()
	if cfgErr != nil {
		b.WriteString("⚠️ <b>mcp.json error:</b> <code>" + htmlEscape(truncPreview(cfgErr.Error())) + "</code>\n")
		b.WriteString("Restore the last good config with <code>/mcp repair</code>.\n\n")
	}
	b.WriteString("ai_install: <code>" + htmlEscape(a.agent.MCP.AIInstallMode()) + "</code> — <code>/mcp mode confirm|auto|off</code>\n")
	to := a.agent.MCP.Timeouts()
	b.WriteString(fmt.Sprintf("⏱ timeouts: connect <code>%ds</code> · call <code>%ds</code> · install <code>%ds</code>\n", to.ConnectTimeoutSeconds, to.CallTimeoutSeconds, to.InstallTimeoutSeconds))
	b.WriteString("────────────────\n")
	if len(statuses) == 0 {
		b.WriteString("No MCP servers configured.\n")
		b.WriteString("Add one with <code>/mcp add &lt;name&gt; &lt;command&gt; [args...]</code>.")
	} else {
		for i, s := range statuses {
			if i >= 8 {
				b.WriteString(fmt.Sprintf("\n<i>... +%d more</i>", len(statuses)-8))
				break
			}
			b.WriteString(mcpStatusLine(s))
			b.WriteString("\n")
		}
	}
	var rows [][]telegram.Button
	limit := len(statuses)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		s := statuses[i]
		name := s.Name
		label := name
		if len([]rune(label)) > 12 {
			label = string([]rune(label)[:12]) + "…"
		}
		toggle := "⏸ " + label
		toggleData := navMCPTogglePref + name
		if !s.Enabled {
			toggle = "▶️ " + label
		}
		rows = append(rows, []telegram.Button{
			{Text: toggle, Data: toggleData},
			{Text: "🔄 " + label, Data: navMCPRestartPref + name},
			{Text: "🗑 " + label, Data: navMCPRmPref + name},
		})
	}
	rows = append(rows, []telegram.Button{{Text: "➕ Add server", Data: navMCPAdd}, {Text: "🧰 Runtimes", Data: navMCPRuntimes}})
	rows = append(rows, []telegram.Button{{Text: "⏱ Timeouts", Data: navMCPTimeouts}, {Text: m.BtnRefresh, Data: navMCP}})
	rows = append(rows, a.navBackHomeRow())
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func mcpStatusLine(s mcp.ServerStatus) string {
	state := "disabled"
	if s.Enabled {
		if s.Connected {
			state = "connected"
		} else if s.LastError != "" {
			state = "error"
		} else {
			state = "enabled"
		}
	}
	line := fmt.Sprintf("• <b>%s</b> [%s] %s tools=%d", htmlEscape(s.Name), htmlEscape(s.Transport), state, s.ToolCount)
	if s.Command != "" {
		line += "\n  <code>" + htmlEscape(s.Command) + "</code>"
	}
	if s.URL != "" {
		line += "\n  <code>" + htmlEscape(s.URL) + "</code>"
	}
	if s.LastError != "" {
		line += "\n  err: <code>" + htmlEscape(truncPreview(s.LastError)) + "</code>"
	}
	return line
}

func sortStrings(s []string) {
	for i := 0; i < len(s); i++ {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}
