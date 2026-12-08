package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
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
		msg := fmt.Sprintf("🔌 <b>MCP confirmation</b>\n\n<b>%s</b>\n<pre>%s</pre>\n\nApprove this action?", htmlEscape(title), htmlEscape(detailShow))
		markup := &telegram.InlineKeyboard{Rows: [][]telegram.Button{{
			{Text: "✅ Approve", Data: "mcp:confirm:" + id},
			{Text: "❌ Cancel", Data: "mcp:deny:" + id},
		}}}
		if err := a.tg.SendMessage(ctx, chatID, msg, map[string]any{
			"parse_mode":               "HTML",
			"disable_web_page_preview": true,
			"reply_markup":             markup,
		}); err != nil {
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

func (a *App) handleMCPCommand(ctx context.Context, msg *telegram.Message) error {
	if a == nil || msg == nil || msg.Chat == nil {
		return nil
	}
	if a.cfg == nil || msg.From == nil || !a.cfg.IsUserAllowed(msg.From.ID) {
		return a.safeReplyHTML(ctx, msg, a.msg().AccessDenied, true)
	}
	if a.agent == nil || a.agent.MCP == nil {
		return a.safeReplyHTML(ctx, msg, "MCP manager not configured.", true)
	}
	parts := strings.Fields(strings.TrimSpace(msg.Text))
	// /mcp [list|runtimes|remove|enable|disable|restart|add ...]
	if len(parts) <= 1 || parts[1] == "list" {
		return a.replyMCPStatus(ctx, msg)
	}
	switch parts[1] {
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
		return a.safeReplyHTML(ctx, msg, "Usage: /mcp [list|runtimes|add|remove|enable|disable|restart]", true)
	}
}

func (a *App) replyMCPStatus(ctx context.Context, msg *telegram.Message) error {
	statuses := a.agent.MCP.Statuses()
	if len(statuses) == 0 {
		return a.safeReplyHTML(ctx, msg, "<b>MCP servers</b>\n\nNone configured.\n\nAdd one: <code>/mcp add &lt;name&gt; &lt;command&gt; [args...]</code>\nExample: <code>/mcp add filesystem npx -y @modelcontextprotocol/server-filesystem ${WORKSPACE}</code>", true)
	}
	var b strings.Builder
	b.WriteString("<b>MCP servers</b>\n\n")
	for _, s := range statuses {
		b.WriteString(mcpStatusLine(s))
		b.WriteString("\n")
	}
	b.WriteString("\nCommands: /mcp runtimes | /mcp add | /mcp remove | /mcp enable | /mcp disable | /mcp restart")
	return a.safeReplyHTML(ctx, msg, b.String(), true)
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
