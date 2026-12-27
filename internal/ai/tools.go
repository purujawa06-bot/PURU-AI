package ai

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/tmc/langchaingo/llms"
)

// TelegramUser is the chat user asking (Telegram only; nil in CLI).
type TelegramUser struct {
	ID        int64
	Username  string
	FirstName string
	LastName  string
}

// TelegramUserInfo is full info about a Telegram user: name, id, username,
// plus bio when fetched live via the API.
type TelegramUserInfo struct {
	ID        int64
	Username  string
	FirstName string
	LastName  string
	Bio       string
}

// TelegramClient talks to Telegram. *telegram.API satisfies it;
// nil outside Telegram (CLI) so telegram_* tools report unavailability.
type TelegramClient interface {
	SendFile(ctx context.Context, chatID int64, filename string, data []byte, caption string) error
	GetTelegramUser(ctx context.Context, userID int64) (*TelegramUserInfo, error)
}

// maxSendFileBytes caps telegram_sendfile uploads (Telegram bots allow 50MB).
const maxSendFileBytes = 20 << 20

// BuildTools returns 13 tools by default: file tools (read_file, read_image, write_file,
// list_dir, edit_file, append_file, grep) + run_shell_command +
// Telegram tools (telegram_sendfile, telegram_getuser) + get_env + web_fetch +
// manage_schedule. web_search (third-party, opt-in: Google AI Studio with
// googleSearch grounding and/or Exa) is added as the 14th tool only when at
// least one web_search provider is ready (active + credentials) in
// config.json. No PuruBoy API anywhere.
// opts carries workspace config, current chat/user, and the OnTool preview hook.
func BuildTools(a *Agent, opts *ProcessOptions) map[string]*Tool {
	ws := ""
	restrict := true
	if a != nil && a.Config != nil {
		ws = a.Config.Workspace
		restrict = a.Config.RestrictWorkspace
	}
	mcpConfigPath := ""
	if a != nil && a.MCP != nil {
		mcpConfigPath = a.MCP.StorePath()
	}
	mk := func(name string, run func(ctx context.Context, args map[string]any) (any, error)) *Tool {
		// Single source of truth: allParamsDesc + allToolsDesc in tools_schema.go.
		desc := toolDescription(name)
		params := toolParameters(name)
		return &Tool{Name: name, Description: desc, Parameters: params, Run: func(ctx context.Context, args map[string]any) (any, error) {
			if opts != nil && opts.OnTool != nil {
				opts.OnTool(name, args)
			}
			return run(ctx, args)
		}}
	}
	errVal := func(name string, err error) (any, error) {
		return errorResult(name, err), nil
	}
	tools := map[string]*Tool{
		"read_file": mk("read_file",
			func(ctx context.Context, args map[string]any) (any, error) {
				length := int64(defaultReadFileLines)
				if _, ok := args["length"]; ok {
					length = argInt(args, "length")
				}
				res, err := readLocalFile(ws, restrict, argStr(args, "path"), argInt(args, "start_line"), length)
				if err != nil {
					return errVal("read_file", err)
				}
				return okResult("read_file", res), nil
			}),
		"read_image": mk("read_image",
			func(ctx context.Context, args map[string]any) (any, error) {
				var model llms.Model
				if a != nil {
					model = a.modelFor(opts)
				}
				res, err := readImage(ctx, model, ws, restrict, argStr(args, "path"), argStr(args, "prompt"))
				if err != nil {
					return errVal("read_image", err)
				}
				return okResult("read_image", res), nil
			}),
		"write_file": mk("write_file",
			func(ctx context.Context, args map[string]any) (any, error) {
				content, ok := args["content"].(string)
				if !ok {
					return errVal("write_file", outputErr("fs.content_required"))
				}
				path := argStr(args, "path")
				if mcpProtectedPath(path, mcpConfigPath) {
					return errVal("write_file", outputErr("mcp.config_write_blocked", path))
				}
				created, err := writeLocalFile(ws, restrict, path, content, argBool(args, "overwrite"))
				if err != nil {
					return errVal("write_file", err)
				}
				return okResult("write_file", map[string]any{
					"path":    path,
					"bytes":   len(content),
					"created": created,
				}), nil
			}),
		"list_dir": mk("list_dir",
			func(ctx context.Context, args map[string]any) (any, error) {
				res, err := listLocalDir(ws, restrict, argStr(args, "path"))
				if err != nil {
					return errVal("list_dir", err)
				}
				return okResult("list_dir", res), nil
			}),
		"edit_file": mk("edit_file",
			func(ctx context.Context, args map[string]any) (any, error) {
				oldText, ok := args["old_string"].(string)
				if !ok || strings.TrimSpace(oldText) == "" {
					return errVal("edit_file", outputErr("edit_file.old_required"))
				}
				newText, ok := args["new_string"].(string)
				if !ok {
					return errVal("edit_file", outputErr("edit_file.new_required"))
				}
				if oldText == newText {
					return errVal("edit_file", outputErr("edit_file.same"))
				}
				path := argStr(args, "path")
				if mcpProtectedPath(path, mcpConfigPath) {
					return errVal("edit_file", outputErr("mcp.config_write_blocked", path))
				}
				if err := editLocalFile(ws, restrict, path, oldText, newText); err != nil {
					return errVal("edit_file", err)
				}
				return okResult("edit_file", map[string]any{"path": path}), nil
			}),
		"grep": mk("grep",
			func(ctx context.Context, args map[string]any) (any, error) {
				caseSensitive := true
				if _, ok := args["case_sensitive"]; ok {
					caseSensitive = argBool(args, "case_sensitive")
				}
				res, err := grepLocal(ctx, ws, restrict, argStr(args, "path"), argStr(args, "pattern"), argStr(args, "include"), argBool(args, "literal"), caseSensitive, int(argInt(args, "limit")))
				if err != nil {
					return errVal("grep", err)
				}
				return okResult("grep", res), nil
			}),
		"append_file": mk("append_file",
			func(ctx context.Context, args map[string]any) (any, error) {
				content, ok := args["content"].(string)
				if !ok {
					return errVal("append_file", outputErr("fs.content_required"))
				}
				path := argStr(args, "path")
				if mcpProtectedPath(path, mcpConfigPath) {
					return errVal("append_file", outputErr("mcp.config_write_blocked", path))
				}
				if err := appendLocalFile(ws, restrict, path, content); err != nil {
					return errVal("append_file", err)
				}
				return okResult("append_file", map[string]any{"path": path, "bytes": len(content)}), nil
			}),
		"run_shell_command": mk("run_shell_command",
			func(ctx context.Context, args map[string]any) (any, error) {
				action := argStr(args, "action")
				switch action {
				case "list":
					return okResult("run_shell_command", map[string]any{"action": "list", "sessions": listSessions()}), nil
				case "poll":
					sid := argStr(args, "sessionId")
					if sid == "" {
						return errVal("run_shell_command", outputErr("run_shell_command.session_required", "poll"))
					}
					res, err := pollExec(sid)
					if err != nil {
						return errVal("run_shell_command", err)
					}
					return okResult("run_shell_command", mergeAction("poll", res)), nil
				case "read":
					sid := argStr(args, "sessionId")
					if sid == "" {
						return errVal("run_shell_command", outputErr("run_shell_command.session_required", "read"))
					}
					res, err := readExec(sid)
					if err != nil {
						return errVal("run_shell_command", err)
					}
					return okResult("run_shell_command", mergeAction("read", res)), nil
				case "kill":
					sid := argStr(args, "sessionId")
					if sid == "" {
						return errVal("run_shell_command", outputErr("run_shell_command.session_required", "kill"))
					}
					res, err := killExec(sid)
					if err != nil {
						return errVal("run_shell_command", err)
					}
					return okResult("run_shell_command", mergeAction("kill", res)), nil
				case "run":
					command := argStr(args, "command")
					if command == "" {
						return errVal("run_shell_command", outputErr("run_shell_command.command_required"))
					}
					if mcpShellTouchesConfig(command, mcpConfigPath) {
						return errVal("run_shell_command", outputErr("mcp.shell_config_blocked"))
					}
					dir, err := resolveWorkdir(ws, restrict, argStr(args, "cwd"))
					if err != nil {
						return errVal("run_shell_command", err)
					}
					timeout := int(argInt(args, "timeout"))
					memMB := defaultExecMemMB
					if a != nil && a.Config != nil {
						memMB = clampMemMB(a.Config.ExecMemoryMB)
					}
					owner := ExecOwner{}
					if opts != nil {
						owner.ChatKey = opts.ChatID
						owner.DeliveryChatID = opts.DeliveryChatID
						if owner.DeliveryChatID == 0 {
							owner.DeliveryChatID = opts.ChatID
						}
						owner.Channel = opts.Channel
						if opts.User != nil {
							owner.UserID = opts.User.ID
						}
					}
					res, err := runExec(ctx, dir, command, clampTimeout(timeout), memMB, argBool(args, "background"), owner)
					if err != nil {
						return errVal("run_shell_command", err)
					}
					return okResult("run_shell_command", mergeAction("run", res)), nil
				default:
					return errVal("run_shell_command", outputErr("run_shell_command.unsupported_action", action))
				}
			}),
		"telegram_sendfile": mk("telegram_sendfile",
			func(ctx context.Context, args map[string]any) (any, error) {
				if a == nil || a.Telegram == nil || opts == nil || opts.ChatID == 0 {
					return errVal("telegram_sendfile", outputErr("telegram_sendfile.unavailable"))
				}
				path := argStr(args, "path")
				abs, err := resolvePath(ws, restrict, path)
				if err != nil {
					return errVal("telegram_sendfile", err)
				}
				stat, err := os.Stat(abs)
				if err != nil {
					return errVal("telegram_sendfile", err)
				}
				if stat.IsDir() {
					return errVal("telegram_sendfile", outputErr("telegram_sendfile.is_dir"))
				}
				if stat.Size() > maxSendFileBytes {
					return errVal("telegram_sendfile", outputErr("telegram_sendfile.too_large", formatSize(stat.Size())))
				}
				b, err := os.ReadFile(abs)
				if err != nil {
					return errVal("telegram_sendfile", err)
				}
				name := argStr(args, "filename")
				if name == "" {
					name = filepath.Base(abs)
				}
				// ChatID is the user/session key, not the destination chat:
				// in a group the file must go to DeliveryChatID (the group),
				// not to the user's private chat.
				destChatID := opts.DeliveryChatID
				if destChatID == 0 {
					destChatID = opts.ChatID
				}
				if err := a.Telegram.SendFile(ctx, destChatID, name, b, argStr(args, "caption")); err != nil {
					return errVal("telegram_sendfile", err)
				}
				return okResult("telegram_sendfile", map[string]any{"path": path, "filename": name, "bytes": len(b), "chat_id": destChatID}), nil
			}),
		"telegram_getuser": mk("telegram_getuser",
			func(ctx context.Context, args map[string]any) (any, error) {
				if uid := argInt(args, "user_id"); uid != 0 {
					if a == nil || a.Telegram == nil {
						return errVal("telegram_getuser", outputErr("telegram_getuser.unavailable"))
					}
					info, err := a.Telegram.GetTelegramUser(ctx, uid)
					if err != nil {
						return errVal("telegram_getuser", err)
					}
					return okResult("telegram_getuser", userInfoMap(info)), nil
				}
				if opts == nil || opts.User == nil {
					return errVal("telegram_getuser", outputErr("telegram_getuser.unavailable"))
				}
				u := opts.User
				return okResult("telegram_getuser", userInfoMap(&TelegramUserInfo{ID: u.ID, Username: u.Username, FirstName: u.FirstName, LastName: u.LastName})), nil
			}),
		"get_env": mk("get_env",
			func(ctx context.Context, args map[string]any) (any, error) {
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				return okResult("get_env", map[string]any{
					"os":         runtime.GOOS,
					"arch":       runtime.GOARCH,
					"go_ver":     runtime.Version(),
					"workspace":  ws,
					"restricted": restrict,
					"memory_mb":  m.Alloc / 1024 / 1024,
				}), nil
			}),
		"web_fetch": mk("web_fetch",
			func(ctx context.Context, args map[string]any) (any, error) {
				res, err := runWebFetch(ctx, argStr(args, "url"), argStr(args, "section"), int(argInt(args, "start_line")), int(argInt(args, "length")))
				if err != nil {
					return errVal("web_fetch", err)
				}
				return okResult("web_fetch", res), nil
			}),
	}
	// web_search is opt-in only: registered when at least one web_search
	// provider is ready. Default builds exclude it entirely.
	if a != nil && a.Config != nil && a.Config.WebSearchEnabled() {
		searchCfg := a.Config.WebSearch
		tools["web_search"] = mk("web_search",
			func(ctx context.Context, args map[string]any) (any, error) {
				q := argStr(args, "query")
				if err := validateSearchQuery(q); err != nil {
					return errVal("web_search", err)
				}
				n := clampSearchCount(argInt(args, "count"))
				res, err := runWebSearch(ctx, searchCfg, q, n)
				if err != nil {
					return errVal("web_search", err)
				}
				return okResult("web_search", res), nil
			})
	}
	tools["manage_schedule"] = buildScheduleTool(a, opts, mk, errVal)

	// MCP tools (optional): proxy exposed server tools + mcp_manage.
	if a != nil && a.MCP != nil {
		for _, td := range a.MCP.Descriptors() {
			desc := strings.TrimSpace(td.Description)
			if desc == "" {
				desc = fmt.Sprintf("MCP tool %s from server %s", td.Name, td.Server)
			}
			params := normalizeMCPParams(td.InputSchema)
			name := td.ExposedName
			remoteName := td.Name
			serverName := td.Server
			tools[name] = &Tool{
				Name:        name,
				Description: desc + fmt.Sprintf(" [MCP server=%s tool=%s]", serverName, remoteName),
				Parameters:  params,
				Run: func(ctx context.Context, args map[string]any) (any, error) {
					if opts != nil && opts.OnTool != nil {
						opts.OnTool(name, args)
					}
					out, err := a.MCP.CallTool(ctx, name, args)
					if err != nil {
						return errorResult(name, err), nil
					}
					return okResult(name, map[string]any{"output": out}), nil
				},
			}
		}
		tools["mcp_manage"] = buildMCPManageTool(a, opts, errVal)
	}
	return tools
}

func userInfoMap(u *TelegramUserInfo) map[string]any {
	return map[string]any{
		"id": u.ID, "username": u.Username,
		"first_name": u.FirstName, "last_name": u.LastName, "bio": u.Bio,
	}
}

func mergeAction(action string, v any) map[string]any {
	m, ok := v.(map[string]any)
	if !ok {
		return map[string]any{"action": action, "result": v}
	}
	out := make(map[string]any, len(m)+1)
	for k, val := range m {
		out[k] = val
	}
	out["action"] = action
	return out
}

func argInt(a map[string]any, k string) int64 {
	switch n := a[k].(type) {
	case float64:
		return int64(n)
	case float32:
		return int64(n)
	case int:
		return int64(n)
	case int64:
		return n
	case string:
		if v, err := strconv.ParseInt(n, 10, 64); err == nil {
			return v
		}
	}
	return 0
}

func argBool(a map[string]any, k string) bool {
	switch v := a[k].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

func argStr(a map[string]any, k string) string {
	s, _ := a[k].(string)
	return strings.TrimSpace(s)
}
