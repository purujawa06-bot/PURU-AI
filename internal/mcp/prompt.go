package mcp

import (
	"fmt"
	"strings"
)

// PromptCatalog renders MCP status for the system prompt.
func (m *Manager) PromptCatalog() string {
	if m == nil {
		return ""
	}
	if err := m.ConfigError(); err != nil {
		return fmt.Sprintf("MCP config error: %v. Never edit mcp.json directly; ask the user to run /mcp repair (restores the last good backup) or fix the file themselves.", err)
	}
	statuses := m.Statuses()
	var b strings.Builder
	if len(statuses) == 0 {
		b.WriteString("No MCP servers configured.")
	} else {
		b.WriteString("Configured MCP servers (tools are exposed as mcp__<server>__<tool>):\n")
		for _, s := range statuses {
			fmt.Fprintf(&b, "- %s [%s] enabled=%v connected=%v tools=%d\n", s.Name, s.Transport, s.Enabled, s.Connected, s.ToolCount)
			if s.LastError != "" {
				fmt.Fprintf(&b, "  last_error: %s\n", truncate(s.LastError, 200))
			}
		}
	}
	b.WriteString("\nMCP config: ")
	b.WriteString(m.StorePath())
	fmt.Fprintf(&b, " (managed by mcp_manage; ai_install=%s)\n", m.AIInstallMode())
	b.WriteString("MCP rules:\n")
	b.WriteString("- Never edit mcp.json directly (no write_file/edit_file/append_file/run_shell_command redirection). Use mcp_manage action=add|remove|enable|disable|restart|list|tools|runtimes.\n")
	b.WriteString("- A cancelled or timed-out confirmation applies to that one attempt only. MCP is not disabled: when the user asks again, call mcp_manage again. Do not refuse future MCP work because a previous confirmation was cancelled.\n")
	b.WriteString("- After a successful add, the server's mcp__ tools become available on the next user message; no gateway restart is needed. Use mcp_manage action=tools to inspect them now.\n")
	b.WriteString("- To install an MCP server when the user asks: 1) call mcp_manage action=runtimes to see available launchers, 2) call mcp_manage action=add with name/transport/command/args (or url). Installation may require user confirmation. After install, use the exposed mcp__ tools directly.\n")
	return b.String()
}
