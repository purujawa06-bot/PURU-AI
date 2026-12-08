package ai

import (
	"testing"

	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
)

// allParamsDesc + allToolsDesc are the single source of truth.
// BuildTools must serve exactly what is in toolSchemas.
func TestToolSchemaJSONSingleSource(t *testing.T) {
	all, err := loadToolSchemas()
	if err != nil {
		t.Fatalf("load schemas: %v", err)
	}
	tools := BuildTools(testAgent(t.TempDir()), nil)
	for name, tool := range tools {
		e, ok := all[name]
		if !ok {
			t.Errorf("tool %s has no schema", name)
			continue
		}
		if tool.Description != e.Description {
			t.Errorf("tool %s description drift", name)
		}
		if tool.Parameters == nil {
			t.Errorf("tool %s parameters nil", name)
		}
	}
	// Every entry must be consumed by a real tool (no stale entries).
	for name := range all {
		if tools[name] == nil {
			if name == "web_search" || name == "mcp_manage" {
				continue
			}
			t.Errorf("schema %s has no tool", name)
		}
	}
	// Opt-in web_search must also come from schemas when enabled.
	searchAgent := testAgent(t.TempDir())
	searchAgent.Config.WebSearch.AIStudio.Active = true
	searchAgent.Config.WebSearch.AIStudio.Model = "gemini-2.5-flash"
	searchAgent.Config.WebSearch.AIStudio.APIKey = "test-key"
	enabled := BuildTools(searchAgent, nil)
	ws := enabled["web_search"]
	if ws == nil {
		t.Fatalf("web_search missing when enabled")
	}
	if ws.Description != all["web_search"].Description {
		t.Errorf("web_search description drift")
	}

	// mcp_manage is present when an MCP manager is configured.
	mcpAgent := testAgent(t.TempDir())
	mcpAgent.MCP = mcp.NewManager(mcp.NewStore(t.TempDir()), t.TempDir(), t.TempDir())
	mcpTools := BuildTools(mcpAgent, nil)
	mt := mcpTools["mcp_manage"]
	if mt == nil {
		t.Fatalf("mcp_manage missing when MCP manager is configured")
	}
	if mt.Description != all["mcp_manage"].Description {
		t.Errorf("mcp_manage description drift")
	}
}
