// Package config loads PURU-AI settings from a single JSON file.
//
// Default location: $HOME/.puru/config.json (for root: /root/.puru/config.json).
// Override the path with --config flag or PURU_CONFIG env.
// At startup, TELEGRAM_BOT_TOKEN, PURU_HOST, and PURU_PORT override the
// matching config file fields (only those three env vars are read).
// No web UI.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Embed IANA timezone database so Asia/Jakarta loads on hosts without system zoneinfo (npm binaries, Termux, minimal VPS, Windows).

	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

// Environment variables applied as config overrides by Load.
const (
	EnvTelegramBotToken = "TELEGRAM_BOT_TOKEN"
	EnvHost             = "PURU_HOST"
	EnvPort             = "PURU_PORT"
)

const (
	DefaultMaxIterations        = 500
	DefaultHistoryTokLimit      = 30000 // legacy fallback when compaction is unset
	DefaultCompactAtPercent     = 75
	DefaultKeepPercent          = 10
	DefaultAssumedContextWindow = 40000
	DefaultExecTimeoutSec       = 60
	MaxExecTimeoutSec           = 300
	// DefaultHealthHost/Port: HTTP health check only (GET /health).
	DefaultHealthHost = "0.0.0.0"
	DefaultHealthPort = 8080
	// DefaultToolsPreview: show live tool calls via message edits.
	DefaultToolsPreview = true
	// DefaultLoopDelaySeconds: pause between agent loop iterations.
	DefaultLoopDelaySeconds = 3
	MaxLoopDelaySeconds     = 60
	// DefaultExecMemoryMB: RAM budget per exec process group (default = minimum 64MB).
	// Over-budget groups are killed. Required on small VPS.
	DefaultExecMemoryMB = 64
	MinExecMemoryMB     = 64
	// DefaultTimezone is the IANA name used for wall-clock schedules.
	// Jobs may override it per job; empty config falls back here.
	DefaultTimezone = "Asia/Jakarta"
	// DefaultLanguage is the UI/command language.
	DefaultLanguage = "en"
	// DefaultGoalMaxRounds is the goal continuation backstop.
	DefaultGoalMaxRounds = 10
	// MaxGoalMaxRounds caps goal.max_rounds to prevent runaway loops.
	MaxGoalMaxRounds = 50
	// DefaultGoalMaxStalls pauses a goal after repeated no-progress rounds.
	DefaultGoalMaxStalls = 3
	// DefaultTemperature is the chat sampling temperature when the config
	// omits model.temperature. An explicit 0 means "provider default" (no
	// temperature sent to the API).
	DefaultTemperature = 0.7
)

// ModelProvider identifies the LLM backend.
type ModelProvider string

const (
	ProviderOpenAI ModelProvider = "openai"
	ProviderGenAI  ModelProvider = "genai"
)

// NormalizeModelProvider canonicalizes provider names and aliases.
func NormalizeModelProvider(s string) ModelProvider {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "openai", "openai-compatible", "openaicompatible":
		return ProviderOpenAI
	case "genai", "gemini", "google", "google-genai":
		return ProviderGenAI
	default:
		return ModelProvider(strings.ToLower(strings.TrimSpace(s)))
	}
}

// ToolsMethod selects how tool calls are exchanged with the model.
type ToolsMethod string

const (
	ToolsNative ToolsMethod = "native"
	ToolsPuru   ToolsMethod = "puru"
	ToolsMorph  ToolsMethod = "morph"
)

// NormalizeToolsMethod canonicalizes tools method names. Empty defaults to native.
func NormalizeToolsMethod(s string) ToolsMethod {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "native":
		return ToolsNative
	case "puru", "purutools", "puru-parser":
		return ToolsPuru
	case "morph", "morphxml", "morph-xml":
		return ToolsMorph
	default:
		return ToolsMethod(strings.ToLower(strings.TrimSpace(s)))
	}
}

// ModelEntry describes one selectable model. It may be configured as a string
// shorthand ("gpt-4o-mini") or an object with per-entry overrides.
type ModelEntry struct {
	Name          string        `json:"name,omitempty"`
	Provider      ModelProvider `json:"provider,omitempty"`
	Model         string        `json:"model,omitempty"`
	BaseURL       string        `json:"base_url,omitempty"`
	APIKey        string        `json:"api_key,omitempty"`
	ToolsMethod   ToolsMethod   `json:"tools_method,omitempty"`
	ContextWindow int           `json:"context_window,omitempty"`
}

// UnmarshalJSON accepts "model-name" or an object form.
func (e *ModelEntry) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err == nil {
		e.Name = strings.TrimSpace(s)
		e.Model = strings.TrimSpace(s)
		e.Provider = ""
		e.BaseURL = ""
		e.APIKey = ""
		e.ToolsMethod = ""
		return nil
	}
	type rawEntry struct {
		Name          string `json:"name"`
		Alias         string `json:"alias"`
		Provider      string `json:"provider"`
		Model         string `json:"model"`
		BaseURL       string `json:"base_url"`
		APIKey        string `json:"api_key"`
		APIKeyAlt     string `json:"apikey"`
		ToolsMethod   string `json:"tools_method"`
		ContextWindow int    `json:"context_window"`
	}
	var r rawEntry
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	name := strings.TrimSpace(r.Name)
	if name == "" {
		name = strings.TrimSpace(r.Alias)
	}
	model := strings.TrimSpace(r.Model)
	if name == "" {
		name = model
	}
	if model == "" {
		model = name
	}
	e.Name = name
	e.Model = model
	e.Provider = NormalizeModelProvider(r.Provider)
	if strings.TrimSpace(r.Provider) == "" {
		e.Provider = ""
	}
	e.BaseURL = strings.TrimSpace(r.BaseURL)
	e.APIKey = strings.TrimSpace(r.APIKey)
	if e.APIKey == "" {
		e.APIKey = strings.TrimSpace(r.APIKeyAlt)
	}
	if strings.TrimSpace(r.ToolsMethod) != "" {
		e.ToolsMethod = NormalizeToolsMethod(r.ToolsMethod)
	} else {
		e.ToolsMethod = ""
	}
	if r.ContextWindow > 0 {
		e.ContextWindow = r.ContextWindow
	}
	return nil
}

// MarshalJSON writes a stable object form for configured entries.
func (e ModelEntry) MarshalJSON() ([]byte, error) {
	type out struct {
		Name          string `json:"name"`
		Provider      string `json:"provider,omitempty"`
		Model         string `json:"model,omitempty"`
		BaseURL       string `json:"base_url,omitempty"`
		APIKey        string `json:"api_key,omitempty"`
		ToolsMethod   string `json:"tools_method,omitempty"`
		ContextWindow int    `json:"context_window,omitempty"`
	}
	o := out{Name: e.Name, Model: e.Model, BaseURL: e.BaseURL, APIKey: e.APIKey, ContextWindow: e.ContextWindow}
	if e.Provider != "" {
		o.Provider = string(e.Provider)
	}
	if e.ToolsMethod != "" {
		o.ToolsMethod = string(e.ToolsMethod)
	}
	return json.Marshal(o)
}

// ModelConfig configures one or more LLM endpoints. Legacy single-endpoint
// fields (base_url/api_key/model) remain supported and are used as defaults.
type ModelConfig struct {
	Provider    ModelProvider `json:"provider,omitempty"`
	BaseURL     string        `json:"base_url,omitempty"`
	APIKey      string        `json:"api_key,omitempty"`
	Model       string        `json:"model,omitempty"`
	Default     string        `json:"default,omitempty"`
	Temperature *float64      `json:"temperature"`
	ToolsMethod ToolsMethod   `json:"tools_method,omitempty"`
	Models      []ModelEntry  `json:"models,omitempty"`
}

// EffectiveTemperature resolves the configured chat temperature. An omitted
// value uses DefaultTemperature; an explicit 0 means the provider default
// (nothing is sent to the API); positive values are used as-is.
func (c ModelConfig) EffectiveTemperature() float64 {
	if c.Temperature == nil {
		return DefaultTemperature
	}
	return *c.Temperature
}

// ResolvedModel is a validated, runnable model entry with inherited defaults.
type ResolvedModel struct {
	Name          string
	Provider      ModelProvider
	Model         string
	BaseURL       string
	APIKey        string
	ToolsMethod   ToolsMethod
	ContextWindow int
}

// DefaultProvider returns the configured top-level provider (default openai).
func (c ModelConfig) DefaultProvider() ModelProvider {
	p := NormalizeModelProvider(string(c.Provider))
	if p == "" {
		return ProviderOpenAI
	}
	return p
}

// ResolvedModels returns validated model entries with inherited defaults.
// Legacy configs without model.models resolve to a single entry from
// base_url/api_key/model.
func (c ModelConfig) ResolvedModels() ([]ResolvedModel, error) {
	topProvider := c.DefaultProvider()
	switch topProvider {
	case ProviderOpenAI, ProviderGenAI:
	default:
		return nil, fmt.Errorf("model.provider must be openai or genai")
	}
	topMethod := NormalizeToolsMethod(string(c.ToolsMethod))
	switch topMethod {
	case ToolsNative, ToolsPuru, ToolsMorph:
	default:
		return nil, fmt.Errorf("model.tools_method must be native, puru, or morph")
	}

	raw := c.Models
	if len(raw) == 0 {
		legacyModel := strings.TrimSpace(c.Model)
		if legacyModel == "" {
			return nil, fmt.Errorf("model.model is required")
		}
		raw = []ModelEntry{{Name: legacyModel, Model: legacyModel, Provider: topProvider}}
	}

	out := make([]ResolvedModel, 0, len(raw))
	seen := map[string]string{}
	for i, e := range raw {
		name := strings.TrimSpace(e.Name)
		model := strings.TrimSpace(e.Model)
		if name == "" {
			name = model
		}
		if model == "" {
			model = name
		}
		if name == "" {
			return nil, fmt.Errorf("model.models[%d]: name/model is required", i)
		}
		provider := topProvider
		if strings.TrimSpace(string(e.Provider)) != "" {
			provider = NormalizeModelProvider(string(e.Provider))
		}
		switch provider {
		case ProviderOpenAI, ProviderGenAI:
		default:
			return nil, fmt.Errorf("model.models[%d] (%s): provider must be openai or genai", i, name)
		}

		method := topMethod
		if strings.TrimSpace(string(e.ToolsMethod)) != "" {
			method = NormalizeToolsMethod(string(e.ToolsMethod))
		}
		switch method {
		case ToolsNative, ToolsPuru, ToolsMorph:
		default:
			return nil, fmt.Errorf("model.models[%d] (%s): tools_method must be native, puru, or morph", i, name)
		}

		key := strings.ToLower(name)
		if prev, ok := seen[key]; ok {
			return nil, fmt.Errorf("model.models: duplicate name %q (also %q)", name, prev)
		}
		seen[key] = name

		baseURL := strings.TrimSpace(e.BaseURL)
		apiKey := strings.TrimSpace(e.APIKey)
		if baseURL == "" && provider == topProvider {
			baseURL = strings.TrimSpace(c.BaseURL)
		}
		if apiKey == "" && provider == topProvider {
			apiKey = strings.TrimSpace(c.APIKey)
		}

		if provider == ProviderOpenAI && baseURL == "" {
			return nil, fmt.Errorf("model.models[%d] (%s): base_url is required for openai", i, name)
		}
		if provider == ProviderGenAI && apiKey == "" {
			return nil, fmt.Errorf("model.models[%d] (%s): api_key is required for genai", i, name)
		}

		out = append(out, ResolvedModel{
			Name:          name,
			Provider:      provider,
			Model:         model,
			BaseURL:       baseURL,
			APIKey:        apiKey,
			ToolsMethod:   method,
			ContextWindow: e.ContextWindow,
		})
	}
	return out, nil
}

// DefaultModelName returns the configured default model alias.
func (c ModelConfig) DefaultModelName() (string, error) {
	models, err := c.ResolvedModels()
	if err != nil {
		return "", err
	}
	if len(models) == 0 {
		return "", fmt.Errorf("model.models is required")
	}
	def := strings.TrimSpace(c.Default)
	if def == "" {
		legacy := strings.TrimSpace(c.Model)
		if legacy != "" {
			for _, m := range models {
				if strings.EqualFold(m.Name, legacy) || strings.EqualFold(m.Model, legacy) {
					return m.Name, nil
				}
			}
		}
		return models[0].Name, nil
	}
	for _, m := range models {
		if strings.EqualFold(m.Name, def) || strings.EqualFold(m.Model, def) {
			return m.Name, nil
		}
	}
	return "", fmt.Errorf("model.default %q not found in model.models", def)
}

// AIStudioSearchConfig is the third-party web_search provider via Google
// AI Studio (Gemini API with googleSearch grounding). Disabled by default:
// web_search is removed from the tool list unless active is true.
type AIStudioSearchConfig struct {
	Active bool   `json:"active"`
	Model  string `json:"model"`
	APIKey string `json:"api_key"`
}

// UnmarshalJSON accepts both "api_key" and "apikey" spellings.
func (s *AIStudioSearchConfig) UnmarshalJSON(b []byte) error {
	type rawAIStudio struct {
		Active    bool   `json:"active"`
		Model     string `json:"model"`
		APIKey    string `json:"api_key"`
		APIKeyAlt string `json:"apikey"`
	}
	var r rawAIStudio
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	s.Active = r.Active
	s.Model = r.Model
	s.APIKey = r.APIKey
	if strings.TrimSpace(s.APIKey) == "" {
		s.APIKey = r.APIKeyAlt
	}
	return nil
}

// Ready reports whether aistudio can serve: active + model + key.
func (s AIStudioSearchConfig) Ready() bool {
	if !s.Active {
		return false
	}
	if strings.TrimSpace(s.Model) == "" {
		return false
	}
	return strings.TrimSpace(s.APIKey) != ""
}

// ExaSearchConfig is the Exa web_search provider (POST /search with
// x-api-key header). Disabled by default. Only api_key is required.
type ExaSearchConfig struct {
	Active bool   `json:"active"`
	APIKey string `json:"api_key"`
}

// UnmarshalJSON accepts both "api_key" and "apikey" spellings.
func (s *ExaSearchConfig) UnmarshalJSON(b []byte) error {
	type rawExa struct {
		Active    bool   `json:"active"`
		APIKey    string `json:"api_key"`
		APIKeyAlt string `json:"apikey"`
	}
	var r rawExa
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	s.Active = r.Active
	s.APIKey = r.APIKey
	if strings.TrimSpace(s.APIKey) == "" {
		s.APIKey = r.APIKeyAlt
	}
	return nil
}

// Ready reports whether exa can serve: active + api key.
func (s ExaSearchConfig) Ready() bool {
	if !s.Active {
		return false
	}
	return strings.TrimSpace(s.APIKey) != ""
}

// WebSearchConfig groups web_search providers. Order is fixed:
// aistudio (0), exa (1). When both are active, aistudio is tried first
// and exa is the fallback if aistudio errors (and vice versa — first
// active error falls through to the next active one).
type WebSearchConfig struct {
	AIStudio AIStudioSearchConfig `json:"aistudio"`
	Exa      ExaSearchConfig      `json:"exa"`
}

// CompactionConfig controls when history is summarized and how much recent
// history is kept verbatim. Percentages are relative to the model context
// window (or DefaultAssumedContextWindow when unknown).
type CompactionConfig struct {
	CompactAtPercent int `json:"compact_at_percent,omitempty"`
	KeepPercent      int `json:"keep_percent,omitempty"`
}

// GoalConfig controls LLM-based goal detection, judging, and continuation.
type GoalConfig struct {
	// Enabled turns automatic goal classification/judging on. Default true when unset.
	Enabled   *bool  `json:"enabled,omitempty"`
	MaxRounds int    `json:"max_rounds,omitempty"`
	MaxStalls int    `json:"max_stalls,omitempty"`
	Model     string `json:"model,omitempty"`
}

// UpdateConfig controls self-update checks and staged updates.
type UpdateConfig struct {
	Enabled            *bool  `json:"enabled,omitempty"`
	Repo               string `json:"repo,omitempty"`
	Channel            string `json:"channel,omitempty"`
	AutoCheck          *bool  `json:"auto_check,omitempty"`
	CheckIntervalHours int    `json:"check_interval_hours,omitempty"`
	AutoInstall        bool   `json:"auto_install"`
}

func (c *UpdateConfig) UpdateEnabled() bool {
	if c == nil || c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

func (c *UpdateConfig) AutoCheckEnabled() bool {
	if c == nil || c.AutoCheck == nil {
		return true
	}
	return *c.AutoCheck
}

func (c *Config) EffectiveUpdateConfig() UpdateConfig {
	u := UpdateConfig{}
	if c != nil && c.Update != nil {
		u = *c.Update
	}
	enabled := u.UpdateEnabled()
	u.Enabled = &enabled
	autoCheck := u.AutoCheckEnabled()
	u.AutoCheck = &autoCheck
	if strings.TrimSpace(u.Repo) == "" {
		u.Repo = "purujawa06-bot/PURU-AI"
	}
	if strings.TrimSpace(u.Channel) == "" {
		u.Channel = "stable"
	}
	if u.CheckIntervalHours <= 0 {
		u.CheckIntervalHours = 6
	}
	return u
}

// NormalizeLanguage canonicalizes UI language. Empty/unknown defaults to en.
func NormalizeLanguage(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "id", "indonesia", "id-id", "in":
		return "id"
	default:
		return DefaultLanguage
	}
}

// GoalEnabled reports whether LLM goal detection/judging is enabled (default true).
func (c *GoalConfig) GoalEnabled() bool {
	if c == nil || c.Enabled == nil {
		return true
	}
	return *c.Enabled
}

// EffectiveGoalConfig returns goal settings with defaults applied.
func (c *Config) EffectiveGoalConfig() GoalConfig {
	g := GoalConfig{}
	if c != nil && c.Goal != nil {
		g = *c.Goal
	}
	enabled := g.GoalEnabled()
	g.Enabled = &enabled
	if g.MaxRounds <= 0 {
		g.MaxRounds = DefaultGoalMaxRounds
	}
	if g.MaxRounds > MaxGoalMaxRounds {
		g.MaxRounds = MaxGoalMaxRounds
	}
	if g.MaxStalls <= 0 {
		g.MaxStalls = DefaultGoalMaxStalls
	}
	g.Model = strings.TrimSpace(g.Model)
	return g
}

// Language returns the normalized UI language.
func (c *Config) Language() string {
	if c == nil {
		return DefaultLanguage
	}
	return NormalizeLanguage(c.Lang)
}

type Config struct {
	TelegramBotToken string `json:"telegram_bot_token"`
	// TelegramAllowedUsers: Telegram user ID allowlist. Empty = everyone allowed.
	TelegramAllowedUsers []int64     `json:"telegram_allowed_users"`
	Model                ModelConfig `json:"model"`
	Workspace            string      `json:"workspace"`
	// RestrictWorkspace jails the agent inside Workspace: file tools reject
	// absolute paths / ../ escapes outside it, and exec runs with Dir forced
	// inside it.
	RestrictWorkspace bool `json:"restrict_workspace"`
	MaxIterations     int  `json:"max_iterations"`
	// HistoryTokenLimit is the legacy compaction trigger. New configs use
	// Compaction. When Compaction is unset and this is set, it is used as-is
	// for backward compatibility.
	HistoryTokenLimit int               `json:"history_token_limit,omitempty"`
	Compaction        *CompactionConfig `json:"compaction,omitempty"`
	// Host/Port for the HTTP health check only (GET /health).
	Host string `json:"host"`
	Port int    `json:"port"`
	// ToolsPreview: when true (default), the bot live-displays tool calls
	// via message edits. Pointer so unset means true.
	ToolsPreview *bool `json:"tools_preview"`
	// LoopDelaySeconds: pause between agent loop iterations (default 3, max 60).
	LoopDelaySeconds int `json:"loop_delay_seconds"`
	// ExecMemoryMB: RAM budget per exec command (default = min 64).
	// Over-budget process groups are killed (linux).
	ExecMemoryMB int `json:"exec_memory_mb"`
	// SkillsMode controls skill injection into the system prompt,
	// picoclaw turn_profile.skills-like: "" or "default" = full catalog +
	// frontmatter active skills; "off" = no skills in prompt; "custom" =
	// only SkillsAllow entries appear.
	SkillsMode string `json:"skills_mode"`
	// SkillsAllow is the skill allowlist used when SkillsMode is "custom".
	SkillsAllow []string `json:"skills_allow"`
	// Timezone is the IANA name for wall-clock schedules (default Asia/Jakarta).
	// Jobs may override it per job. Empty means the default.
	Timezone string `json:"timezone"`
	// Lang selects UI/command language: "en" (default) or "id".
	Lang string `json:"lang,omitempty"`
	// Goal configures LLM goal detection, judging, and continuation loop.
	Goal *GoalConfig `json:"goal,omitempty"`
	// Update controls self-update checks and staged updates.
	Update *UpdateConfig `json:"update,omitempty"`
	// WebSearch groups third-party web_search providers. Optional: when
	// absent or inactive, the web_search tool is removed from the tool list.
	WebSearch WebSearchConfig `json:"web_search"`
	ConfigDir string          `json:"-"`
	// ConfigPath is the file path this config was loaded from.
	ConfigPath string `json:"-"`
	// Warnings are non-fatal config format issues detected at load time
	// (unknown keys, legacy format). Check/doctor treat them as errors.
	Warnings []string `json:"-"`
}

// DefaultDir returns $HOME/.puru (/root/.puru for root).
func DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = "/root"
	}
	return filepath.Join(home, ".puru")
}

// DefaultPath returns the default config.json path.
func DefaultPath() string { return filepath.Join(DefaultDir(), "config.json") }

// ModelConfigured reports whether the config contains a usable AI model.
// A completely empty model block means "not configured yet" (allowed for token-only setup).
// A partially filled model block is considered configured and will be validated by Load/ValidateModel.
func (c *Config) ModelConfigured() bool {
	if c == nil {
		return false
	}
	return c.Model.hasAnyModelConfig()
}

func (m ModelConfig) hasAnyModelConfig() bool {
	// Consider configured only when a model identity is present.
	// This allows /settings to save partial drafts (provider/key/base_url) before
	// the default model name is set.
	if strings.TrimSpace(m.Model) != "" || strings.TrimSpace(m.Default) != "" {
		return true
	}
	if len(m.Models) > 0 {
		return true
	}
	return false
}

// ValidateModel checks model configuration. It returns nil when model is not configured.
func (c *Config) ValidateModel() error {
	if c == nil || !c.ModelConfigured() {
		return nil
	}
	if _, err := c.Model.ResolvedModels(); err != nil {
		return err
	}
	if _, err := c.Model.DefaultModelName(); err != nil {
		return err
	}
	return nil
}

// ResolvePath applies flag > env > default precedence.
func ResolvePath(flagPath string) string {
	if flagPath != "" {
		return flagPath
	}
	if v := os.Getenv("PURU_CONFIG"); v != "" {
		return v
	}
	return DefaultPath()
}

// Load reads config from path (or the default when empty), applies optional
// env overrides (TELEGRAM_BOT_TOKEN, PURU_HOST, PURU_PORT), fills defaults,
// validates, and ensures workspace + history dirs exist.
// Fast: single small JSON read.
// When the file is missing, a token-only config can boot from
// TELEGRAM_BOT_TOKEN; the first /settings save writes the file.
func Load(path string) (*Config, error) {
	return load(path, true)
}

// LoadFile reads config from path like Load but ignores env overrides. The
// bot's save/reload path uses it so edits made via /settings take effect
// immediately even for fields that were seeded from env at startup.
func LoadFile(path string) (*Config, error) {
	return load(path, false)
}

func load(path string, applyEnv bool) (*Config, error) {
	if path == "" {
		path = DefaultPath()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) && applyEnv && strings.TrimSpace(os.Getenv(EnvTelegramBotToken)) != "" {
			raw = []byte("{}")
		} else {
			return nil, fmt.Errorf("read config %s: %w (copy from example.config.json or set %s env)", path, err, EnvTelegramBotToken)
		}
	}
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("config %s is not valid JSON: %w", path, err)
	}
	if report, err := Inspect(raw); err == nil {
		c.Warnings = report.Messages()
	}
	if len(c.TelegramAllowedUsers) == 0 {
		c.Warnings = append(c.Warnings, WarnAllowlistEmpty)
	}
	c.ConfigDir = filepath.Dir(path)
	c.ConfigPath = path
	if applyEnv {
		if err := applyEnvOverrides(&c); err != nil {
			return nil, err
		}
	}

	if strings.TrimSpace(c.TelegramBotToken) == "" {
		return nil, fmt.Errorf("config %s: telegram_bot_token is required (set it in config or %s env)", path, EnvTelegramBotToken)
	}
	c.Model.Provider = c.Model.DefaultProvider()
	c.Model.BaseURL = strings.TrimSpace(c.Model.BaseURL)
	c.Model.APIKey = strings.TrimSpace(c.Model.APIKey)
	c.Model.Model = strings.TrimSpace(c.Model.Model)
	c.Model.Default = strings.TrimSpace(c.Model.Default)
	if c.ModelConfigured() {
		if _, err := c.Model.ResolvedModels(); err != nil {
			return nil, fmt.Errorf("config %s: %w", path, err)
		}
		if def, err := c.Model.DefaultModelName(); err != nil {
			return nil, fmt.Errorf("config %s: %w", path, err)
		} else if c.Model.Default == "" {
			c.Model.Default = def
		}
	}
	if c.MaxIterations <= 0 {
		c.MaxIterations = DefaultMaxIterations
	}
	// Legacy configs without compaction: keep explicit history_token_limit.
	// New configs leave it 0 and rely on compaction percentages.
	if c.Host == "" {
		c.Host = DefaultHealthHost
	}
	if c.Port <= 0 {
		c.Port = DefaultHealthPort
	}
	if c.LoopDelaySeconds <= 0 {
		c.LoopDelaySeconds = DefaultLoopDelaySeconds
	}
	if c.LoopDelaySeconds > MaxLoopDelaySeconds {
		c.LoopDelaySeconds = MaxLoopDelaySeconds
	}
	if c.ExecMemoryMB <= 0 {
		c.ExecMemoryMB = DefaultExecMemoryMB
	}
	if c.ExecMemoryMB < MinExecMemoryMB {
		c.ExecMemoryMB = MinExecMemoryMB
	}
	if c.Workspace == "" {
		c.Workspace = filepath.Join(DefaultDir(), "workspace")
	}
	switch workspace.NormalizeSkillsMode(c.SkillsMode) {
	case workspace.SkillsModeDefault, workspace.SkillsModeOff, workspace.SkillsModeCustom:
		c.SkillsMode = workspace.NormalizeSkillsMode(c.SkillsMode)
	default:
		return nil, fmt.Errorf("config %s: skills_mode must be default, off, or custom", path)
	}
	if strings.TrimSpace(c.Timezone) == "" {
		c.Timezone = DefaultTimezone
	} else if _, err := time.LoadLocation(strings.TrimSpace(c.Timezone)); err != nil {
		return nil, fmt.Errorf("config %s: unknown timezone %q (use IANA like Asia/Jakarta)", path, c.Timezone)
	} else {
		c.Timezone = strings.TrimSpace(c.Timezone)
	}
	c.Lang = NormalizeLanguage(c.Lang)
	if c.Goal != nil {
		g := c.EffectiveGoalConfig()
		c.Goal = &g
	}
	abs, err := filepath.Abs(c.Workspace)
	if err != nil {
		return nil, fmt.Errorf("invalid workspace: %w", err)
	}
	c.Workspace = abs
	if err := workspace.Ensure(c.Workspace); err != nil {
		return nil, fmt.Errorf("create workspace %s: %w", c.Workspace, err)
	}
	if err := os.MkdirAll(filepath.Join(DefaultDir(), "history"), 0o755); err != nil {
		return nil, fmt.Errorf("create history dir: %w", err)
	}
	return &c, nil
}

// applyEnvOverrides overlays the small set of env vars that may seed or
// override config fields at startup.
func applyEnvOverrides(c *Config) error {
	if v := strings.TrimSpace(os.Getenv(EnvTelegramBotToken)); v != "" {
		c.TelegramBotToken = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvHost)); v != "" {
		c.Host = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvPort)); v != "" {
		port, err := strconv.Atoi(v)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("invalid %s %q: must be a port number 1-65535", EnvPort, v)
		}
		c.Port = port
	}
	return nil
}

// WarnAllowlistEmpty is reported when telegram_allowed_users is empty.
const WarnAllowlistEmpty = "telegram_allowed_users is empty: anyone on Telegram can use this bot " +
	"(including shell and file tools). Set your Telegram user ID to restrict access."

// IsUserAllowed reports whether a Telegram user id may use the bot.
// Empty TelegramAllowedUsers = everyone allowed.
func (c *Config) IsUserAllowed(id int64) bool {
	if c == nil || len(c.TelegramAllowedUsers) == 0 {
		return true
	}
	for _, a := range c.TelegramAllowedUsers {
		if a == id {
			return true
		}
	}
	return false
}

// CompactionPercents returns validated compaction percentages with defaults.
// Invalid values are clamped to safe defaults so runtime behavior stays predictable.
func (c *Config) CompactionPercents() (compactAt, keep int) {
	compactAt = DefaultCompactAtPercent
	keep = DefaultKeepPercent
	if c == nil || c.Compaction == nil {
		// Legacy path: if history_token_limit is explicitly set and compaction
		// is absent, keep old trigger semantics (handled in budget methods).
		return compactAt, keep
	}
	if c.Compaction.CompactAtPercent > 0 {
		compactAt = c.Compaction.CompactAtPercent
	}
	if c.Compaction.KeepPercent > 0 {
		keep = c.Compaction.KeepPercent
	}
	if compactAt < 1 {
		compactAt = DefaultCompactAtPercent
	}
	if compactAt > 95 {
		compactAt = 95
	}
	if keep < 1 {
		keep = DefaultKeepPercent
	}
	if keep >= compactAt {
		keep = compactAt / 5
		if keep < 1 {
			keep = 1
		}
	}
	return compactAt, keep
}

// EffectiveContextWindowFor returns the context window used for a model.
// Empty model uses the configured default. Unknown window returns
// DefaultAssumedContextWindow.
func (c *Config) EffectiveContextWindowFor(model string) (window int, assumed bool) {
	if c == nil {
		return DefaultAssumedContextWindow, true
	}
	models, err := c.Model.ResolvedModels()
	if err != nil || len(models) == 0 {
		return DefaultAssumedContextWindow, true
	}
	name := strings.TrimSpace(model)
	if name == "" {
		name, _ = c.Model.DefaultModelName()
	}
	for _, m := range models {
		if name == "" || strings.EqualFold(m.Name, name) || strings.EqualFold(m.Model, name) {
			if m.ContextWindow > 0 {
				return m.ContextWindow, false
			}
			return DefaultAssumedContextWindow, true
		}
	}
	return DefaultAssumedContextWindow, true
}

// EffectiveHistoryTokenBudget returns the compaction trigger budget for the
// configured default model.
func (c *Config) EffectiveHistoryTokenBudget() int {
	return c.EffectiveHistoryTokenBudgetFor("")
}

// EffectiveHistoryTokenBudgetFor returns the compaction trigger budget for a model.
// New configs use compaction percentages over context window. Legacy configs
// without compaction use history_token_limit (capped by 75% of context window
// when known, preserving old behavior).
func (c *Config) EffectiveHistoryTokenBudgetFor(model string) int {
	if c == nil {
		return (DefaultAssumedContextWindow * DefaultCompactAtPercent) / 100
	}
	window, assumed := c.EffectiveContextWindowFor(model)
	compactAt, _ := c.CompactionPercents()

	if c.Compaction != nil {
		b := (window * compactAt) / 100
		if b <= 0 {
			return DefaultHistoryTokLimit
		}
		return b
	}

	// Legacy: no compaction block.
	limit := c.HistoryTokenLimit
	if limit <= 0 {
		b := (window * compactAt) / 100
		if b <= 0 {
			return DefaultHistoryTokLimit
		}
		return b
	}
	if !assumed {
		windowBudget := (window * 75) / 100
		if windowBudget > 0 && windowBudget < limit {
			return windowBudget
		}
	}
	return limit
}

// EffectiveRecentTailBudgetFor returns the recent-history token budget kept
// verbatim after compaction for a model.
func (c *Config) EffectiveRecentTailBudgetFor(model string) int {
	if c == nil {
		return (DefaultAssumedContextWindow * DefaultKeepPercent) / 100
	}
	window, _ := c.EffectiveContextWindowFor(model)
	_, keep := c.CompactionPercents()

	if c.Compaction != nil {
		b := (window * keep) / 100
		if b <= 0 {
			return 1
		}
		return b
	}

	// Legacy: preserve old tail shape when history_token_limit is set.
	if c.HistoryTokenLimit > 0 {
		limit := c.EffectiveHistoryTokenBudgetFor(model)
		tail := limit / 5
		if tail < 4000 {
			tail = 4000
		}
		if tail > 12000 {
			tail = 12000
		}
		return tail
	}

	b := (window * keep) / 100
	if b <= 0 {
		return 1
	}
	return b
}

// ShowToolsPreview reports whether live tool-call preview is enabled
// (default true when unset).
func (c *Config) ShowToolsPreview() bool {
	if c == nil || c.ToolsPreview == nil {
		return DefaultToolsPreview
	}
	return *c.ToolsPreview
}

// LoopDelay is the pause between agent iterations.
func (c *Config) LoopDelay() time.Duration {
	if c == nil || c.LoopDelaySeconds <= 0 {
		return time.Duration(DefaultLoopDelaySeconds) * time.Second
	}
	return time.Duration(c.LoopDelaySeconds) * time.Second
}

// SkillsPolicy reports the skill injection policy for the system prompt
// (picoclaw turn_profile.skills-like).
func (c *Config) SkillsPolicy() workspace.SkillsPolicy {
	if c == nil {
		return workspace.SkillsPolicy{}
	}
	return workspace.SkillsPolicy{Mode: c.SkillsMode, Allow: c.SkillsAllow}
}

// WebSearchEnabled reports whether any third-party web_search provider
// is ready. Default false: web_search is removed from the tool list
// unless at least one provider is active with its credentials set.
// Order is fixed: aistudio (0), exa (1) — first ready error falls
// through to the next ready one.
func (c *Config) WebSearchEnabled() bool {
	if c == nil {
		return false
	}
	return c.WebSearch.AIStudio.Ready() || c.WebSearch.Exa.Ready()
}

// MemoryPath is <workspace>/memory/MEMORY.md — single memory file, local.
func (c *Config) MemoryPath() string { return workspace.MemoryPath(c.Workspace) }

// MemoryDir is <workspace>/memory (MEMORY.md plus context/ summaries).
func (c *Config) MemoryDir() string { return workspace.MemoryDir(c.Workspace) }

// ContextDir is <workspace>/memory/context (system-managed summaries).
func (c *Config) ContextDir() string { return workspace.ContextDir(c.Workspace) }

// SkillsDir is <workspace>/skills (one SKILL.md per installed skill).
func (c *Config) SkillsDir() string { return workspace.SkillsDir(c.Workspace) }

// HistoryDir is ~/.puru/history (per-chat JSON files).
func (c *Config) HistoryDir() string { return filepath.Join(DefaultDir(), "history") }

// EffectiveTimezone reports the IANA timezone for wall-clock schedules.
// Empty or unknown falls back to DefaultTimezone.
func (c *Config) EffectiveTimezone() string {
	if c == nil {
		return DefaultTimezone
	}
	tz := strings.TrimSpace(c.Timezone)
	if tz == "" {
		return DefaultTimezone
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return DefaultTimezone
	}
	return tz
}

// ScheduleDir is <workspace>/schedule (jobs.json for scheduled tasks).
func (c *Config) ScheduleDir() string { return filepath.Join(c.Workspace, "schedule") }
