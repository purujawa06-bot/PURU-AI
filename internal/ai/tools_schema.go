package ai

import "fmt"

// Tool schemas for PURUClaw.
var toolSchemas = map[string]toolSchemaEntry{
	"read_file": {
		Description: "Read the contents of a file. Supports pagination via `offset` and `length`.",
		Required:    []string{"path"},
		Properties: map[string]any{
			"path":   map[string]any{"type": "string", "description": "Path to the file to read."},
			"offset": map[string]any{"type": "integer", "description": "Byte offset to start reading from.", "default": 0},
			"length": map[string]any{"type": "integer", "description": "Maximum number of bytes to read."},
		},
	},
	"write_file": {
		Description: "Write content to a file, replacing any existing content. Content is written byte-for-byte after argument decoding. Standard JSON escaping applies: \\n for newline and \\\\n for a literal backslash-n sequence. If the file already exists you must set overwrite=true, which replaces the ENTIRE file. To add to or change part of an existing file without losing its current contents, use edit_file or append_file instead.",
		Required:    []string{"path", "content"},
		Properties: map[string]any{
			"path":      map[string]any{"type": "string", "description": "The file path to write to"},
			"content":   map[string]any{"type": "string", "description": "The content to write. Standard JSON escaping applies: \\n for newline and \\\\n for a literal backslash-n sequence."},
			"overwrite": map[string]any{"type": "boolean", "description": "Set to true to replace an existing file in full. This discards the file's current contents - to preserve them, use edit_file or append_file instead of write_file."},
		},
	},
	"list_dir": {
		Description: "List files and directories in a path",
		Required:    []string{"path"},
		Properties: map[string]any{
			"path": map[string]any{"type": "string", "description": "Path to list"},
		},
	},
	"edit_file": {
		Description: "Edit a file by replacing old_text with new_text. The old_text must exist exactly in the file. Standard JSON escaping applies: \\n for newline and \\\\n for literal backslash-n.",
		Required:    []string{"path", "old_text", "new_text"},
		Properties: map[string]any{
			"path":     map[string]any{"type": "string", "description": "The file path to edit"},
			"old_text": map[string]any{"type": "string", "description": "The exact text to find and replace. Standard JSON escaping applies: \\n for newline and \\\\n for literal backslash-n."},
			"new_text": map[string]any{"type": "string", "description": "The text to replace with. Standard JSON escaping applies: \\n for newline and \\\\n for literal backslash-n."},
		},
	},
	"append_file": {
		Description: "Append content to the end of a file. Standard JSON escaping applies: \\n for newline and \\\\n for literal backslash-n.",
		Required:    []string{"path", "content"},
		Properties: map[string]any{
			"path":    map[string]any{"type": "string", "description": "The file path to append to"},
			"content": map[string]any{"type": "string", "description": "The content to append. Standard JSON escaping applies: \\n for newline and \\\\n for literal backslash-n."},
		},
	},
	"exec": {
		Description: "Execute shell commands. Use background=true for long-running commands (returns sessionId). Use pty=true for interactive commands (can combine with background=true). Use poll/read/write/send-keys/kill with sessionId to manage background sessions. Sessions auto-cleanup 30 minutes after process exits; use kill to terminate early. Output buffer limit: 1MB.",
		Required:    []string{"action"},
		Properties: map[string]any{
			"action":     map[string]any{"type": "string", "enum": []string{"run", "list", "poll", "read", "write", "kill", "send-keys"}, "description": "Action: run (execute command), list (show sessions), poll (check status), read (get output), write (send input), kill (terminate), send-keys (send keys to PTY)"},
			"command":    map[string]any{"type": "string", "description": "Shell command to execute (required for 'run' action)"},
			"sessionId":  map[string]any{"type": "string", "description": "Session ID (required for poll/read/write/kill/send-keys actions)"},
			"keys":       map[string]any{"type": "string", "description": "Keys to send for 'send-keys' action (e.g. 'Enter', 'C-c', 'C-d', 'Tab')"},
			"data":       map[string]any{"type": "string", "description": "Data to write for 'write' action"},
			"background": map[string]any{"type": "boolean", "description": "Run command in background (for 'run' action). Returns sessionId immediately.", "default": false},
			"pty":        map[string]any{"type": "boolean", "description": "Use PTY (pseudo-terminal) for interactive commands. Can be combined with background=true.", "default": false},
			"cwd":        map[string]any{"type": "string", "description": "Working directory (optional, for 'run' action)"},
			"timeout":    map[string]any{"type": "integer", "description": "Timeout in seconds (default: 60, max: 300, for 'run' action)", "default": 60, "minimum": 1, "maximum": 300},
		},
	},
	"web_search": {
		Description: "Search the web for current information. Supports query, count, and an optional temporal range filter. Returns titles, URLs, and snippets from search results.",
		Required:    []string{"query"},
		Properties: map[string]any{
			"query": map[string]any{"type": "string", "description": "Search query"},
			"count": map[string]any{"type": "integer", "description": "Number of results (default: 10, max: 10)", "minimum": 1, "maximum": 10},
			"range": map[string]any{"type": "string", "description": "Optional time filter: d (day), w (week), m (month), y (year)", "enum": []string{"d", "w", "m", "y"}},
		},
	},
	"web_fetch": {
		Description: "Fetch a URL and extract readable content (HTML to text). Use this to get weather info, news, articles, or any web content.",
		Required:    []string{"url"},
		Properties: map[string]any{
			"url":      map[string]any{"type": "string", "description": "URL to fetch"},
			"maxChars": map[string]any{"type": "integer", "description": "Maximum characters to extract", "minimum": 100},
		},
	},
	"send_file": {
		Description: "Send a local file (image, document, etc.) to the user on the current chat channel.",
		Required:    []string{"path"},
		Properties: map[string]any{
			"path":     map[string]any{"type": "string", "description": "Path to the local file. Relative paths are resolved from workspace."},
			"filename": map[string]any{"type": "string", "description": "Optional display filename. Defaults to the basename of path."},
		},
	},
	"cron": {
		Description: "Schedule, inspect, and update reminders, tasks, or system commands. IMPORTANT: When user asks to be reminded or scheduled, you MUST call this tool. Use 'at_seconds' for one-time reminders (e.g., 'remind me in 10 minutes' -> at_seconds=600). Use 'every_seconds' ONLY for recurring tasks (e.g., 'every 2 hours' -> every_seconds=7200). Use 'cron_expr' for complex recurring schedules. Use 'command' to execute shell commands directly.",
		Required:    []string{"action"},
		Properties: map[string]any{
			"action":          map[string]any{"type": "string", "enum": []string{"add", "list", "get", "update", "remove", "enable", "disable"}, "description": "Action to perform. Use 'get' before editing and 'update' to change existing jobs without losing their payload."},
			"name":            map[string]any{"type": "string", "description": "Optional job display name for update or add."},
			"message":         map[string]any{"type": "string", "description": "The reminder/task message to display when triggered. If 'command' is used, this describes what the command does."},
			"command":         map[string]any{"type": "string", "description": "Optional shell command to execute when the job fires. If provided, the job runs as a system command instead of an agent message."},
			"command_confirm": map[string]any{"type": "boolean", "description": "Confirmation flag for command jobs. Must be true when 'command' is provided.", "default": false},
			"at_seconds":      map[string]any{"type": "integer", "description": "For 'add' once jobs: seconds from now. Example: 600 for 10 minutes."},
			"every_seconds":   map[string]any{"type": "integer", "description": "For 'add' every jobs: interval in seconds. Example: 7200 for every 2 hours."},
			"cron_expr":       map[string]any{"type": "string", "description": "For 'add' cron jobs: cron expression, e.g. '0 9 * * *'."},
			"job_id":          map[string]any{"type": "string", "description": "Job ID for get/update/remove/enable/disable actions."},
		},
	},
}

type toolSchemaEntry struct {
	Description string           `json:"description"`
	Required    []string         `json:"required,omitempty"`
	Properties  map[string]any   `json:"properties,omitempty"`
	AnyOf       []map[string]any `json:"anyOf,omitempty"`
}

func loadToolSchemas() (map[string]toolSchemaEntry, error) {
	if len(toolSchemas) == 0 {
		return nil, fmt.Errorf("toolSchemas empty")
	}
	return toolSchemas, nil
}
