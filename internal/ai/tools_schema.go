package ai

import "fmt"

// Tool schemas ported from picoclaw pkg/tools.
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
	"message": {
		Description: "Send a message to the user on a chat channel. Supports text-only, media-only, or text with media attachments.",
		Properties: map[string]any{
			"content":             map[string]any{"type": "string", "description": "Optional message text. When media is present, this text is used as the caption/body for the media message."},
			"channel":             map[string]any{"type": "string", "description": "Optional: target channel (telegram, whatsapp, etc.)"},
			"chat_id":             map[string]any{"type": "string", "description": "Optional: target chat/user ID"},
			"reply_to_message_id": map[string]any{"type": "string", "description": "Optional: reply target message ID for channels that support threaded replies"},
			"media":               map[string]any{"type": "array", "description": "Optional local media attachments to send with the message.", "items": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string", "description": "Path to the local file. Relative paths are resolved from workspace."}, "type": map[string]any{"type": "string", "description": "Optional media type hint: image, audio, video, or file."}, "filename": map[string]any{"type": "string", "description": "Optional display filename. Defaults to the basename of path."}}, "required": []string{"path"}}},
		},
		AnyOf: []map[string]any{{"required": []string{"content"}}, {"required": []string{"media"}}},
	},
	"send_file": {
		Description: "Send a local file (image, document, etc.) to the user on the current chat channel.",
		Required:    []string{"path"},
		Properties: map[string]any{
			"path":     map[string]any{"type": "string", "description": "Path to the local file. Relative paths are resolved from workspace."},
			"filename": map[string]any{"type": "string", "description": "Optional display filename. Defaults to the basename of path."},
		},
	},
	"spawn": {
		Description: "Spawn a subagent to handle a task in the background. Use this for complex or time-consuming tasks that can run independently. The subagent will complete the task and report back when done.",
		Required:    []string{"task"},
		Properties: map[string]any{
			"task":     map[string]any{"type": "string", "description": "The task for subagent to complete"},
			"label":    map[string]any{"type": "string", "description": "Optional short label for the task (for display)"},
			"agent_id": map[string]any{"type": "string", "description": "Optional target agent ID to delegate the task to"},
		},
	},
	"spawn_status": {
		Description: "Get the status of spawned subagents. Returns a list of all subagents and their current state (running, completed, failed, or canceled), or retrieves details for a specific subagent task when task_id is provided.",
		Properties: map[string]any{
			"task_id": map[string]any{"type": "string", "description": "Optional task ID (e.g. \"subagent-1\") to inspect a specific subagent. When omitted, all visible subagents are listed."},
		},
	},
	"subagent": {
		Description: "Execute a subagent task synchronously and return the result. Use this for delegating specific tasks to an independent agent instance. Returns execution summary to user and full details to LLM.",
		Required:    []string{"task"},
		Properties: map[string]any{
			"task":  map[string]any{"type": "string", "description": "The task for subagent to complete"},
			"label": map[string]any{"type": "string", "description": "Optional short label for the task (for display)"},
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
	"find_skills": {
		Description: "Search for installable skills from skill registries. Returns skill slugs, descriptions, versions, and relevance scores. Use this to discover skills before installing them with install_skill.",
		Required:    []string{"query"},
		Properties: map[string]any{
			"query": map[string]any{"type": "string", "description": "Search query describing the desired skill capability (e.g., 'github integration', 'database management')"},
			"limit": map[string]any{"type": "integer", "description": "Maximum number of results to return (1-20, default 5)", "minimum": 1, "maximum": 20},
		},
	},
	"install_skill": {
		Description: "Install a skill from a registry by slug. Defaults to GitHub when registry is omitted. Downloads and extracts the skill into the workspace. Use find_skills first to discover available skills.",
		Required:    []string{"slug"},
		Properties: map[string]any{
			"slug":     map[string]any{"type": "string", "description": "The unique slug of the skill to install (e.g., 'github', 'docker-compose')"},
			"version":  map[string]any{"type": "string", "description": "Specific version to install (optional, defaults to latest)"},
			"registry": map[string]any{"type": "string", "description": "Registry to install from (optional, defaults to github)"},
			"force":    map[string]any{"type": "boolean", "description": "Force reinstall even if the skill is already installed", "default": false},
		},
	},
	"load_image": {
		Description: "Load a local image file so you can analyze its contents with vision. Supported formats: JPEG, PNG, GIF, WebP, BMP. After calling this tool, describe or analyze the image in your next response.",
		Required:    []string{"path"},
		Properties: map[string]any{
			"path": map[string]any{"type": "string", "description": "Path to the local image file. Relative paths are resolved from workspace."},
		},
	},
	"send_tts": {
		Description: "Synthesize speech from text and send it as an audio file to the user.",
		Required:    []string{"text"},
		Properties: map[string]any{
			"text":     map[string]any{"type": "string", "description": "The text to synthesize into speech. NOTE: Reply in a highly concise, conversational, oral style suitable for text-to-speech. Do not use markdown, emojis, asterisks, or code blocks. Speak naturally."},
			"filename": map[string]any{"type": "string", "description": "Optional filename for the audio file (e.g., response.ogg)."},
		},
	},
	"reaction": {
		Description: "Add a reaction to a message. Defaults to the current inbound message when message_id is omitted.",
		Properties: map[string]any{
			"message_id": map[string]any{"type": "string", "description": "Optional: target message ID; defaults to the current inbound message"},
			"channel":    map[string]any{"type": "string", "description": "Optional: target channel (telegram, whatsapp, etc.)"},
			"chat_id":    map[string]any{"type": "string", "description": "Optional: target chat/user ID"},
		},
	},
	"delegate": {
		Description: "Delegate a task to another agent and wait for the result. Use this when another agent is better suited to handle a specific task based on their capabilities. The target agent runs with its own workspace, model, and tools.",
		Required:    []string{"agent_id", "task"},
		Properties: map[string]any{
			"agent_id": map[string]any{"type": "string", "description": "The ID of the target agent to delegate the task to"},
			"task":     map[string]any{"type": "string", "description": "Clear description of the task to delegate"},
		},
	},
	"i2c": {
		Description: "Interact with I2C bus devices for reading sensors and controlling peripherals. Actions: detect (list buses), scan (find devices on a bus), read (read bytes from device), write (send bytes to device). Linux only.",
		Required:    []string{"action"},
		Properties: map[string]any{
			"action":   map[string]any{"type": "string", "enum": []string{"detect", "scan", "read", "write"}, "description": "Action to perform: detect (list available I2C buses), scan (find devices on a bus), read (read bytes from a device), write (send bytes to a device)"},
			"bus":      map[string]any{"type": "string", "description": "I2C bus number (e.g. \"1\" for /dev/i2c-1). Required for scan/read/write."},
			"address":  map[string]any{"type": "integer", "description": "7-bit I2C device address (0x03-0x77). Required for read/write."},
			"register": map[string]any{"type": "integer", "description": "Register address to read from or write to (0x00-0xFF). Optional."},
			"data":     map[string]any{"type": "array", "description": "Bytes to write (0-255 each). Required for write action.", "items": map[string]any{"type": "integer"}},
			"length":   map[string]any{"type": "integer", "description": "Number of bytes to read (1-256). Default: 1.", "default": 1},
			"confirm":  map[string]any{"type": "boolean", "description": "Must be true to execute write action. Safety measure to prevent accidental writes.", "default": false},
		},
	},
	"spi": {
		Description: "Interact with SPI bus devices for high-speed peripheral communication. Actions: list (find SPI devices), transfer (full-duplex send/receive), read (receive bytes). Linux only.",
		Required:    []string{"action"},
		Properties: map[string]any{
			"action":  map[string]any{"type": "string", "enum": []string{"list", "transfer", "read"}, "description": "Action to perform: list (find available SPI devices), transfer (full-duplex send/receive), read (receive bytes by sending zeros)"},
			"device":  map[string]any{"type": "string", "description": "SPI device identifier (e.g. \"2.0\" for /dev/spidev2.0). Required for transfer/read."},
			"speed":   map[string]any{"type": "integer", "description": "SPI clock speed in Hz. Default: 1000000 (1 MHz)."},
			"mode":    map[string]any{"type": "integer", "description": "SPI mode (0-3). Default: 0. Mode sets CPOL and CPHA: 0=0,0 1=0,1 2=1,0 3=1,1."},
			"bits":    map[string]any{"type": "integer", "description": "Bits per word. Default: 8."},
			"data":    map[string]any{"type": "array", "description": "Bytes to send (0-255 each). Required for transfer action.", "items": map[string]any{"type": "integer"}},
			"length":  map[string]any{"type": "integer", "description": "Number of bytes to read (1-4096). Required for read action."},
			"confirm": map[string]any{"type": "boolean", "description": "Must be true to execute transfer action. Safety measure to prevent accidental writes.", "default": false},
		},
	},
	"serial": {
		Description: "Interact with host serial ports. Actions: list (enumerate ports), read (receive bytes), write (send bytes with explicit confirmation). Supports Linux, macOS, and Windows.",
		Required:    []string{"action"},
		Properties: map[string]any{
			"action":     map[string]any{"type": "string", "enum": []string{"list", "read", "write"}, "description": "Action to perform: list available serial ports, read bytes from a port, or write bytes to a port."},
			"port":       map[string]any{"type": "string", "description": "Serial port path or name, for example /dev/ttyUSB0, /dev/cu.usbserial-0001, or COM3. Required for read/write."},
			"baud":       map[string]any{"type": "integer", "description": "Baud rate. Default: 115200.", "default": 115200},
			"data_bits":  map[string]any{"type": "integer", "description": "Data bits: 5, 6, 7, or 8. Default: 8.", "default": 8},
			"parity":     map[string]any{"type": "string", "description": "Parity: none, odd, or even. Default: none.", "default": "none"},
			"stop_bits":  map[string]any{"type": "integer", "description": "Stop bits: 1 or 2. Default: 1.", "default": 1},
			"timeout_ms": map[string]any{"type": "integer", "description": "Read timeout in milliseconds. Default: 1000."},
			"length":     map[string]any{"type": "integer", "description": "Number of bytes to read (1-4096). Default: 256."},
			"data":       map[string]any{"type": "array", "description": "Bytes to write (0-255 each). Use data or text.", "items": map[string]any{"type": "integer"}},
			"text":       map[string]any{"type": "string", "description": "UTF-8 text to write. Use data or text."},
			"confirm":    map[string]any{"type": "boolean", "description": "Must be true to execute write action. Safety measure to prevent accidental writes.", "default": false},
		},
	},
	"tool_search_tool_regex": {
		Description: "Search available hidden tools on-demand using a regex pattern. Returns JSON schemas of discovered tools.",
		Required:    []string{"pattern"},
		Properties: map[string]any{
			"pattern": map[string]any{"type": "string", "description": "Regex pattern to match tool name or description"},
		},
	},
	"tool_search_tool_bm25": {
		Description: "Search available hidden tools on-demand using natural language query describing the action you need to perform. Returns JSON schemas of discovered tools.",
		Required:    []string{"query"},
		Properties: map[string]any{
			"query": map[string]any{"type": "string", "description": "Search query"},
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

func mustEntry(name string) toolSchemaEntry {
	e, ok := toolSchemas[name]
	if !ok {
		panic(fmt.Sprintf("tool %q missing in toolSchemas", name))
	}
	if e.Description == "" {
		panic(fmt.Sprintf("tool %q has empty description", name))
	}
	return e
}

func toolDescription(name string) string { return mustEntry(name).Description }

func toolParameters(name string) map[string]any {
	e := mustEntry(name)
	props := make(map[string]any, len(e.Properties))
	for k, v := range e.Properties {
		props[k] = v
	}
	out := map[string]any{"type": "object", "properties": props}
	if len(e.Required) > 0 {
		req := make([]string, len(e.Required))
		copy(req, e.Required)
		out["required"] = req
	}
	if len(e.AnyOf) > 0 {
		out["anyOf"] = e.AnyOf
	}
	return out
}

var allOutputs = map[string]string{}

func outputText(key string) string {
	if v, ok := allOutputs[key]; ok {
		return v
	}
	return key
}
func outputf(key string, args ...any) string  { return fmt.Sprintf(outputText(key), args...) }
func outputErr(key string, args ...any) error { return fmt.Errorf("%s", outputf(key, args...)) }
func init() {
	for k, v := range map[string]string{
		"fs.path_empty": "path is empty", "fs.path_not_absolute": "path must be absolute: %q", "fs.outside_workspace": "outside workspace: %q", "fs.workspace_not_found": "workspace not found: %s", "fs.workspace_not_accessible": "workspace is not accessible: %s: %v", "fs.workspace_not_dir": "workspace is not a directory: %s", "fs.cwd_not_found": "cwd not found: %s", "fs.cwd_not_accessible": "cwd is not accessible: %s: %v", "fs.cwd_not_dir": "cwd is not a directory: %s", "fs.content_required": "content is required",
		"read_file.length_min": "length must be > 0", "read_file.not_found": "file not found: %s", "read_file.access_denied": "access denied to file: %s", "read_file.open_failed": "failed to open file: %w", "read_file.stat_failed": "failed to stat file: %w", "read_file.is_dir": "path is a directory: %s", "read_file.binary": "file appears to be binary", "read_file.read_failed": "failed to read file content: %w",
		"write_file.done": "File written: %s", "write_file.is_dir": "cannot write: %s is a directory", "write_file.exists": "file %s already exists. Set overwrite=true to replace it, or use edit_file for partial changes.",
		"list_dir.read_failed": "failed to read directory: %w", "list_dir.empty": "(empty directory)", "list_dir.unknown_size": "unknown size", "list_dir.truncated": "\n... [truncated, %d more entries]",
		"edit_file.done": "File edited: %s", "edit_file.read_failed": "read %s: %w", "edit_file.old_required": "old_string is required", "edit_file.new_required": "new_string is required", "edit_file.old_empty": "old_string is empty", "edit_file.old_ambiguous": "old_string found %d times; add more context", "edit_file.fuzzy_ambiguous": "fuzzy match found %d times; add more context", "edit_file.old_missing": "old_string not found in %s",
		"edit_file_by_line.start_min": "start_line must be >= 1", "edit_file_by_line.end_first": "end_line (%d) < start_line (%d)", "edit_file_by_line.out_of_bounds": "line range %d-%d out of bounds (file has %d lines)", "append_file.done": "Appended to %s",
		"run_shell_command.command_required": "command is required for action \"run\"", "run_shell_command.session_required": "sessionId is required for %s", "run_shell_command.unsupported_action": "unsupported action: %s", "run_shell_command.empty_command": "command is empty", "run_shell_command.session_not_found": "session not found: %s", "run_shell_command.no_sessions": "No active sessions.", "run_shell_command.truncated": "\n...[truncated, total %s]", "run_shell_command.status_running": "running", "run_shell_command.status_finished": "finished", "run_shell_command.status_killed": "killed", "run_shell_command.status_already_finished": "already finished",
		"telegram_sendfile.unavailable": "telegram_sendfile is only available in Telegram chat", "telegram_sendfile.is_dir": "path is a directory, not a file", "telegram_sendfile.too_large": "file too large: %s (max 20MB)", "telegram_getuser.unavailable": "telegram_getuser is only available in Telegram chat",
		"web_fetch.url_required": "url is required", "web_fetch.invalid_url": "invalid url: %v", "web_fetch.scheme_rejected": "url must be http/https (rejected %s)", "web_fetch.host_required": "url must have a host", "web_fetch.private_rejected": "local/private host rejected: %s", "web_fetch.redirect_rejected": "redirect to private host rejected: %s", "web_fetch.too_many_redirects": "too many redirects", "web_fetch.http_error": "fetch HTTP %d: %s", "web_fetch.page_empty": "page is empty", "web_fetch.start_beyond": "start_line %d beyond content lines %d", "web_fetch.more_pages": " ... [truncated, total %d lines, start_line %d — call web_fetch again with section %s start_line %d length %d for more]",
		"web_search.query_required": "query is required", "web_search.disabled": "web_search is disabled", "web_search.aistudio_unconfigured": "web_search aistudio not configured", "web_search.exa_unconfigured": "web_search exa not configured", "web_search.aistudio_http": "search API HTTP %d: %s", "web_search.aistudio_bad_json": "search API bad JSON: %v", "web_search.aistudio_api_error": "search API error", "web_search.aistudio_no_candidates": "search API returned no candidates", "web_search.no_results": "search API returned no results", "web_search.exa_http": "exa search HTTP %d: %s", "web_search.exa_bad_json": "exa search bad JSON: %v", "web_search.failed": "web search failed: %s", "web_search.aistudio_prefix": "aistudio: %s", "web_search.exa_prefix": "exa: %s", "web_search.answer_title": "AI Studio answer",
		"manage_schedule.unavailable": "manage_schedule unavailable: workspace not configured", "manage_schedule.unsupported_action": "unsupported action: %s", "manage_schedule.no_jobs": "No scheduled jobs.", "manage_schedule.get": "%s\nPrompt: %s", "manage_schedule.removed": "Removed job %s.", "manage_schedule.toggled": "Job %s %sd: %s.", "manage_schedule.scheduled": "Scheduled: %s.", "manage_schedule.updated": "Updated: %s.", "manage_schedule.job_id_required": "job_id is required for %s", "manage_schedule.prompt_required": "prompt is required", "manage_schedule.type_required": "type is required", "manage_schedule.type_invalid": "type must be once, every, daily, or cron", "manage_schedule.once_required": "run_once_at is required", "manage_schedule.once_switch": "run_once_at is required when switching to once", "manage_schedule.daily_required": "daily_time is required", "manage_schedule.daily_switch": "daily_time is required when switching to daily", "manage_schedule.cron_required": "cron_expr is required", "manage_schedule.cron_switch": "cron_expr is required when switching to cron", "manage_schedule.days_negative": "days cannot be negative", "manage_schedule.days_max": "days must be under 366", "manage_schedule.max_runs_negative": "max_runs cannot be negative", "manage_schedule.max_runs_max": "max_runs must be under 10000",
		"use_skill.name_required": "name is required", "use_skill.unavailable": "use_skill unavailable", "use_skill.unknown": "unknown skill %q", "use_skill.blocked": "skill %q is blocked", "use_skill.no_body": "skill %q has no readable SKILL.md", "use_skill.empty_body": "(No extended instructions)", "use_skill.persist_failed": "persist active skill: %w", "use_skill.loaded_once": "Skill %q loaded for this turn only.\n\n%s", "use_skill.loaded_no_chat": "Skill %q loaded for this turn only.\n\n%s", "use_skill.loaded_plain": "Skill %q loaded for this turn only.\n\n%s", "use_skill.already_active": "Skill %q is already active.\n\n%s", "use_skill.activated": "Skill %q activated (always_active).\n\n%s",
		"stop_skill.name_required": "name is required", "stop_skill.no_chat_scope": "stop_skill unavailable without chat scope", "stop_skill.unavailable": "stop_skill unavailable", "stop_skill.not_active": "Skill %q is not runtime-active.", "stop_skill.deactivated": "Skill %q deactivated.",
	} {
		allOutputs[k] = v
	}
}
