package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
)

// errMCPUserCancelled marks a deliberate "no" from the user. Callers convert it
// into a soft tool result so a single cancel never looks like a permanent MCP
// failure (models otherwise stop using mcp_manage for the rest of the session).
var errMCPUserCancelled = errors.New("cancelled by user")

func cancelledMCPResult(name, hint string) map[string]any {
	return map[string]any{
		"ok":        true,
		"tool":      name,
		"cancelled": true,
		"applied":   false,
		"retryable": true,
		"reason":    "user_declined",
		"hint":      hint,
	}
}

func normalizeMCPParams(schema any) map[string]any {
	if schema == nil {
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	m, ok := schema.(map[string]any)
	if !ok {
		// best effort: keep as object wrapper
		return map[string]any{"type": "object", "properties": map[string]any{}}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	if _, ok := out["type"]; !ok {
		out["type"] = "object"
	}
	if _, ok := out["properties"]; !ok {
		if out["type"] == "object" {
			out["properties"] = map[string]any{}
		}
	}
	return out
}

func buildMCPManageTool(a *Agent, opts *ProcessOptions, errVal func(string, error) (any, error)) *Tool {
	return &Tool{
		Name:        "mcp_manage",
		Description: toolDescription("mcp_manage"),
		Parameters:  toolParameters("mcp_manage"),
		Run: func(ctx context.Context, args map[string]any) (any, error) {
			if opts != nil && opts.OnTool != nil {
				opts.OnTool("mcp_manage", args)
			}
			if a == nil || a.MCP == nil {
				return errVal("mcp_manage", fmt.Errorf("mcp manager is not configured"))
			}
			action := strings.ToLower(strings.TrimSpace(argStr(args, "action")))
			switch action {
			case "list":
				if err := a.MCP.ConfigError(); err != nil {
					return errVal("mcp_manage", err)
				}
				return okResult("mcp_manage", map[string]any{"servers": a.MCP.Statuses(), "config_path": a.MCP.StorePath()}), nil
			case "runtimes":
				return okResult("mcp_manage", map[string]any{"runtimes": a.MCP.Runtimes()}), nil
			case "tools":
				name := argStr(args, "name")
				if name == "" {
					return okResult("mcp_manage", map[string]any{"tools": a.MCP.Descriptors()}), nil
				}
				return okResult("mcp_manage", map[string]any{"name": name, "tools": a.MCP.ToolNames(name)}), nil
			case "remove":
				name := argStr(args, "name")
				if name == "" {
					return errVal("mcp_manage", fmt.Errorf("name is required"))
				}
				if err := confirmMCPAction(ctx, a, opts, "Remove MCP server", name); err != nil {
					if errors.Is(err, errMCPUserCancelled) {
						return cancelledMCPResult("mcp_manage", "Remove was declined for this attempt only; no server was removed. MCP is still available. If the user asks again, call mcp_manage action=remove again. Never edit mcp.json directly."), nil
					}
					return errVal("mcp_manage", err)
				}
				if err := a.MCP.RemoveServer(name); err != nil {
					return errVal("mcp_manage", err)
				}
				return okResult("mcp_manage", map[string]any{"removed": name}), nil
			case "enable", "disable":
				name := argStr(args, "name")
				if name == "" {
					return errVal("mcp_manage", fmt.Errorf("name is required"))
				}
				st, err := a.MCP.SetEnabled(ctx, name, action == "enable")
				if err != nil {
					if st.Name != "" {
						return okResult("mcp_manage", map[string]any{"server": st, "saved": true, "connected": false, "warning": err.Error(), "hint": "Config saved, but the server did not connect. Check mcp_manage action=list or retry action=restart; do not edit mcp.json directly."}), nil
					}
					return errVal("mcp_manage", err)
				}
				return okResult("mcp_manage", map[string]any{"server": st}), nil
			case "restart":
				name := argStr(args, "name")
				if name == "" {
					return errVal("mcp_manage", fmt.Errorf("name is required"))
				}
				st, err := a.MCP.Restart(ctx, name)
				if err != nil {
					if st.Name != "" {
						return okResult("mcp_manage", map[string]any{"server": st, "connected": false, "warning": err.Error(), "hint": "Restart failed to connect. Check mcp_manage action=list and the server command/logs; do not edit mcp.json directly."}), nil
					}
					return errVal("mcp_manage", err)
				}
				return okResult("mcp_manage", map[string]any{"server": st}), nil
			case "add":
				name := argStr(args, "name")
				if name == "" {
					return errVal("mcp_manage", fmt.Errorf("name is required"))
				}
				cfg := mcp.ServerConfig{
					Transport:  strings.ToLower(strings.TrimSpace(argStr(args, "transport"))),
					Command:    argStr(args, "command"),
					Args:       argStringSlice(args["args"]),
					URL:        argStr(args, "url"),
					Cwd:        argStr(args, "cwd"),
					Env:        argStringMap(args["env"]),
					Headers:    argStringMap(args["headers"]),
					ToolsAllow: argStringSlice(args["tools_allow"]),
					ToolsDeny:  argStringSlice(args["tools_deny"]),
				}
				if cfg.Transport == "" {
					cfg.Transport = cfg.NormalizedTransport()
				}
				// Confirmation gate
				detail := fmt.Sprintf("name=%s transport=%s command=%s args=%v url=%s", name, cfg.NormalizedTransport(), cfg.Command, cfg.Args, cfg.URL)
				if err := confirmMCPInstall(ctx, a, opts, name, cfg, detail); err != nil {
					if errors.Is(err, errMCPUserCancelled) {
						return cancelledMCPResult("mcp_manage", fmt.Sprintf("Install of %q was declined for this attempt only; nothing was saved. MCP remains available and is not disabled. Ask the user first, then call mcp_manage action=add again if they want to retry. Never edit mcp.json directly.", name)), nil
					}
					return errVal("mcp_manage", err)
				}
				st, err := a.MCP.AddServer(ctx, name, cfg)
				if err != nil {
					if st.Name != "" {
						// Config was saved but the server did not connect. Report a
						// partial success so the model does not "fix" mcp.json by hand.
						return okResult("mcp_manage", map[string]any{
							"server":    st,
							"saved":     true,
							"connected": false,
							"warning":   err.Error(),
							"hint":      "Config saved; the server has not connected yet. Its mcp__ tools appear on the next user message (no gateway restart needed). Check mcp_manage action=list or retry action=restart. Never edit mcp.json directly.",
						}), nil
					}
					return errVal("mcp_manage", err)
				}
				return okResult("mcp_manage", map[string]any{"server": st, "saved": true, "connected": st.Connected, "hint": "MCP server saved and enabled. Its tools are available as mcp__" + sanitizeMCPName(name) + "__<tool> on the next user message (no gateway restart needed); use mcp_manage action=tools to inspect them now."}), nil
			default:
				return errVal("mcp_manage", fmt.Errorf("unsupported action %q (use list|runtimes|tools|add|remove|enable|disable|restart)", action))
			}
		},
	}
}

func confirmMCPAction(ctx context.Context, a *Agent, opts *ProcessOptions, title, detail string) error {
	mode := a.MCP.AIInstallMode()
	if mode == mcp.AIInstallOff {
		return fmt.Errorf("mcp changes are disabled (ai_install=off)")
	}
	if mode == mcp.AIInstallAuto {
		return nil
	}
	if opts == nil || opts.Confirm == nil {
		return fmt.Errorf("confirmation required: run this action manually via /mcp or `puru mcp ...`")
	}
	ok, err := opts.Confirm(ctx, title, detail)
	if err != nil {
		return err
	}
	if !ok {
		return errMCPUserCancelled
	}
	return nil
}

func confirmMCPInstall(ctx context.Context, a *Agent, opts *ProcessOptions, name string, cfg mcp.ServerConfig, detail string) error {
	mode := a.MCP.AIInstallMode()
	if mode == mcp.AIInstallOff {
		return fmt.Errorf("mcp install is disabled (ai_install=off)")
	}
	// Basic launcher allowlist check for stdio.
	if cfg.NormalizedTransport() == mcp.TransportStdio {
		if !a.MCP.IsLauncherAllowed(cfg.Command) {
			return fmt.Errorf("launcher %q is not allowed; allowed launchers: %v. Ask the user to update settings.allow_launchers in mcp.json (do not edit it yourself)", cfg.Command, a.MCPIsLauncherAllowedList())
		}
	}
	if mode == mcp.AIInstallAuto {
		return nil
	}
	if opts == nil || opts.Confirm == nil {
		return fmt.Errorf("confirmation required to install MCP server %q, but this context has no interactive confirmation. Ask the user to run /mcp add or `puru mcp add`, or enable ai_install=auto via /mcp mode auto", name)
	}
	ok, err := opts.Confirm(ctx, "Install MCP server", detail)
	if err != nil {
		return err
	}
	if !ok {
		return errMCPUserCancelled
	}
	return nil
}

func (a *Agent) MCPIsLauncherAllowedList() []string {
	// small helper for error messages; avoids exposing store internals.
	if a == nil || a.MCP == nil {
		return nil
	}
	f, err := a.MCPStatusesFile()
	if err != nil {
		return nil
	}
	_ = f
	// fallback
	return mcp.DefaultSettings().AllowLaunchers
}

// MCPStatusesFile is a tiny shim; kept private-use.
func (m *Agent) MCPStatusesFile() (any, error) { return nil, fmt.Errorf("no") }

func argStringSlice(v any) []string {
	switch vv := v.(type) {
	case []string:
		out := make([]string, 0, len(vv))
		for _, s := range vv {
			s = strings.TrimSpace(s)
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(vv))
		for _, it := range vv {
			s, ok := it.(string)
			if !ok {
				continue
			}
			s = strings.TrimSpace(s)
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func argStringMap(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok {
		// maybe already map[string]string
		if ms, ok2 := v.(map[string]string); ok2 {
			out := map[string]string{}
			for k, val := range ms {
				out[k] = val
			}
			return out
		}
		return nil
	}
	out := map[string]string{}
	for k, val := range m {
		if s, ok := val.(string); ok {
			out[k] = s
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeMCPName(name string) string {
	// mirror naming.sanitizeIdent-ish for hint only
	name = strings.TrimSpace(strings.ToLower(name))
	name = strings.ReplaceAll(name, "-", "_")
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	s := strings.Trim(b.String(), "_")
	if s == "" {
		return "x"
	}
	return s
}

// MCPPromptCatalog returns prompt text for configured MCP servers.
func (a *Agent) MCPPromptCatalog() string {
	if a == nil || a.MCP == nil {
		return ""
	}
	return a.MCP.PromptCatalog()
}
