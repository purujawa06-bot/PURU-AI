package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/schedule"
)

type TelegramUser struct {
	ID        int64
	Username  string
	FirstName string
	LastName  string
}

type TelegramUserInfo struct {
	ID        int64
	Username  string
	FirstName string
	LastName  string
	Bio       string
}

type TelegramClient interface {
	SendFile(ctx context.Context, chatID int64, filename string, data []byte, caption string) error
	GetTelegramUser(ctx context.Context, userID int64) (*TelegramUserInfo, error)
}

const maxSendFileBytes = 20 << 20

// BuildTools returns the picoclaw-aligned tool set, wired into PURU.
func BuildTools(a *Agent, opts *ProcessOptions) map[string]*Tool {
	ws := ""
	restrict := true
	if a != nil && a.Config != nil {
		ws = a.Config.Workspace
		restrict = a.Config.RestrictWorkspace
	}
	mk := func(name string, run func(ctx context.Context, args map[string]any) (any, error)) *Tool {
		desc := toolDescription(name)
		params := toolParameters(name)
		return &Tool{Name: name, Description: desc, Parameters: params, Run: func(ctx context.Context, args map[string]any) (any, error) {
			id := fmt.Sprintf("%s-%d", name, time.Now().UnixNano())
			if opts != nil && opts.OnTool != nil {
				opts.OnTool(ToolEvent{ID: id, Name: name, Args: args, Phase: ToolPhaseStart})
			}
			start := time.Now()
			res, err := run(ctx, args)
			if opts != nil && opts.OnTool != nil {
				opts.OnTool(ToolEvent{
					ID:            id,
					Name:          name,
					Args:          args,
					Phase:         ToolPhaseEnd,
					Err:           err,
					Duration:      time.Since(start),
					ResultSummary: summarizeToolResult(res, err),
				})
			}
			return res, err
		}}
	}

	tools := map[string]*Tool{}

	tools["read_file"] = mk("read_file", func(ctx context.Context, args map[string]any) (any, error) {
		path := argStr(args, "path")
		offset := int(argInt(args, "offset"))
		if offset < 0 {
			offset = 0
		}
		length := int(argInt(args, "length"))
		if length <= 0 {
			length = 64 * 1024
		}
		abs, err := resolvePath(ws, restrict, path)
		if err != nil {
			return ErrorResult(err.Error()), nil
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			return ErrorResult(err.Error()), nil
		}
		if offset > len(b) {
			offset = len(b)
		}
		end := offset + length
		if end > len(b) {
			end = len(b)
		}
		out := string(b[offset:end])
		if end < len(b) {
			out += fmt.Sprintf("\n\n[truncated, total %d bytes, offset %d, length %d]", len(b), offset, length)
		}
		return NewToolResult(out), nil
	})

	tools["write_file"] = mk("write_file", func(ctx context.Context, args map[string]any) (any, error) {
		path := argStr(args, "path")
		content, ok := args["content"].(string)
		if !ok {
			return ErrorResult("content is required"), nil
		}
		overwrite := argBool(args, "overwrite")
		if err := writeLocalFile(ws, restrict, path, content, overwrite); err != nil {
			return ErrorResult(err.Error()), nil
		}
		return SilentResult(fmt.Sprintf("File written: %s", path)), nil
	})

	tools["list_dir"] = mk("list_dir", func(ctx context.Context, args map[string]any) (any, error) {
		text, err := listLocalDir(ws, restrict, argStr(args, "path"))
		if err != nil {
			return ErrorResult(err.Error()), nil
		}
		return NewToolResult(text), nil
	})

	tools["edit_file"] = mk("edit_file", func(ctx context.Context, args map[string]any) (any, error) {
		path := argStr(args, "path")
		oldText, ok := args["old_text"].(string)
		if !ok || strings.TrimSpace(oldText) == "" {
			return ErrorResult("old_text is required"), nil
		}
		newText, ok := args["new_text"].(string)
		if !ok {
			return ErrorResult("new_text is required"), nil
		}
		if err := editLocalFile(ws, restrict, path, oldText, newText); err != nil {
			return ErrorResult(err.Error()), nil
		}
		return SilentResult(fmt.Sprintf("File edited: %s", path)), nil
	})

	tools["append_file"] = mk("append_file", func(ctx context.Context, args map[string]any) (any, error) {
		path := argStr(args, "path")
		content, ok := args["content"].(string)
		if !ok {
			return ErrorResult("content is required"), nil
		}
		if err := appendLocalFile(ws, restrict, path, content); err != nil {
			return ErrorResult(err.Error()), nil
		}
		return SilentResult(fmt.Sprintf("Appended to %s", path)), nil
	})

	tools["exec"] = mk("exec", func(ctx context.Context, args map[string]any) (any, error) {
		action := argStr(args, "action")
		switch action {
		case "list":
			v := listSessions()
			if s, ok := v.(string); ok {
				return NewToolResult(s), nil
			}
			b, _ := json.Marshal(v)
			return NewToolResult(string(b)), nil
		case "poll":
			sid := argStr(args, "sessionId")
			if sid == "" {
				return ErrorResult("sessionId is required for poll"), nil
			}
			res, err := pollExec(sid)
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			b, _ := json.Marshal(res)
			return NewToolResult(string(b)), nil
		case "read":
			sid := argStr(args, "sessionId")
			if sid == "" {
				return ErrorResult("sessionId is required for read"), nil
			}
			res, err := readExec(sid)
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			b, _ := json.Marshal(res)
			return NewToolResult(string(b)), nil
		case "kill":
			sid := argStr(args, "sessionId")
			if sid == "" {
				return ErrorResult("sessionId is required for kill"), nil
			}
			res, err := killExec(sid)
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			b, _ := json.Marshal(res)
			return NewToolResult(string(b)), nil
		case "write", "send-keys":
			sid := argStr(args, "sessionId")
			if sid == "" {
				return ErrorResult("sessionId is required for " + action), nil
			}
			return ErrorResult(action + " is not supported by this runtime"), nil
		case "run":
			command := argStr(args, "command")
			if command == "" {
				return ErrorResult("command is required for action \"run\""), nil
			}
			dir, err := resolveWorkdir(ws, restrict, argStr(args, "cwd"))
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			timeout := clampTimeout(int(argInt(args, "timeout")))
			if timeout <= 0 {
				timeout = 60
			}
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
			res, err := runExec(ctx, dir, command, timeout, memMB, argBool(args, "background"), owner)
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			b, _ := json.Marshal(res)
			return NewToolResult(string(b)), nil
		default:
			return ErrorResult("unsupported action: " + action), nil
		}
	})

	tools["web_search"] = mk("web_search", func(ctx context.Context, args map[string]any) (any, error) {
		q := strings.TrimSpace(argStr(args, "query"))
		if q == "" {
			return ErrorResult("query is required"), nil
		}
		count := int(argInt(args, "count"))
		if count <= 0 {
			count = 10
		}
		if count > 10 {
			count = 10
		}
		if a == nil || a.Config == nil {
			return ErrorResult("web_search is not configured"), nil
		}
		res, err := runWebSearch(ctx, a.Config.WebSearch, q, count)
		if err != nil {
			return ErrorResult(err.Error()), nil
		}
		return NewToolResult(res), nil
	})

	tools["web_fetch"] = mk("web_fetch", func(ctx context.Context, args map[string]any) (any, error) {
		url := strings.TrimSpace(argStr(args, "url"))
		if url == "" {
			return ErrorResult("url is required"), nil
		}
		maxChars := int(argInt(args, "maxChars"))
		if maxChars <= 0 {
			maxChars = 50000
		}
		res, err := runWebFetch(ctx, url, "text", 1, maxChars)
		if err != nil {
			return ErrorResult(err.Error()), nil
		}
		return NewToolResult(res), nil
	})

	tools["send_file"] = mk("send_file", func(ctx context.Context, args map[string]any) (any, error) {
		if a == nil || a.Telegram == nil || opts == nil || opts.ChatID == 0 {
			return ErrorResult("send_file unavailable: no channel"), nil
		}
		abs, err := resolvePath(ws, restrict, argStr(args, "path"))
		if err != nil {
			return ErrorResult(err.Error()), nil
		}
		b, err := os.ReadFile(abs)
		if err != nil {
			return ErrorResult(err.Error()), nil
		}
		fn := argStr(args, "filename")
		if fn == "" {
			fn = filepath.Base(abs)
		}
		if err := a.Telegram.SendFile(ctx, opts.ChatID, fn, b, ""); err != nil {
			return ErrorResult(err.Error()), nil
		}
		return NewToolResult("File sent: " + fn).WithResponseHandled(), nil
	})

	tools["cron"] = mk("cron", func(ctx context.Context, args map[string]any) (any, error) {
		action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
		if a == nil || a.Config == nil {
			return ErrorResult("cron unavailable: workspace not configured"), nil
		}
		store := schedule.NewStore(a.Config.Workspace)
		now := time.Now().UTC()
		chatID := int64(0)
		if opts != nil {
			chatID = opts.ChatID
		}
		switch action {
		case "list":
			jobs, err := store.List(chatID)
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			if len(jobs) == 0 {
				return NewToolResult("No scheduled jobs."), nil
			}
			b, _ := json.MarshalIndent(jobs, "", "  ")
			return NewToolResult(string(b)), nil
		case "get":
			j, err := store.Get(argStr(args, "job_id"))
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			b, _ := json.MarshalIndent(j, "", "  ")
			return NewToolResult(string(b)), nil
		case "remove":
			if err := store.Remove(argStr(args, "job_id")); err != nil {
				return ErrorResult(err.Error()), nil
			}
			return NewToolResult("Removed job " + argStr(args, "job_id")), nil
		case "enable":
			j, err := store.SetEnabled(argStr(args, "job_id"), true, now)
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			b, _ := json.Marshal(j)
			return NewToolResult(string(b)), nil
		case "disable":
			j, err := store.SetEnabled(argStr(args, "job_id"), false, now)
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			b, _ := json.Marshal(j)
			return NewToolResult(string(b)), nil
		case "add", "update":
			j := schedule.Job{
				ID:      argStr(args, "job_id"),
				Name:    argStr(args, "name"),
				Prompt:  argStr(args, "message"),
				ChatID:  chatID,
				Enabled: true,
			}
			cmd := argStr(args, "command")
			if at := argInt(args, "at_seconds"); at > 0 {
				j.Type = schedule.TypeOnce
				j.At = now.Add(time.Duration(at) * time.Second)
			} else if ev := argInt(args, "every_seconds"); ev > 0 {
				j.Type = schedule.TypeEvery
				j.EverySeconds = ev
			} else if ce := argStr(args, "cron_expr"); ce != "" {
				j.Type = schedule.TypeCron
				j.CronExpr = ce
			}
			if j.Prompt == "" && cmd != "" {
				j.Prompt = "Run: " + cmd
			}
			var err error
			if action == "add" {
				j, err = store.Add(j, now)
			} else {
				j, err = store.Update(j, now)
			}
			if err != nil {
				return ErrorResult(err.Error()), nil
			}
			b, _ := json.MarshalIndent(j, "", "  ")
			return NewToolResult(string(b)), nil
		default:
			return ErrorResult("unsupported action: " + action), nil
		}
	})

	return tools
}

func argStr(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	default:
		return fmt.Sprint(v)
	}
}
func argInt(args map[string]any, key string) int64 {
	v, ok := args[key]
	if !ok || v == nil {
		return 0
	}
	switch x := v.(type) {
	case int:
		return int64(x)
	case int64:
		return x
	case float64:
		return int64(x)
	case float32:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case json.Number:
		n, _ := x.Int64()
		return n
	default:
		return 0
	}
}
func argBool(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		b, _ := strconv.ParseBool(strings.TrimSpace(x))
		return b
	default:
		return false
	}
}

func summarizeToolResult(res any, err error) string {
	if err != nil {
		msg := err.Error()
		if len(msg) > 80 {
			msg = msg[:77] + "..."
		}
		return msg
	}
	switch v := res.(type) {
	case *ToolResult:
		if v == nil {
			return "ok"
		}
		if v.IsError {
			msg := v.ForLLM
			if len(msg) > 80 {
				msg = msg[:77] + "..."
			}
			return msg
		}
		if v.Async {
			return "async"
		}
		msg := v.ForLLM
		if msg == "" {
			msg = "ok"
		}
		if len(msg) > 80 {
			msg = msg[:77] + "..."
		}
		return msg
	case string:
		if len(v) > 80 {
			return v[:77] + "..."
		}
		return v
	default:
		return "ok"
	}
}
