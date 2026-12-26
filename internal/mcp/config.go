package mcp

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const (
	DefaultConnectTimeoutSeconds = 20
	DefaultInstallTimeoutSeconds = 180
	DefaultCallTimeoutSeconds    = 60
	DefaultMaxToolsPerServer     = 40

	// Timeout values settable from the MCP menu / commands (seconds).
	MinTimeoutSeconds = 1
	MaxTimeoutSeconds = 1800

	TransportStdio = "stdio"
	TransportHTTP  = "http"
	TransportSSE   = "sse"

	AIInstallConfirm = "confirm"
	AIInstallAuto    = "auto"
	AIInstallOff     = "off"
)

// Settings controls MCP manager behavior.
type Settings struct {
	Enabled               *bool    `json:"enabled,omitempty"`
	AIInstall             string   `json:"ai_install,omitempty"`
	ConnectTimeoutSeconds int      `json:"connect_timeout_seconds,omitempty"`
	InstallTimeoutSeconds int      `json:"install_timeout_seconds,omitempty"`
	CallTimeoutSeconds    int      `json:"call_timeout_seconds,omitempty"`
	MaxToolsPerServer     int      `json:"max_tools_per_server,omitempty"`
	AllowLaunchers        []string `json:"allow_launchers,omitempty"`
}

// ServerConfig describes one MCP server.
type ServerConfig struct {
	Transport  string            `json:"transport,omitempty"`
	Command    string            `json:"command,omitempty"`
	Args       []string          `json:"args,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Cwd        string            `json:"cwd,omitempty"`
	URL        string            `json:"url,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Enabled    *bool             `json:"enabled,omitempty"`
	ToolsAllow []string          `json:"tools_allow,omitempty"`
	ToolsDeny  []string          `json:"tools_deny,omitempty"`
}

// File is the on-disk mcp.json shape.
type File struct {
	Settings   Settings                `json:"settings,omitempty"`
	MCPServers map[string]ServerConfig `json:"mcpServers,omitempty"`
}

// DefaultSettings returns default settings.
func DefaultSettings() Settings {
	enabled := true
	return Settings{
		Enabled:               &enabled,
		AIInstall:             AIInstallConfirm,
		ConnectTimeoutSeconds: DefaultConnectTimeoutSeconds,
		InstallTimeoutSeconds: DefaultInstallTimeoutSeconds,
		CallTimeoutSeconds:    DefaultCallTimeoutSeconds,
		MaxToolsPerServer:     DefaultMaxToolsPerServer,
		AllowLaunchers:        []string{"npx", "uvx", "docker", "node", "python", "python3", "bun"},
	}
}

func (s Settings) withDefaults() Settings {
	d := DefaultSettings()
	if s.Enabled != nil {
		d.Enabled = s.Enabled
	}
	if strings.TrimSpace(s.AIInstall) != "" {
		d.AIInstall = strings.ToLower(strings.TrimSpace(s.AIInstall))
	}
	if s.ConnectTimeoutSeconds > 0 {
		d.ConnectTimeoutSeconds = s.ConnectTimeoutSeconds
	}
	if s.InstallTimeoutSeconds > 0 {
		d.InstallTimeoutSeconds = s.InstallTimeoutSeconds
	}
	if s.CallTimeoutSeconds > 0 {
		d.CallTimeoutSeconds = s.CallTimeoutSeconds
	}
	if s.MaxToolsPerServer > 0 {
		d.MaxToolsPerServer = s.MaxToolsPerServer
	}
	if len(s.AllowLaunchers) > 0 {
		d.AllowLaunchers = append([]string(nil), s.AllowLaunchers...)
	}
	return d
}

func (s Settings) EnabledValue() bool {
	if s.Enabled == nil {
		return true
	}
	return *s.Enabled
}

func (s Settings) ConnectTimeout() time.Duration {
	return time.Duration(s.ConnectTimeoutSeconds) * time.Second
}
func (s Settings) InstallTimeout() time.Duration {
	return time.Duration(s.InstallTimeoutSeconds) * time.Second
}
func (s Settings) CallTimeout() time.Duration {
	return time.Duration(s.CallTimeoutSeconds) * time.Second
}

func (c ServerConfig) EnabledValue() bool {
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

func (c ServerConfig) NormalizedTransport() string {
	t := strings.ToLower(strings.TrimSpace(c.Transport))
	if t != "" {
		return t
	}
	if strings.TrimSpace(c.URL) != "" {
		return TransportHTTP
	}
	return TransportStdio
}

func (c ServerConfig) Validate(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("mcp server name is required")
	}
	switch c.NormalizedTransport() {
	case TransportStdio:
		if strings.TrimSpace(c.Command) == "" {
			return fmt.Errorf("mcp server %q: command is required for stdio transport", name)
		}
	case TransportHTTP, TransportSSE:
		if strings.TrimSpace(c.URL) == "" {
			return fmt.Errorf("mcp server %q: url is required for %s transport", name, c.NormalizedTransport())
		}
	default:
		return fmt.Errorf("mcp server %q: unsupported transport %q", name, c.Transport)
	}
	return nil
}

func (f *File) normalize() {
	if f.MCPServers == nil {
		f.MCPServers = map[string]ServerConfig{}
	}
	f.Settings = f.Settings.withDefaults()
}

// MarshalJSON keeps stable shape.
func (f File) MarshalJSON() ([]byte, error) {
	type alias File
	f.normalize()
	return json.Marshal(alias(f))
}
