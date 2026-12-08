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
	statuses := m.Statuses()
	if len(statuses) == 0 {
		return "No MCP servers configured."
	}
	var b strings.Builder
	b.WriteString("Configured MCP servers (tools are exposed as mcp__<server>__<tool>):\n")
	for _, s := range statuses {
		fmt.Fprintf(&b, "- %s [%s] enabled=%v connected=%v tools=%d\n", s.Name, s.Transport, s.Enabled, s.Connected, s.ToolCount)
		if s.LastError != "" {
			fmt.Fprintf(&b, "  last_error: %s\n", truncate(s.LastError, 200))
		}
	}
	b.WriteString("\nTo install an MCP server when the user asks: 1) call mcp_manage action=runtimes to see available launchers, 2) call mcp_manage action=add with name/transport/command/args (or url). Installation may require user confirmation. After install, use the exposed mcp__ tools directly.")
	return b.String()
}
