package ai

import (
	"path/filepath"
	"runtime"
	"strings"
)

// mcpProtectedPath reports whether path is the MCP config store or one of its
// sidecar files. Those files belong to the MCP manager; writing them through
// generic file tools corrupts the store and breaks the MCP manager.
func mcpProtectedPath(path, storePath string) bool {
	storePath = strings.TrimSpace(storePath)
	path = strings.TrimSpace(path)
	if storePath == "" || path == "" {
		return false
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	storeAbs, err := filepath.Abs(storePath)
	if err != nil {
		storeAbs = filepath.Clean(storePath)
	}
	if runtime.GOOS == "windows" {
		abs = strings.ToLower(abs)
		storeAbs = strings.ToLower(storeAbs)
	}
	if abs == storeAbs || abs == storeAbs+".bak" || abs == storeAbs+".tmp" {
		return true
	}
	return strings.HasPrefix(abs, storeAbs+".corrupt-")
}

// mcpShellTouchesConfig is the shell counterpart of mcpProtectedPath. It is a
// best-effort guard: the command is not parsed, so it blocks any command that
// mentions mcp.json and points the model back to mcp_manage.
func mcpShellTouchesConfig(command, storePath string) bool {
	command = strings.ToLower(strings.TrimSpace(command))
	if command == "" {
		return false
	}
	if storePath = strings.TrimSpace(storePath); storePath != "" {
		if abs, err := filepath.Abs(storePath); err == nil && strings.Contains(command, strings.ToLower(abs)) {
			return true
		}
	}
	return strings.Contains(command, "mcp.json")
}
