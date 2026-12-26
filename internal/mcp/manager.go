package mcp

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const clientVersion = "puru-mcp"

type ToolDescriptor struct {
	Server      string
	Name        string
	ExposedName string
	Description string
	InputSchema any
}

type ServerStatus struct {
	Name      string   `json:"name"`
	Transport string   `json:"transport"`
	Enabled   bool     `json:"enabled"`
	Connected bool     `json:"connected"`
	ToolCount int      `json:"tool_count"`
	Tools     []string `json:"tools,omitempty"`
	Command   string   `json:"command,omitempty"`
	URL       string   `json:"url,omitempty"`
	LastError string   `json:"last_error,omitempty"`
}

type serverRuntime struct {
	cfg       ServerConfig
	session   *sdk.ClientSession
	tools     []ToolDescriptor
	lastError string
}

type Manager struct {
	mu        sync.Mutex
	store     *Store
	workspace string
	configDir string

	servers map[string]*serverRuntime
	byTool  map[string]ToolDescriptor
}

func NewManager(store *Store, workspace, configDir string) *Manager {
	return &Manager{
		store:     store,
		workspace: workspace,
		configDir: configDir,
		servers:   map[string]*serverRuntime{},
		byTool:    map[string]ToolDescriptor{},
	}
}

func (m *Manager) StorePath() string {
	if m == nil || m.store == nil {
		return ""
	}
	return m.store.Path
}

// ConfigError reports a broken/unreadable mcp.json. Statuses() intentionally
// returns best-effort data, so callers that show UI/prompt state should check
// this to avoid reporting "no servers" when the config is actually invalid.
func (m *Manager) ConfigError() error {
	if m == nil {
		return nil
	}
	_, err := m.loadFile()
	return err
}

// SetAIInstallMode updates settings.ai_install (confirm|auto|off). This is a
// user-facing setting; it is intentionally not exposed as an mcp_manage action
// so the model cannot disable its own confirmation gate.
func (m *Manager) SetAIInstallMode(mode string) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("mcp store not configured")
	}
	mode = strings.ToLower(strings.TrimSpace(mode))
	switch mode {
	case AIInstallConfirm, AIInstallAuto, AIInstallOff:
	default:
		return fmt.Errorf("unsupported ai_install mode %q (use confirm|auto|off)", mode)
	}
	f, err := m.loadFile()
	if err != nil {
		return err
	}
	f.Settings.AIInstall = mode
	return m.saveFile(f)
}

// Timeouts returns the current timeout settings (defaults applied).
func (m *Manager) Timeouts() Settings {
	f, err := m.loadFile()
	if err != nil {
		return DefaultSettings()
	}
	return f.Settings.withDefaults()
}

// SetTimeout updates one timeout setting ("connect"|"call"|"install", in
// seconds). Like ai_install, this is a user-facing setting (MCP menu,
// /mcp timeout, puru mcp timeout) and is deliberately not exposed as an
// mcp_manage action. Connect is used on the next connect/reconnect, call on
// the next tool call, and install as the floor for the connect window when a
// server is first added (its package may still need downloading).
func (m *Manager) SetTimeout(kind string, seconds int) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("mcp store not configured")
	}
	if seconds < MinTimeoutSeconds || seconds > MaxTimeoutSeconds {
		return fmt.Errorf("timeout %d out of range (1-%d seconds)", seconds, MaxTimeoutSeconds)
	}
	f, err := m.loadFile()
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "connect":
		f.Settings.ConnectTimeoutSeconds = seconds
	case "call":
		f.Settings.CallTimeoutSeconds = seconds
	case "install":
		f.Settings.InstallTimeoutSeconds = seconds
	default:
		return fmt.Errorf("unsupported timeout %q (use connect|call|install)", kind)
	}
	return m.saveFile(f)
}

// RestoreBackup replaces mcp.json with the last known good backup and reloads
// enabled servers.
func (m *Manager) RestoreBackup() error {
	if m == nil || m.store == nil {
		return fmt.Errorf("mcp store not configured")
	}
	if err := m.store.RestoreBackup(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return m.Refresh(ctx)
}

func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var first error
	for name, rt := range m.servers {
		if rt.session != nil {
			if err := rt.session.Close(); err != nil && first == nil {
				first = err
			}
			rt.session = nil
			rt.tools = nil
		}
		_ = name
	}
	m.byTool = map[string]ToolDescriptor{}
	return first
}

func (m *Manager) loadFile() (File, error) {
	if m == nil || m.store == nil {
		var f File
		f.normalize()
		return f, nil
	}
	return m.store.Load()
}

func (m *Manager) saveFile(f File) error {
	if m == nil || m.store == nil {
		return fmt.Errorf("mcp store not configured")
	}
	return m.store.Save(f)
}

// Refresh reloads config and reconnects changed/enabled servers. Best-effort.
func (m *Manager) Refresh(ctx context.Context) error {
	if m == nil {
		return nil
	}
	f, err := m.loadFile()
	if err != nil {
		return err
	}
	m.mu.Lock()
	// close removed/disabled servers
	for name, rt := range m.servers {
		cfg, ok := f.MCPServers[name]
		if !ok || !f.Settings.EnabledValue() || !cfg.EnabledValue() {
			if rt.session != nil {
				_ = rt.session.Close()
			}
			delete(m.servers, name)
		}
		_ = cfg
	}
	m.mu.Unlock()

	if !f.Settings.EnabledValue() {
		m.rebuildIndex()
		return nil
	}
	// connect enabled servers
	var errs []string
	names := make([]string, 0, len(f.MCPServers))
	for name := range f.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cfg := f.MCPServers[name]
		if !cfg.EnabledValue() {
			continue
		}
		if err := cfg.Validate(name); err != nil {
			m.setServerError(name, cfg, err)
			errs = append(errs, err.Error())
			continue
		}
		if err := m.ensureConnected(ctx, name, cfg, f.Settings); err != nil {
			m.setServerError(name, cfg, err)
			errs = append(errs, fmt.Sprintf("%s: %v", name, err))
		}
	}
	m.rebuildIndex()
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

func (m *Manager) setServerError(name string, cfg ServerConfig, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.servers[name]
	if rt == nil {
		rt = &serverRuntime{cfg: cfg}
		m.servers[name] = rt
	}
	rt.cfg = cfg
	rt.lastError = err.Error()
	rt.tools = nil
	if rt.session != nil {
		_ = rt.session.Close()
		rt.session = nil
	}
}

func (m *Manager) ensureConnected(ctx context.Context, name string, cfg ServerConfig, settings Settings) error {
	m.mu.Lock()
	rt := m.servers[name]
	if rt != nil && rt.session != nil {
		// already connected; update cfg
		rt.cfg = cfg
		m.mu.Unlock()
		return nil
	}
	m.mu.Unlock()

	tctx, cancel := context.WithTimeout(ctx, settings.ConnectTimeout())
	defer cancel()

	tb, err := buildTransport(cfg, m.workspace, m.configDir)
	if err != nil {
		return err
	}
	client := sdk.NewClient(&sdk.Implementation{Name: "puru-ai", Version: clientVersion}, nil)
	session, err := client.Connect(tctx, tb.transport, nil)
	if err != nil {
		return err
	}

	tools, err := m.listTools(tctx, session, name, cfg, settings)
	if err != nil {
		_ = session.Close()
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.servers[name]
	if old != nil && old.session != nil && old.session != session {
		_ = old.session.Close()
	}
	m.servers[name] = &serverRuntime{cfg: cfg, session: session, tools: tools}
	return nil
}

func (m *Manager) listTools(ctx context.Context, session *sdk.ClientSession, serverName string, cfg ServerConfig, settings Settings) ([]ToolDescriptor, error) {
	res, err := session.ListTools(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("list tools: %w", err)
	}
	allow := map[string]bool{}
	for _, n := range cfg.ToolsAllow {
		n = strings.TrimSpace(n)
		if n != "" {
			allow[n] = true
		}
	}
	deny := map[string]bool{}
	for _, n := range cfg.ToolsDeny {
		n = strings.TrimSpace(n)
		if n != "" {
			deny[n] = true
		}
	}
	max := settings.MaxToolsPerServer
	if max <= 0 {
		max = DefaultMaxToolsPerServer
	}
	out := make([]ToolDescriptor, 0, len(res.Tools))
	for _, t := range res.Tools {
		if t == nil || strings.TrimSpace(t.Name) == "" {
			continue
		}
		name := t.Name
		if len(allow) > 0 && !allow[name] {
			continue
		}
		if deny[name] {
			continue
		}
		out = append(out, ToolDescriptor{
			Server:      serverName,
			Name:        name,
			ExposedName: ExposedToolName(serverName, name),
			Description: strings.TrimSpace(t.Description),
			InputSchema: t.InputSchema,
		})
		if len(out) >= max {
			break
		}
	}
	return out, nil
}

func (m *Manager) rebuildIndex() {
	m.mu.Lock()
	defer m.mu.Unlock()
	by := map[string]ToolDescriptor{}
	// deterministic order
	names := make([]string, 0, len(m.servers))
	for n := range m.servers {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		rt := m.servers[n]
		for _, td := range rt.tools {
			// collision: keep first, rename later one with hash
			name := td.ExposedName
			if _, exists := by[name]; exists {
				name = ExposedToolName(td.Server+"_"+td.Name, "tool")
				td.ExposedName = name
			}
			by[name] = td
		}
	}
	m.byTool = by
}

// Descriptors returns all exposed MCP tools.
func (m *Manager) Descriptors() []ToolDescriptor {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ToolDescriptor, 0, len(m.byTool))
	for _, td := range m.byTool {
		out = append(out, td)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ExposedName < out[j].ExposedName })
	return out
}

func (m *Manager) Statuses() []ServerStatus {
	if m == nil {
		return nil
	}
	f, _ := m.loadFile()
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(f.MCPServers))
	for n := range f.MCPServers {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]ServerStatus, 0, len(names))
	for _, name := range names {
		cfg := f.MCPServers[name]
		st := ServerStatus{
			Name:      name,
			Transport: cfg.NormalizedTransport(),
			Enabled:   cfg.EnabledValue(),
		}
		if cfg.Command != "" {
			st.Command = cfg.Command
		}
		if cfg.URL != "" {
			st.URL = cfg.URL
		}
		if rt := m.servers[name]; rt != nil {
			st.Connected = rt.session != nil
			st.LastError = rt.lastError
			st.ToolCount = len(rt.tools)
			for _, t := range rt.tools {
				st.Tools = append(st.Tools, t.Name)
			}
		}
		out = append(out, st)
	}
	return out
}

// CallTool calls an MCP tool by exposed name. If the cached session turns out
// to be dead (server restarted, session expired, or a broken transport stream),
// it drops that session, reconnects once, and retries the call.
func (m *Manager) CallTool(ctx context.Context, exposedName string, args map[string]any) (string, error) {
	if m == nil {
		return "", fmt.Errorf("mcp manager not configured")
	}
	m.mu.Lock()
	td, ok := m.byTool[exposedName]
	rt := m.servers[td.Server]
	var session *sdk.ClientSession
	if rt != nil {
		session = rt.session
	}
	m.mu.Unlock()
	if !ok {
		return "", fmt.Errorf("unknown MCP tool %q (try mcp_manage action=list)", exposedName)
	}

	f, _ := m.loadFile()
	timeout := f.Settings.CallTimeout()
	if timeout <= 0 {
		timeout = time.Duration(DefaultCallTimeoutSeconds) * time.Second
	}

	if session == nil {
		s, err := m.reconnectSession(ctx, td.Server)
		if err != nil {
			return "", err
		}
		session = s
	}

	res, err := callToolWithTimeout(ctx, session, timeout, td.Name, args)
	if err == nil {
		return flattenResult(res)
	}
	if ctx.Err() != nil || !isDeadSessionError(err) {
		return "", err
	}

	// The connection is gone: rebuild the session and retry once. This makes
	// transient server restarts/session expiry self-healing instead of leaving
	// the manager stuck with a dead session forever.
	m.dropSession(td.Server, session)
	fresh, rerr := m.reconnectSession(ctx, td.Server)
	if rerr != nil {
		return "", fmt.Errorf("%w (reconnect failed: %v)", err, rerr)
	}
	res, err = callToolWithTimeout(ctx, fresh, timeout, td.Name, args)
	if err != nil {
		return "", err
	}
	return flattenResult(res)
}

func callToolWithTimeout(ctx context.Context, session *sdk.ClientSession, timeout time.Duration, name string, args map[string]any) (*sdk.CallToolResult, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return session.CallTool(cctx, &sdk.CallToolParams{
		Name:      name,
		Arguments: args,
	})
}

// isDeadSessionError reports whether err means the underlying MCP session can
// no longer be used and must be rebuilt.
func isDeadSessionError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, sdk.ErrConnectionClosed) || errors.Is(err, sdk.ErrSessionMissing) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "connection closed") ||
		strings.Contains(msg, "session not found") ||
		strings.Contains(msg, "standalone sse stream")
}

// dropSession closes and forgets the cached session for server when it is
// still the one that failed (another goroutine may already have replaced it).
func (m *Manager) dropSession(server string, session *sdk.ClientSession) {
	if session == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.servers[server]
	if rt == nil || rt.session != session {
		return
	}
	_ = rt.session.Close()
	rt.session = nil
}

// reconnectSession connects server from the current config, replacing any
// cached (including dead) session, and returns the fresh session.
func (m *Manager) reconnectSession(ctx context.Context, server string) (*sdk.ClientSession, error) {
	m.mu.Lock()
	if rt := m.servers[server]; rt != nil && rt.session != nil {
		_ = rt.session.Close()
		rt.session = nil
	}
	m.mu.Unlock()

	f, err := m.loadFile()
	if err != nil {
		return nil, err
	}
	cfg, ok := f.MCPServers[server]
	if !ok || !cfg.EnabledValue() || !f.Settings.EnabledValue() {
		return nil, fmt.Errorf("mcp server %q is not enabled", server)
	}
	if err := m.ensureConnected(ctx, server, cfg, f.Settings); err != nil {
		return nil, err
	}
	m.rebuildIndex()
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt := m.servers[server]; rt != nil && rt.session != nil {
		return rt.session, nil
	}
	return nil, fmt.Errorf("mcp server %q not connected", server)
}

func (m *Manager) Catalog() string {
	statuses := m.Statuses()
	if len(statuses) == 0 {
		return "No MCP servers configured. Use mcp_manage action=add to install one (after user confirmation)."
	}
	var b strings.Builder
	b.WriteString("MCP servers:\n")
	for _, s := range statuses {
		fmt.Fprintf(&b, "- %s [%s] enabled=%v connected=%v tools=%d\n", s.Name, s.Transport, s.Enabled, s.Connected, s.ToolCount)
		if s.Command != "" {
			fmt.Fprintf(&b, "  command: %s\n", s.Command)
		}
		if s.URL != "" {
			fmt.Fprintf(&b, "  url: %s\n", s.URL)
		}
		if s.LastError != "" {
			fmt.Fprintf(&b, "  last_error: %s\n", truncate(s.LastError, 300))
		}
		if len(s.Tools) > 0 {
			fmt.Fprintf(&b, "  tools: %s\n", strings.Join(s.Tools, ", "))
		}
	}
	return b.String()
}

func (m *Manager) AddServer(ctx context.Context, name string, cfg ServerConfig) (ServerStatus, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return ServerStatus{}, fmt.Errorf("server name is required")
	}
	if err := cfg.Validate(name); err != nil {
		return ServerStatus{}, err
	}
	f, err := m.loadFile()
	if err != nil {
		return ServerStatus{}, err
	}
	if f.MCPServers == nil {
		f.MCPServers = map[string]ServerConfig{}
	}
	f.MCPServers[name] = cfg
	if err := m.saveFile(f); err != nil {
		return ServerStatus{}, err
	}
	// Connect best-effort. A first connect may still be downloading the
	// server package (e.g. npx -y), so honor install_timeout as a floor for
	// the connect window on this path.
	connectSettings := f.Settings
	if f.Settings.InstallTimeoutSeconds > connectSettings.ConnectTimeoutSeconds {
		connectSettings.ConnectTimeoutSeconds = f.Settings.InstallTimeoutSeconds
	}
	if f.Settings.EnabledValue() && cfg.EnabledValue() {
		if err := m.ensureConnected(ctx, name, cfg, connectSettings); err != nil {
			m.setServerError(name, cfg, err)
			// keep saved config but report error
			m.rebuildIndex()
			st := m.statusByName(name)
			return st, err
		}
	}
	m.rebuildIndex()
	return m.statusByName(name), nil
}

func (m *Manager) RemoveServer(name string) error {
	name = strings.TrimSpace(name)
	f, err := m.loadFile()
	if err != nil {
		return err
	}
	if _, ok := f.MCPServers[name]; !ok {
		return fmt.Errorf("mcp server %q not found", name)
	}
	delete(f.MCPServers, name)
	if err := m.saveFile(f); err != nil {
		return err
	}
	m.mu.Lock()
	if rt := m.servers[name]; rt != nil && rt.session != nil {
		_ = rt.session.Close()
	}
	delete(m.servers, name)
	m.mu.Unlock()
	m.rebuildIndex()
	return nil
}

func (m *Manager) SetEnabled(ctx context.Context, name string, enabled bool) (ServerStatus, error) {
	name = strings.TrimSpace(name)
	f, err := m.loadFile()
	if err != nil {
		return ServerStatus{}, err
	}
	cfg, ok := f.MCPServers[name]
	if !ok {
		return ServerStatus{}, fmt.Errorf("mcp server %q not found", name)
	}
	cfg.Enabled = &enabled
	f.MCPServers[name] = cfg
	if err := m.saveFile(f); err != nil {
		return ServerStatus{}, err
	}
	if !enabled {
		m.mu.Lock()
		if rt := m.servers[name]; rt != nil && rt.session != nil {
			_ = rt.session.Close()
			rt.session = nil
			rt.tools = nil
		}
		m.mu.Unlock()
		m.rebuildIndex()
		return m.statusByName(name), nil
	}
	if err := m.ensureConnected(ctx, name, cfg, f.Settings); err != nil {
		m.setServerError(name, cfg, err)
		m.rebuildIndex()
		return m.statusByName(name), err
	}
	m.rebuildIndex()
	return m.statusByName(name), nil
}

func (m *Manager) Restart(ctx context.Context, name string) (ServerStatus, error) {
	name = strings.TrimSpace(name)
	f, err := m.loadFile()
	if err != nil {
		return ServerStatus{}, err
	}
	cfg, ok := f.MCPServers[name]
	if !ok {
		return ServerStatus{}, fmt.Errorf("mcp server %q not found", name)
	}
	m.mu.Lock()
	if rt := m.servers[name]; rt != nil && rt.session != nil {
		_ = rt.session.Close()
		rt.session = nil
		rt.tools = nil
	}
	m.mu.Unlock()
	if !cfg.EnabledValue() {
		return m.statusByName(name), nil
	}
	if err := m.ensureConnected(ctx, name, cfg, f.Settings); err != nil {
		m.setServerError(name, cfg, err)
		m.rebuildIndex()
		return m.statusByName(name), err
	}
	m.rebuildIndex()
	return m.statusByName(name), nil
}

func (m *Manager) statusByName(name string) ServerStatus {
	for _, s := range m.Statuses() {
		if s.Name == name {
			return s
		}
	}
	return ServerStatus{Name: name}
}

// Runtimes reports which common MCP launchers are available.
func (m *Manager) Runtimes() map[string]string {
	candidates := []string{"npx", "npm", "node", "uvx", "uv", "python", "python3", "pip", "docker", "bun", "deno"}
	out := map[string]string{}
	for _, c := range candidates {
		p, err := exec.LookPath(c)
		if err == nil {
			out[c] = p
		}
	}
	return out
}

func (m *Manager) AIInstallMode() string {
	f, err := m.loadFile()
	if err != nil {
		return AIInstallConfirm
	}
	mode := strings.ToLower(strings.TrimSpace(f.Settings.AIInstall))
	if mode == "" {
		return AIInstallConfirm
	}
	return mode
}

func (m *Manager) IsLauncherAllowed(cmd string) bool {
	f, err := m.loadFile()
	if err != nil {
		return false
	}
	cmd = strings.TrimSpace(strings.ToLower(filepathBase(cmd)))
	allowed := f.Settings.AllowLaunchers
	if len(allowed) == 0 {
		allowed = DefaultSettings().AllowLaunchers
	}
	for _, a := range allowed {
		a = strings.TrimSpace(strings.ToLower(a))
		if a == "" {
			continue
		}
		if cmd == a || cmd == a+".cmd" || cmd == a+".exe" || cmd == a+".bat" {
			return true
		}
	}
	return false
}

func filepathBase(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (m *Manager) ToolNames(server string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	rt := m.servers[server]
	if rt == nil {
		return nil
	}
	out := make([]string, 0, len(rt.tools))
	for _, t := range rt.tools {
		out = append(out, t.Name)
	}
	sort.Strings(out)
	return out
}

// Logf logs to std logger with mcp prefix.
func Logf(format string, args ...any) {
	log.Printf("[mcp] "+format, args...)
}
