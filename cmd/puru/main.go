// Command puru is the npm-friendly CLI for PURU-AI (no web server by default).
//
// Usage:
//
//	puru setup [--config PATH] [--force]   — interactive wizard, writes config.json
//	puru gateway [--config PATH] [--health] — run Telegram bot (no /health unless --health)
//	puru chat "message..." [--config PATH] [--chat ID] [--reset] — local debug, no Telegram
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/purujawa06-bot/PURU-AI/internal/ai"
	"github.com/purujawa06-bot/PURU-AI/internal/app"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/health"
	"github.com/purujawa06-bot/PURU-AI/internal/history"
	"github.com/purujawa06-bot/PURU-AI/internal/mcp"
	"github.com/purujawa06-bot/PURU-AI/internal/memory"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/prompt"
	"github.com/purujawa06-bot/PURU-AI/internal/schedule"
	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
	"github.com/tmc/langchaingo/llms"
)

// version is injected at release time: -ldflags="-X main.version=v1.2.3".
var version = "dev"

func effectiveVersion() string {
	if v := strings.TrimSpace(os.Getenv("PURU_CORE_VERSION")); v != "" {
		return v
	}
	return version
}

func launcherVersion() string {
	return strings.TrimSpace(os.Getenv("PURU_LAUNCHER_VERSION"))
}

func main() {
	debug.SetMemoryLimit(50 << 20)

	// Reap orphaned exec grandchildren (PID 1 zombie collector, unix only).
	ai.StartReaper()

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "setup":
		if err := runSetup(os.Args[2:]); err != nil {
			fatal("setup", err)
		}
	case "gateway":
		if err := runGateway(os.Args[2:]); err != nil {
			log.Fatalf("gateway: %v", err)
		}
	case "chat":
		if err := runChat(os.Args[2:]); err != nil {
			log.Fatalf("chat: %v", err)
		}
	case "fetch":
		if err := runFetch(os.Args[2:]); err != nil {
			fatal("fetch", err)
		}
	case "doctor":
		if err := runDoctor(os.Args[2:]); err != nil {
			fatal("doctor", err)
		}
	case "config":
		if err := runConfig(os.Args[2:]); err != nil {
			fatal("config", err)
		}
	case "mcp":
		if err := runMCP(os.Args[2:]); err != nil {
			fatal("mcp", err)
		}
	case "-h", "--help", "help":
		usage()
	case "-v", "--version", "version":
		fmt.Printf("puru %s\n", version)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Printf(`puru %s — PURU-AI CLI (no web server unless opted in)

Usage:
  puru setup [--config PATH] [--force] [--full]
    Interactive wizard, writes config.json (default %s).
    First question: full setup? [Y/n] (default Y = full).
    - Y (full, default): asks every field in example.config.json,
      even ones that already have defaults (Enter = keep default).
    - N (minimal): only required fields
      (telegram token, model base_url/api_key/name, workspace).
    Defaults come from the existing config.json when present, so Enter keeps
    the current setup; env vars still override them.
    Non-interactive env: TELEGRAM_BOT_TOKEN, PURU_PROVIDER, PURU_BASE_URL,
    PURU_API_KEY, PURU_MODEL, PURU_DEFAULT_MODEL, PURU_MODELS,
    PURU_TOOLS_METHOD, PURU_WORKSPACE, PURU_ALLOWED_USERS, PURU_TEMPERATURE,
    PURU_RESTRICT_WORKSPACE, PURU_TIMEZONE, PURU_LANG, PURU_MAX_ITERATIONS,
    PURU_COMPACT_AT_PERCENT, PURU_KEEP_PERCENT, PURU_HISTORY_TOKEN_LIMIT (legacy),
    PURU_TOOLS_PREVIEW, PURU_LOOP_DELAY_SECONDS,
    PURU_EXEC_MEMORY_MB, PURU_SKILLS_MODE, PURU_SKILLS_ALLOW,
    PURU_GOAL_ENABLED, PURU_GOAL_MAX_ROUNDS, PURU_GOAL_MAX_STALLS, PURU_GOAL_MODEL,
    PURU_HOST, PURU_PORT, PURU_WEBSEARCH_AISTUDIO_ACTIVE,
    PURU_WEBSEARCH_AISTUDIO_MODEL, PURU_WEBSEARCH_AISTUDIO_KEY,
    PURU_WEBSEARCH_EXA_ACTIVE, PURU_WEBSEARCH_EXA_KEY — every wizard field,
    so a GUI can drive the same setup. Add --force to overwrite without asking,
    --full for full setup without asking.

  puru gateway [--config PATH] [--health] [--host H] [--port P]
    Run the Telegram bot via long-polling. NO web server by default.
    Add --health to enable GET /health (Docker / VPS).

  puru chat "message..." [--config PATH] [--chat ID] [--reset]
    Local debug without Telegram (REPL when no args).

  puru fetch [-o FILE|-] URL [--max-bytes N] [--timeout SECONDS]
    Download a URL with the bot's own network stack. Use it on phones, where
    the shell has no curl and toybox wget cannot do HTTPS:
      puru fetch -o "$HOME/bin/tool" https://example.com/tool
    The file is downloaded to FILE.part and renamed, so a failed transfer
    never truncates an existing file. Executables (ELF / #!) get +x.

  puru doctor [--config PATH] [--offline]
    Print the environment report: config, workspace write/delete, HOME, TMPDIR,
    the shell the agent spawns, which tools are on PATH, DNS and HTTPS. Run it
    first when a build misbehaves. --offline skips the DNS/TLS checks.

  puru config check [--config PATH]
    Validate config.json and report unknown keys or legacy format. Exit 1 when
    issues are found.

  puru config normalize [--config PATH] [--write] [--drop-unknown]
    Show the canonical config format. Default is dry-run (prints a redacted
    summary). --write creates a .bak backup and rewrites config.json with
    mode 0600. --drop-unknown removes unknown keys; default preserves them.

  puru mcp list [--config PATH]
    List configured MCP servers.

  puru mcp add <name> <command> [args...] [--config PATH]
    Add a stdio MCP server (example: npx -y @modelcontextprotocol/server-filesystem ${WORKSPACE}).

  puru mcp remove <name> [--config PATH]
    Remove an MCP server.

  puru mcp mode [confirm|auto|off] [--config PATH]
    Show or set settings.ai_install. confirm asks before AI-driven changes.

  puru mcp timeout [connect|call|install] [seconds] [--config PATH]
    Show or set MCP timeouts in seconds (connect/call/install, range 1-1800).

  puru mcp repair [--config PATH]
    Restore mcp.json from the last known good mcp.json.bak.

Global flags:
  --config PATH   path to config.json (default ~/.puru/config.json)

Env overrides (startup only; everything else lives in config.json):
  TELEGRAM_BOT_TOKEN   Telegram bot token (required if config.json is missing)
  PURU_HOST            health server bind host (default 0.0.0.0)
  PURU_PORT            health server port (default 8080)
  PURU_CONFIG          config.json path (--config wins)

Examples:
  puru setup
  puru gateway --config ~/.puru/config.json
  puru gateway --health --port 8080
`, version, config.DefaultPath())
}

// ---------- setup ----------

type setupOptions struct {
	configPath string
	force      bool
	full       bool
}

func parseSetupArgs(args []string) (*setupOptions, error) {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	o := &setupOptions{}
	fs.StringVar(&o.configPath, "config", "", "path to config.json")
	fs.BoolVar(&o.force, "force", false, "overwrite config without asking")
	fs.BoolVar(&o.full, "full", false, "full setup: ask all fields, skip minimal prompt")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected args: %s", strings.Join(fs.Args(), " "))
	}
	return o, nil
}

func runSetup(args []string) error {
	o, err := parseSetupArgs(args)
	if err != nil {
		return err
	}
	path := config.ResolvePath(o.configPath)
	in := bufio.NewReader(os.Stdin)

	nonInteractive := os.Getenv("PURU_NON_INTERACTIVE") != "" || !isTerminal(in)

	banner("PURU-AI setup", version+" · config: "+path)
	if _, err := os.Stat(path); err == nil && !o.force {
		warnf("config already exists: %s", path)
		if !askBool(in, "Overwrite it?", false) {
			hint("cancelled, existing config left unchanged")
			return nil
		}
	}
	// Defaults follow the current setup: env overrides, then the existing
	// config.json, then the built-in values. Pressing Enter therefore keeps
	// what is already configured, and the minimal wizard carries over every
	// field it does not ask. Every field has an env override (TELEGRAM_BOT_TOKEN,
	// PURU_PROVIDER, PURU_BASE_URL, PURU_API_KEY, PURU_MODEL, PURU_DEFAULT_MODEL,
	// PURU_MODELS, PURU_TOOLS_METHOD, PURU_WORKSPACE, PURU_ALLOWED_USERS,
	// PURU_TEMPERATURE, PURU_RESTRICT_WORKSPACE, PURU_TIMEZONE, PURU_MAX_ITERATIONS,
	// PURU_COMPACT_AT_PERCENT, PURU_KEEP_PERCENT, PURU_HISTORY_TOKEN_LIMIT (legacy),
	// PURU_HOST, PURU_PORT,
	// PURU_TOOLS_PREVIEW, PURU_LOOP_DELAY_SECONDS, PURU_EXEC_MEMORY_MB,
	// PURU_SKILLS_MODE, PURU_SKILLS_ALLOW, PURU_WEBSEARCH_AISTUDIO_*,
	// PURU_WEBSEARCH_EXA_*), so a GUI or container can drive the same wizard.
	prev, hasPrev := loadPreviousConfig(path)
	if hasPrev {
		if nonInteractive {
			hint("non-interactive: no questions asked, values kept from %s", path)
		} else {
			hint("defaults come from the existing config; Enter keeps the current value")
		}
	} else if nonInteractive {
		hint("non-interactive: env vars and defaults, no questions asked")
	}

	token := firstNonEmpty(os.Getenv("TELEGRAM_BOT_TOKEN"), prev.TelegramBotToken)
	provider := config.NormalizeModelProvider(envOrString("PURU_PROVIDER", string(prev.Model.DefaultProvider())))
	baseURL := firstNonEmpty(os.Getenv("PURU_BASE_URL"), prev.Model.BaseURL, "https://api.openai.com/v1")
	apiKey := firstNonEmpty(os.Getenv("PURU_API_KEY"), prev.Model.APIKey)
	defaultModel := firstNonEmpty(os.Getenv("PURU_DEFAULT_MODEL"), prev.Model.Default, os.Getenv("PURU_MODEL"), prev.Model.Model, "gpt-4o-mini")
	toolsMethod := config.NormalizeToolsMethod(envOrString("PURU_TOOLS_METHOD", string(prev.Model.ToolsMethod)))
	modelNames := modelNamesFromConfig(prev.Model, defaultModel)
	modelsFromEnvOrWizard := false
	if v := strings.TrimSpace(os.Getenv("PURU_MODELS")); v != "" {
		modelNames = splitCSV(v)
		modelsFromEnvOrWizard = true
	}
	if len(modelNames) == 0 {
		modelNames = []string{defaultModel}
	}
	workspace := firstNonEmpty(os.Getenv("PURU_WORKSPACE"), prev.Workspace, filepath.Join(config.DefaultDir(), "workspace"))

	allowedUsers := prev.TelegramAllowedUsers
	if allowedUsers == nil {
		allowedUsers = []int64{}
	}
	allowedUsers = envOrInt64List("PURU_ALLOWED_USERS", allowedUsers)
	temperature := envOrFloat("PURU_TEMPERATURE", prev.Model.EffectiveTemperature())
	restrictWorkspace := envOrBool("PURU_RESTRICT_WORKSPACE", prev.restrictWorkspaceDefault())
	maxIterations := envOrInt("PURU_MAX_ITERATIONS", firstNonZero(prev.MaxIterations, config.DefaultMaxIterations))
	prevCompaction := prev.CompactionSettings()
	bufferPercent := prevCompaction.BufferPercent
	keepTokens := prevCompaction.KeepTokens
	bufferMinTokens := prevCompaction.BufferMinTokens
	compactionAuto := prevCompaction.Auto
	compactionBackground := prevCompaction.Background
	compactionModel := prevCompaction.Model
	if v := strings.TrimSpace(os.Getenv("PURU_BUFFER_PERCENT")); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			bufferPercent = f
		}
	}
	keepTokens = envOrInt("PURU_KEEP_TOKENS", keepTokens)
	compactionAuto = envOrBool("PURU_COMPACT_AUTO", compactionAuto)
	compactionBackground = envOrBool("PURU_COMPACT_BACKGROUND", compactionBackground)
	compactionModel = envOrString("PURU_COMPACT_MODEL", compactionModel)
	// Legacy percent envs still work when the new envs are unset.
	if _, ok := os.LookupEnv("PURU_BUFFER_PERCENT"); !ok {
		if _, ok := os.LookupEnv("PURU_COMPACT_AT_PERCENT"); ok {
			bufferPercent = float64(100 - envOrInt("PURU_COMPACT_AT_PERCENT", 0))
		}
	}
	if _, ok := os.LookupEnv("PURU_KEEP_TOKENS"); !ok {
		if _, ok := os.LookupEnv("PURU_KEEP_PERCENT"); ok {
			window, _ := prev.EffectiveContextWindowFor("")
			keepTokens = window * envOrInt("PURU_KEEP_PERCENT", 0) / 100
		}
	}
	legacyHistoryLimit := envOrInt("PURU_HISTORY_TOKEN_LIMIT", prev.HistoryTokenLimit)
	if prev.Compaction == nil && prev.HistoryTokenLimit > 0 && os.Getenv("PURU_BUFFER_PERCENT") == "" && os.Getenv("PURU_COMPACT_AT_PERCENT") == "" {
		// Preserve legacy intent when upgrading an old config non-interactively:
		// trigger from history_token_limit over the assumed window, tail = limit/5
		// clamped to [4000, 12000] (the old legacy tail rule).
		compactAt := (legacyHistoryLimit*100 + config.DefaultAssumedContextWindow/2) / config.DefaultAssumedContextWindow
		if compactAt < 1 {
			compactAt = 1
		}
		if compactAt > 95 {
			compactAt = 95
		}
		bufferPercent = float64(100 - compactAt)
		if _, ok := os.LookupEnv("PURU_KEEP_TOKENS"); !ok {
			if _, ok := os.LookupEnv("PURU_KEEP_PERCENT"); !ok {
				keepTokens = legacyHistoryLimit / 5
				if keepTokens < 4000 {
					keepTokens = 4000
				}
				if keepTokens > 12000 {
					keepTokens = 12000
				}
			}
		}
	}
	host := envOrString("PURU_HOST", firstNonEmpty(prev.Host, config.DefaultHealthHost))
	port := envOrInt("PURU_PORT", firstNonZero(prev.Port, config.DefaultHealthPort))
	toolsPreview := envOrBool("PURU_TOOLS_PREVIEW", prev.ShowToolsPreview())
	loopDelay := envOrInt("PURU_LOOP_DELAY_SECONDS", firstNonZero(prev.LoopDelaySeconds, config.DefaultLoopDelaySeconds))
	execMemory := envOrInt("PURU_EXEC_MEMORY_MB", firstNonZero(prev.ExecMemoryMB, config.DefaultExecMemoryMB))
	skillsMode := envOrString("PURU_SKILLS_MODE", firstNonEmpty(prev.SkillsMode, "default"))
	skillsAllow := prev.SkillsAllow
	if skillsAllow == nil {
		skillsAllow = []string{}
	}
	skillsAllow = envOrList("PURU_SKILLS_ALLOW", skillsAllow)
	timezone := envOrString("PURU_TIMEZONE", firstNonEmpty(prev.Timezone, config.DefaultTimezone))
	lang := config.NormalizeLanguage(envOrString("PURU_LANG", firstNonEmpty(prev.Lang, config.DefaultLanguage)))
	prevGoal := prev.EffectiveGoalConfig()
	goalEnabled := envOrBool("PURU_GOAL_ENABLED", prevGoal.GoalEnabled())
	goalMaxRounds := envOrInt("PURU_GOAL_MAX_ROUNDS", prevGoal.MaxRounds)
	goalMaxStalls := envOrInt("PURU_GOAL_MAX_STALLS", prevGoal.MaxStalls)
	goalModel := envOrString("PURU_GOAL_MODEL", prevGoal.Model)
	webActive := envOrBool("PURU_WEBSEARCH_AISTUDIO_ACTIVE", prev.WebSearch.AIStudio.Active)
	webModel := envOrString("PURU_WEBSEARCH_AISTUDIO_MODEL", firstNonEmpty(prev.WebSearch.AIStudio.Model, "gemini-flash-lite-latest"))
	webAPIKey := envOrString("PURU_WEBSEARCH_AISTUDIO_KEY", prev.WebSearch.AIStudio.APIKey)
	exaActive := envOrBool("PURU_WEBSEARCH_EXA_ACTIVE", prev.WebSearch.Exa.Active)
	exaAPIKey := envOrString("PURU_WEBSEARCH_EXA_KEY", prev.WebSearch.Exa.APIKey)

	full := o.full
	if !nonInteractive {
		if o.full {
			hint("--full: every field is asked, Enter keeps the default")
		} else {
			full = askBool(in, "Full setup (ask every field)?", false)
			if full {
				hint("full: every field is asked, Enter keeps the default")
			} else {
				hint("minimal: only Telegram bot token is required now; set model later via Telegram /settings")
			}
		}

		section("Telegram")
		token = askLine(in, "Bot token (from @BotFather)", token, true)
		if full {
			allowedUsers = askInt64List(in, "Allowed user IDs (comma-separated, empty = everyone allowed)", allowedUsers)
		}

		if full {
			section("Model")
			provider = config.NormalizeModelProvider(askLine(in, "Provider (openai/genai)", string(provider), true))
			if provider == config.ProviderOpenAI {
				baseURL = askLine(in, "Base URL", baseURL, true)
			} else {
				baseURL = askLine(in, "Base URL (optional)", baseURL, false)
			}
			apiKey = askLine(in, "API key", apiKey, provider == config.ProviderGenAI)
			defaultModel = askLine(in, "Default model", defaultModel, true)
			toolsMethod = config.NormalizeToolsMethod(askLine(in, "Tools method (native/puru/morph, default native)", string(toolsMethod), true))
			modelNames = askStringList(in, "Models (comma-separated, name or same as wire model)", modelNames)
			modelsFromEnvOrWizard = true
			temperature = askFloat(in, "Temperature (0.7 default, 0 = provider default)", temperature)
			if len(modelNames) == 0 {
				modelNames = []string{defaultModel}
			}
			if !containsFold(modelNames, defaultModel) {
				modelNames = append([]string{defaultModel}, modelNames...)
			}
		}

		section("Workspace")
		workspace = askLine(in, "Workspace directory", workspace, true)
		if full {
			restrictWorkspace = askBool(in, "Restrict file/exec access to the workspace?", restrictWorkspace)
		}

		if full {
			section("Runtime")
			maxIterations = askInt(in, "Max iterations per message", maxIterations)
			bufferPercent = float64(askInt(in, "Buffer percent of context window kept free before compaction (1-99)", int(bufferPercent+0.5)))
			keepTokens = askInt(in, "Keep recent tokens beside summary", keepTokens)
			toolsPreview = askBool(in, "Tools preview (live tool calls)", toolsPreview)
			loopDelay = askInt(in, "Loop delay seconds", loopDelay)
			execMemory = askInt(in, "Exec memory MB (min 64)", execMemory)
			timezone = askLine(in, "Timezone (IANA, e.g. Asia/Jakarta)", timezone, false)
			lang = config.NormalizeLanguage(askLine(in, "Language (en/id)", lang, false))

			section("Goal")
			goalEnabled = askBool(in, "Goal automation enabled?", goalEnabled)
			goalMaxRounds = askInt(in, "Goal max rounds (1-50)", goalMaxRounds)
			goalMaxStalls = askInt(in, "Goal max stalls", goalMaxStalls)
			goalModel = askLine(in, "Goal model alias (empty = active/default model)", goalModel, false)

			section("Health server")
			host = askLine(in, "Host", host, false)
			port = askInt(in, "Port", port)

			section("Skills")
			skillsMode = askSkillsMode(in, skillsMode)
			skillsAllow = askStringList(in, "Allowlist (used when skills_mode=custom)", skillsAllow)

			section("Web search")
			webActive = askBool(in, "AI Studio (Gemini grounding) active?", webActive)
			webModel = askLine(in, "AI Studio model", webModel, false)
			webAPIKey = askLine(in, "AI Studio API key (empty = disabled)", webAPIKey, false)
			exaActive = askBool(in, "Exa active?", exaActive)
			exaAPIKey = askLine(in, "Exa API key (empty = disabled)", exaAPIKey, false)
		}
	}
	if strings.TrimSpace(token) == "" {
		return errors.New("telegram_bot_token is required (env TELEGRAM_BOT_TOKEN)")
	}
	modelEnvSet := strings.TrimSpace(os.Getenv("PURU_PROVIDER")) != "" ||
		strings.TrimSpace(os.Getenv("PURU_BASE_URL")) != "" ||
		strings.TrimSpace(os.Getenv("PURU_API_KEY")) != "" ||
		strings.TrimSpace(os.Getenv("PURU_MODEL")) != "" ||
		strings.TrimSpace(os.Getenv("PURU_DEFAULT_MODEL")) != "" ||
		strings.TrimSpace(os.Getenv("PURU_MODELS")) != ""
	prevHasModel := hasPrev && (prev.ModelConfigured() || strings.TrimSpace(prev.Model.BaseURL) != "" || strings.TrimSpace(prev.Model.APIKey) != "" || strings.TrimSpace(prev.Model.Default) != "" || strings.TrimSpace(prev.Model.Model) != "" || len(prev.Model.Models) > 0)
	configureModel := full || modelEnvSet || prevHasModel
	// For a fresh token-only setup, don't force model validation.
	if !full && !modelEnvSet && !prevHasModel {
		configureModel = false
	}
	strictModel := full || modelEnvSet || (hasPrev && prev.ModelConfigured())
	if configureModel && strictModel {
		provider = config.NormalizeModelProvider(string(provider))
		if provider != config.ProviderOpenAI && provider != config.ProviderGenAI {
			return fmt.Errorf("model.provider must be openai or genai (got %q)", provider)
		}
		if provider == config.ProviderOpenAI && strings.TrimSpace(baseURL) == "" {
			return errors.New("model.base_url is required for openai (env PURU_BASE_URL)")
		}
		if strings.TrimSpace(defaultModel) == "" {
			return errors.New("model.default/model is required (env PURU_DEFAULT_MODEL or PURU_MODEL)")
		}
		if provider == config.ProviderGenAI && strings.TrimSpace(apiKey) == "" {
			return errors.New("model.api_key is required for genai (env PURU_API_KEY)")
		}
		toolsMethod = config.NormalizeToolsMethod(string(toolsMethod))
		switch toolsMethod {
		case config.ToolsNative, config.ToolsPuru, config.ToolsMorph:
		default:
			return fmt.Errorf("model.tools_method must be native, puru, or morph (got %q)", toolsMethod)
		}
	} else {
		provider = config.NormalizeModelProvider(string(provider))
		toolsMethod = config.NormalizeToolsMethod(string(toolsMethod))
		if !strictModel {
			// Draft: keep only values that were actually set; don't invent a model name.
			if !modelEnvSet && strings.TrimSpace(prev.Model.Default) == "" && strings.TrimSpace(prev.Model.Model) == "" && len(prev.Model.Models) == 0 {
				defaultModel = ""
				modelNames = nil
			}
		}
	}

	modelEntries := make([]any, 0, len(modelNames))
	if configureModel {
		if !modelsFromEnvOrWizard && len(prev.Model.Models) > 0 {
			for _, e := range prev.Model.Models {
				modelEntries = append(modelEntries, config.CanonicalModelEntry(e, provider, baseURL, apiKey, toolsMethod))
			}
		} else {
			for _, n := range modelNames {
				n = strings.TrimSpace(n)
				if n == "" {
					continue
				}
				modelEntries = append(modelEntries, map[string]any{"name": n, "model": n})
			}
		}
		if strings.TrimSpace(defaultModel) != "" {
			if len(modelEntries) == 0 {
				modelEntries = []any{map[string]any{"name": strings.TrimSpace(defaultModel), "model": strings.TrimSpace(defaultModel)}}
			}
			if !modelEntriesContainName(modelEntries, defaultModel) {
				modelEntries = append([]any{map[string]any{"name": strings.TrimSpace(defaultModel), "model": strings.TrimSpace(defaultModel)}}, modelEntries...)
			}
		}
	}
	if bufferPercent <= 0 || bufferPercent >= 100 {
		bufferPercent = config.DefaultCompactionBufferPercent
	}
	if bufferMinTokens <= 0 {
		bufferMinTokens = config.DefaultCompactionBufferMinTokens
	}
	if keepTokens < 0 {
		keepTokens = 0
	}
	if goalMaxRounds <= 0 {
		goalMaxRounds = config.DefaultGoalMaxRounds
	}
	if goalMaxRounds > config.MaxGoalMaxRounds {
		goalMaxRounds = config.MaxGoalMaxRounds
	}
	if goalMaxStalls <= 0 {
		goalMaxStalls = config.DefaultGoalMaxStalls
	}
	modelCfg := map[string]any{}
	if configureModel {
		modelCfg = map[string]any{
			"provider":     string(provider),
			"base_url":     strings.TrimSpace(baseURL),
			"api_key":      strings.TrimSpace(apiKey),
			"default":      strings.TrimSpace(defaultModel),
			"temperature":  temperature,
			"tools_method": string(toolsMethod),
			"models":       modelEntries,
		}
	}
	compactionCfg := map[string]any{
		"auto":              compactionAuto,
		"background":        compactionBackground,
		"buffer_percent":    bufferPercent,
		"buffer_min_tokens": bufferMinTokens,
		"keep_tokens":       keepTokens,
	}
	if strings.TrimSpace(compactionModel) != "" {
		compactionCfg["model"] = strings.TrimSpace(compactionModel)
	}
	cfg := map[string]any{
		"telegram_bot_token":     strings.TrimSpace(token),
		"telegram_allowed_users": allowedUsers,
		"model":                  modelCfg,
		"workspace":              strings.TrimSpace(workspace),
		"restrict_workspace":     restrictWorkspace,
		"max_iterations":         maxIterations,
		"compaction":             compactionCfg,
		"host":                   strings.TrimSpace(host),
		"port":                   port,
		"tools_preview":          toolsPreview,
		"loop_delay_seconds":     loopDelay,
		"exec_memory_mb":         execMemory,
		"skills_mode":            strings.TrimSpace(skillsMode),
		"skills_allow":           skillsAllow,
		"timezone":               strings.TrimSpace(timezone),
		"lang":                   config.NormalizeLanguage(lang),
		"goal": map[string]any{
			"enabled":    goalEnabled,
			"max_rounds": goalMaxRounds,
			"max_stalls": goalMaxStalls,
			"model":      strings.TrimSpace(goalModel),
		},
		"web_search": map[string]any{
			"aistudio": map[string]any{
				"active":  webActive,
				"model":   strings.TrimSpace(webModel),
				"api_key": strings.TrimSpace(webAPIKey),
			},
			"exa": map[string]any{
				"active":  exaActive,
				"api_key": strings.TrimSpace(exaAPIKey),
			},
		},
	}
	// Preview what will be written; advanced fields appear in full setup only.
	var rows [][2]string
	if configureModel {
		rows = [][2]string{
			{"telegram token", maskSecret(token)},
			{"telegram users", userIDsText(allowedUsers)},
			{"provider", string(provider)},
			{"model default", strings.TrimSpace(defaultModel)},
			{"tools method", string(toolsMethod)},
			{"models", strings.Join(modelNames, ", ")},
			{"base_url", strings.TrimSpace(baseURL)},
			{"api_key", maskSecret(apiKey)},
			{"workspace", strings.TrimSpace(workspace)},
		}
	} else {
		rows = [][2]string{
			{"telegram token", maskSecret(token)},
			{"workspace", strings.TrimSpace(workspace)},
			{"model", "(belum diset — atur via Telegram /settings)"},
		}
	}
	if full {
		rows = append(rows,
			[2]string{"restrict_workspace", boolText(restrictWorkspace)},
			[2]string{"max_iterations", strconv.Itoa(maxIterations)},
			[2]string{"compaction.buffer_percent", strconv.FormatFloat(bufferPercent, 'f', -1, 64)},
			[2]string{"compaction.keep_tokens", strconv.Itoa(keepTokens)},
			[2]string{"tools_preview", boolText(toolsPreview)},
			[2]string{"loop_delay_seconds", strconv.Itoa(loopDelay)},
			[2]string{"exec_memory_mb", strconv.Itoa(execMemory)},
			[2]string{"temperature", strconv.FormatFloat(temperature, 'g', -1, 64)},
			[2]string{"timezone", strings.TrimSpace(timezone)},
			[2]string{"lang", config.NormalizeLanguage(lang)},
			[2]string{"goal.enabled", boolText(goalEnabled)},
			[2]string{"goal.max_rounds", strconv.Itoa(goalMaxRounds)},
			[2]string{"goal.max_stalls", strconv.Itoa(goalMaxStalls)},
			[2]string{"goal.model", strings.TrimSpace(goalModel)},
			[2]string{"health", strings.TrimSpace(host) + ":" + strconv.Itoa(port)},
			[2]string{"skills_mode", skillsMode},
			[2]string{"skills_allow", listText(skillsAllow)},
			[2]string{"web aistudio", boolText(webActive) + " · " + webModel + " · key " + secretText(webAPIKey)},
			[2]string{"web exa", boolText(exaActive) + " · key " + secretText(exaAPIKey)},
		)
	}
	summary("Configuration", rows)

	if err := writeConfigJSON(path, cfg); err != nil {
		return err
	}
	// Validate by loading (also creates workspace + history dirs).
	if _, err := config.Load(path); err != nil {
		return fmt.Errorf("config written but invalid: %w", err)
	}
	next := "puru gateway"
	if path != config.DefaultPath() {
		next = "puru gateway --config " + path
	}
	if !configureModel {
		done("Config saved: "+path, next+"  (lalu buka Telegram → /start → /settings untuk mengisi model AI)")
	} else {
		done("Config saved: "+path, next)
	}
	return nil
}

// previousConfig holds the values of an existing config.json, used as wizard
// defaults so re-running setup starts from the current setup.
type previousConfig struct {
	config.Config
	// restrictWorkspaceSet separates an absent key (default on) from an
	// explicit false, which binary unmarshalling alone cannot tell apart.
	restrictWorkspaceSet bool
}

// loadPreviousConfig reads path and reports whether values were loaded. A
// missing, unreadable, or invalid file yields zero values: the wizard is about
// to rewrite it, so it continues with built-in defaults.
func loadPreviousConfig(path string) (*previousConfig, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return &previousConfig{}, false
	}
	prev := &previousConfig{}
	if err := json.Unmarshal(raw, prev); err != nil {
		warnf("ignoring existing %s: %v", path, err)
		return prev, false
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err == nil {
		_, prev.restrictWorkspaceSet = keys["restrict_workspace"]
	}
	return prev, true
}

// restrictWorkspaceDefault reports the stored workspace jail setting; an absent
// key means on, the same default config.Load applies.
func (p *previousConfig) restrictWorkspaceDefault() bool {
	if !p.restrictWorkspaceSet {
		return true
	}
	return p.RestrictWorkspace
}

func writeConfigJSON(path string, v map[string]any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

// normalizeYes is split out for unit tests.
func normalizeYes(s string, def bool) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "y", "yes", "ya":
		return true
	case "n", "no", "tidak", "":
		if s == "" {
			return def
		}
		return false
	default:
		return def
	}
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// envString returns the trimmed value of name, reporting false when unset.
func envString(name string) (string, bool) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return "", false
	}
	return value, true
}

// envInt parses name as an int; unset or unparsable values report false, so the
// caller keeps its previous value.
func envInt(name string) (int, bool) {
	value, ok := envString(name)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		warnf("ignoring %s=%q: not a number", name, value)
		return 0, false
	}
	return n, true
}

// envFloat parses name as a float. Zero is a meaningful value (temperature),
// so the caller must rely on the boolean, never on the value.
func envFloat(name string) (float64, bool) {
	value, ok := envString(name)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(value, 64)
	if err != nil {
		warnf("ignoring %s=%q: not a number", name, value)
		return 0, false
	}
	return f, true
}

// envBool parses name as a boolean: 1/0, true/false, yes/no, on/off.
func envBool(name string) (bool, bool) {
	value, ok := envString(name)
	if !ok {
		return false, false
	}
	switch strings.ToLower(value) {
	case "1", "true", "yes", "y", "on":
		return true, true
	case "0", "false", "no", "n", "off":
		return false, true
	}
	warnf("ignoring %s=%q: not a boolean", name, value)
	return false, false
}

// splitList splits a comma or whitespace separated environment value.
func splitList(value string) []string {
	fields := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	})
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if field = strings.TrimSpace(field); field != "" {
			out = append(out, field)
		}
	}
	return out
}

// envList parses name as a comma/whitespace separated string list.
func envList(name string) ([]string, bool) {
	value, ok := envString(name)
	if !ok {
		return nil, false
	}
	return splitList(value), true
}

// envInt64List parses name as a comma/whitespace separated integer list, e.g.
// the Telegram user ID allowlist.
func envInt64List(name string) ([]int64, bool) {
	value, ok := envString(name)
	if !ok {
		return nil, false
	}
	fields := splitList(value)
	ids := make([]int64, 0, len(fields))
	for _, field := range fields {
		id, err := strconv.ParseInt(field, 10, 64)
		if err != nil {
			warnf("ignoring %s=%q: not an integer list", name, value)
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}

func modelEntriesContainName(entries []any, name string) bool {
	name = strings.TrimSpace(name)
	for _, e := range entries {
		switch v := e.(type) {
		case string:
			if strings.EqualFold(strings.TrimSpace(v), name) {
				return true
			}
		case map[string]any:
			n, _ := v["name"].(string)
			m, _ := v["model"].(string)
			if strings.EqualFold(strings.TrimSpace(n), name) || strings.EqualFold(strings.TrimSpace(m), name) {
				return true
			}
		}
	}
	return false
}
func modelNamesFromConfig(m config.ModelConfig, fallback string) []string {
	if len(m.Models) > 0 {
		out := make([]string, 0, len(m.Models))
		for _, e := range m.Models {
			name := strings.TrimSpace(e.Name)
			if name == "" {
				name = strings.TrimSpace(e.Model)
			}
			if name != "" {
				out = append(out, name)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if strings.TrimSpace(fallback) != "" {
		return []string{strings.TrimSpace(fallback)}
	}
	if strings.TrimSpace(m.Model) != "" {
		return []string{strings.TrimSpace(m.Model)}
	}
	return nil
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func containsFold(list []string, s string) bool {
	s = strings.TrimSpace(s)
	for _, v := range list {
		if strings.EqualFold(strings.TrimSpace(v), s) {
			return true
		}
	}
	return false
}
func envOrString(name, fallback string) string {
	if value, ok := envString(name); ok {
		return value
	}
	return fallback
}

func envOrInt(name string, fallback int) int {
	if value, ok := envInt(name); ok {
		return value
	}
	return fallback
}

func envOrFloat(name string, fallback float64) float64 {
	if value, ok := envFloat(name); ok {
		return value
	}
	return fallback
}

func envOrBool(name string, fallback bool) bool {
	if value, ok := envBool(name); ok {
		return value
	}
	return fallback
}

func envOrList(name string, fallback []string) []string {
	if value, ok := envList(name); ok {
		return value
	}
	return fallback
}

func envOrInt64List(name string, fallback []int64) []int64 {
	if value, ok := envInt64List(name); ok {
		return value
	}
	return fallback
}

// firstNonZero returns v, or fallback when v is zero or negative — the
// "unset" sentinel config.Load uses for the optional numeric fields.
func firstNonZero(v, fallback int) int {
	if v > 0 {
		return v
	}
	return fallback
}

func isTerminal(r *bufio.Reader) bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// ---------- gateway (no web server by default) ----------

type gatewayOptions struct {
	configPath string
	withHealth bool
	host       string
	port       int
}

func parseGatewayArgs(args []string) (*gatewayOptions, error) {
	fs := flag.NewFlagSet("gateway", flag.ContinueOnError)
	o := &gatewayOptions{}
	fs.StringVar(&o.configPath, "config", "", "path to config.json")
	fs.BoolVar(&o.withHealth, "health", false, "enable GET /health")
	fs.StringVar(&o.host, "host", "", "override health host (default from config)")
	fs.IntVar(&o.port, "port", 0, "override health port (default from config)")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected args: %s", strings.Join(fs.Args(), " "))
	}
	return o, nil
}

func runGateway(args []string) error {
	o, err := parseGatewayArgs(args)
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.ResolvePath(o.configPath))
	if err != nil {
		return err
	}
	logConfigWarnings(cfg)
	hc := &http.Client{}

	var reg *ai.ModelRegistry
	if cfg.ModelConfigured() {
		r, err := ai.NewModelRegistry(cfg, hc)
		if err != nil {
			return fmt.Errorf("ai model: %w", err)
		}
		reg = r
	} else {
		log.Printf("model: not configured (set it via Telegram /settings or config file)")
	}
	histStore := history.New(cfg.HistoryDir())
	memSvc := memory.New(cfg.Workspace)
	tg, err := telegram.New(cfg.TelegramBotToken, hc)
	if err != nil {
		return fmt.Errorf("telegram: %w", err)
	}
	agentSvc := &ai.Agent{Config: cfg, HTTP: hc, Telegram: tg}
	if reg != nil {
		agentSvc.Client = reg.Default()
		agentSvc.Models = reg
		memSvc.Model = reg.Default()
	}
	appSvc := app.New(cfg, tg, histStore, agentSvc, memSvc)
	defer appSvc.Close()
	appSvc.SetHTTPClient(hc)
	appSvc.SetVersion(effectiveVersion(), launcherVersion())

	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		cancel(fmt.Errorf("signal: %s", sig))
	}()
	appSvc.SetShutdown(func(reason string) { cancel(errors.New(reason)) })
	appSvc.PauseInterruptedGoals()

	// Scheduled tasks runner (Picoclaw cron-like, default Asia/Jakarta).
	go (&schedule.Runner{
		Store: schedule.NewStore(cfg.Workspace),
		Handle: func(runCtx context.Context, job schedule.Job) error {
			return appSvc.RunScheduledJob(runCtx, job)
		},
	}).Start(ctx)

	// Health check only with --health. CLI/npm default has no web server.
	if o.withHealth {
		host, port := cfg.Host, cfg.Port
		if o.host != "" {
			host = o.host
		}
		if o.port > 0 {
			port = o.port
		}
		addr := health.Addr(host, port)
		go func() {
			log.Printf("health: %s/health", addr)
			if err := health.Serve(addr); err != nil {
				log.Printf("health: %v", err)
			}
		}()
	}

	me, err := tg.GetMeRetry(ctx, 4)
	if err != nil {
		return fmt.Errorf("cannot reach Telegram API: %w", err)
	}
	appSvc.SetBotUsername(me.Username)
	log.Printf("PURU-AI %s on @%s (workspace=%s, max_iter=%d, health=%v)",
		version, me.Username, cfg.Workspace, cfg.MaxIterations, o.withHealth)

	if err := tg.DeleteWebhook(ctx, true); err != nil {
		log.Printf("deleteWebhook: %v", err)
	}
	if err := tg.SetCommands(ctx, cfg.Language()); err != nil {
		log.Printf("setMyCommands: %v", err)
	}
	go appSvc.NotifyUpdateIfAny(ctx)

	return app.PollUpdates(ctx, tg, appSvc.Handle)
}

// ---------- chat (local debug, no Telegram) ----------

type chatOptions struct {
	configPath string
	chatID     int64
	reset      bool
}

func parseChatArgs(args []string) (*chatOptions, []string, error) {
	fs := flag.NewFlagSet("chat", flag.ContinueOnError)
	o := &chatOptions{}
	fs.StringVar(&o.configPath, "config", "", "path to config.json")
	fs.Int64Var(&o.chatID, "chat", -777, "debug chat id")
	fs.BoolVar(&o.reset, "reset", false, "clear history and exit")
	if err := fs.Parse(args); err != nil {
		return nil, nil, err
	}
	return o, fs.Args(), nil
}

func runChat(args []string) error {
	o, rest, err := parseChatArgs(args)
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.ResolvePath(o.configPath))
	if err != nil {
		return err
	}
	logConfigWarnings(cfg)
	hc := &http.Client{}
	reg, err := ai.NewModelRegistry(cfg, hc)
	if err != nil {
		return fmt.Errorf("ai model: %w", err)
	}
	llm := reg.Default()
	hist := history.New(cfg.HistoryDir())
	mem := memory.New(cfg.Workspace)
	mem.Model = llm
	mgr := mcp.NewManager(mcp.NewStore(cfg.ConfigDir), cfg.Workspace, cfg.ConfigDir)
	defer mgr.Close()
	{
		rctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_ = mgr.Refresh(rctx)
		cancel()
	}
	agent := &ai.Agent{Client: llm, Models: reg, Config: cfg, HTTP: hc, MCP: mgr}
	ctx := context.Background()

	if o.reset {
		_ = hist.Clear(o.chatID)
		fmt.Printf("Reset chat=%d.\n", o.chatID)
		return nil
	}
	if len(rest) == 0 {
		fmt.Printf("CLI PURU-AI — chat=%d — /exit to quit, /reset to clear history\n", o.chatID)
		sc := bufio.NewScanner(os.Stdin)
		for {
			fmt.Print("You > ")
			if !sc.Scan() {
				return nil
			}
			line := strings.TrimSpace(sc.Text())
			if line == "/exit" || line == "/quit" {
				return nil
			}
			if line == "/reset" {
				_ = hist.Clear(o.chatID)
				fmt.Println("History cleared.")
				continue
			}
			if line == "" {
				continue
			}
			fmt.Printf("\nPURU-AI > %s\n\n", strings.TrimSpace(processChat(ctx, agent, hist, mem, cfg, o.chatID, line)))
		}
	}
	fmt.Println(strings.TrimSpace(processChat(ctx, agent, hist, mem, cfg, o.chatID, strings.Join(rest, " "))))
	return nil
}

func cliTailBudget(cfg *config.Config) int {
	if cfg == nil {
		return history.DefaultTailTokenBudget
	}
	return cfg.EffectiveRecentTailBudgetFor("")
}

// cliCompactionModel resolves the summarizer model for CLI compaction: the
// main agent model (same as chat), ignoring legacy compaction.model.
func cliCompactionModel(agent *ai.Agent, cfg *config.Config) llms.Model {
	if agent != nil {
		if m := agent.ModelFor(&ai.ProcessOptions{}); m != nil {
			return m
		}
	}
	if cfg != nil && agent != nil && agent.Models != nil {
		if name := strings.TrimSpace(cfg.CompactionSettings().Model); name != "" {
			if m, _, _ := agent.Models.Resolve(name); m != nil {
				return m
			}
		}
	}
	return nil
}

func cliKeepAfterCompact(msgs []*messages.Message, summary string, budget int, cfg *config.Config) []*messages.Message {
	tail := cliTailBudget(cfg)
	if budget > 0 && budget < tail {
		tail = budget
	}
	kept := history.KeepRecentTail(memory.WithoutCheckpoint(msgs), tail)
	kept = memory.PrependCheckpoint(kept, summary)
	if budget > 0 {
		kept = history.FitMessagesToBudget(kept, budget)
	}
	return kept
}

func processChat(ctx context.Context, agent *ai.Agent, hist *history.Store, mem *memory.Manager, cfg *config.Config, chatID int64, p string) string {
	stored := hist.Get(chatID)
	// CLI has no /goal: TaskGoal stays empty so compaction summarises only
	// and never pins the prompt as a goal.
	opts := &ai.ProcessOptions{ChatID: chatID, Channel: "cli"}
	toolDefs := ""
	if agent != nil {
		toolDefs = agent.ToolDefinitionsJSON(opts)
	}
	if limit := cfg.EffectiveHistoryTokenBudget(); limit > 0 && len(stored) > 0 && history.TokenCountFullWithTools(renderedSystemPrompt(cfg, agent, opts), stored, p, toolDefs) >= limit {
		cctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		prevSummary := memory.LatestSummaryForUser(cfg.Workspace, chatID)
		transcript := memory.BuildTranscript(memory.TranscriptInput{
			UserMessage: p,
			PrevSummary: prevSummary,
			History:     stored,
		})
		rel, summary, cerr := mem.CompactWithSummaryBudgetForUserModel(cctx, transcript, cfg.EffectiveSummaryInputBudgetFor(""), chatID, cliCompactionModel(agent, cfg))
		cancel()
		if cerr != nil {
			log.Printf("compact: %v", cerr)
		} else if strings.TrimSpace(summary) != "" {
			stored = cliKeepAfterCompact(stored, summary, 0, cfg)
			_ = hist.Set(chatID, stored)
			fmt.Printf("(saved: %s)\n", rel)
		}
	}
	if cfg.ShowToolsPreview() {
		opts.OnTool = func(name string, args map[string]any) {
			fmt.Printf("?? %s\n", name)
		}
	}
	compactWithBudget := func(ctx context.Context, msgs []*messages.Message, budget int) ([]*messages.Message, error) {
		_, summary, err := mem.CompactWithSummaryBudgetForUserModel(ctx, msgs, cfg.EffectiveSummaryInputBudgetFor(""), chatID, cliCompactionModel(agent, cfg))
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(summary) == "" {
			return msgs, nil
		}
		kept := cliKeepAfterCompact(msgs, summary, budget, cfg)
		_ = hist.Set(chatID, kept)
		return kept, nil
	}
	opts.CompactWithBudget = compactWithBudget
	opts.Compact = func(ctx context.Context, msgs []*messages.Message) ([]*messages.Message, error) {
		return compactWithBudget(ctx, msgs, 0)
	}
	mem.MaybeStartFileCompactionAsync(config.DefaultWorkspaceFileTriggerTokens, config.DefaultWorkspaceFileTargetTokens, cliCompactionModel(agent, cfg))
	res := agent.ProcessMessage(ctx, p, stored, opts)
	var saved []*messages.Message
	if len(res.PersistHistory) > 0 {
		saved = messages.SanitizeHistoryMessages(res.PersistHistory)
	} else {
		saved = append(append([]*messages.Message{}, stored...), userMsg(p)...)
		saved = append(saved, messages.SanitizeHistoryMessages(res.ResponseMessages)...)
	}
	_ = hist.Set(chatID, saved)
	return res.Text
}

func renderedSystemPrompt(cfg *config.Config, agent *ai.Agent, opts *ai.ProcessOptions) string {
	mem := ""
	if b, err := os.ReadFile(cfg.MemoryPath()); err == nil {
		mem = string(b)
	}
	req := prompt.Request{
		Workspace: cfg.Workspace,
		Memory:    mem,
		Policy:    cfg.SkillsPolicy(),
		Timezone:  cfg.EffectiveTimezone(),
	}
	if agent != nil {
		req.ToolProtocol = agent.ToolProtocolPrompt(opts)
		req.MCP = agent.MCPPromptCatalog()
	}
	if opts != nil {
		req.Channel = opts.Channel
		if opts.ChatID != 0 {
			req.ChatID = strconv.FormatInt(opts.ChatID, 10)
		}
	}
	s, err := prompt.Build(req)
	if err != nil {
		return ""
	}
	return s
}

func userMsg(s string) []*messages.Message {
	m := &messages.Message{Role: "user"}
	messages.SetContentString(m, s)
	return []*messages.Message{m}
}

// ---------- config check / normalize ----------

func runConfig(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: puru config <check|normalize> [flags]")
	}
	switch args[0] {
	case "check":
		return runConfigCheck(args[1:])
	case "normalize":
		return runConfigNormalize(args[1:])
	default:
		return fmt.Errorf("unknown config command %q (want check or normalize)", args[0])
	}
}

func runConfigCheck(args []string) error {
	fs := flag.NewFlagSet("config check", flag.ContinueOnError)
	configPath := fs.String("config", "", "path to config.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected args: %s", strings.Join(fs.Args(), " "))
	}
	path := config.ResolvePath(*configPath)
	report, err := config.InspectFile(path)
	if err != nil {
		return err
	}
	fmt.Printf("config: %s\n", path)
	return printConfigReport(report)
}

func runConfigNormalize(args []string) error {
	fs := flag.NewFlagSet("config normalize", flag.ContinueOnError)
	configPath := fs.String("config", "", "path to config.json")
	write := fs.Bool("write", false, "write canonical config (creates .bak)")
	dropUnknown := fs.Bool("drop-unknown", false, "remove unknown keys")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected args: %s", strings.Join(fs.Args(), " "))
	}
	path := config.ResolvePath(*configPath)
	report, normalized, changed, err := config.NormalizeFile(path, config.NormalizeOptions{DropUnknown: *dropUnknown})
	if err != nil {
		return err
	}
	fmt.Printf("config: %s\n", path)
	_ = printConfigReport(report)
	if !*write {
		if changed {
			fmt.Println("status: changes needed (dry-run; use --write to apply)")
		} else {
			fmt.Println("status: already canonical")
		}
		printNormalizedPreview(normalized)
		return nil
	}
	if !changed {
		fmt.Println("status: already canonical (no write needed)")
		return nil
	}
	bak := path + ".bak"
	orig, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := os.WriteFile(bak, orig, 0o600); err != nil {
		return fmt.Errorf("write backup %s: %w", bak, err)
	}
	if err := os.WriteFile(path, normalized, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	fmt.Printf("backup: %s\n", bak)
	fmt.Printf("wrote:  %s\n", path)
	return nil
}

func printConfigReport(report config.Report) error {
	if !report.HasIssues() {
		fmt.Println("ok: config format looks canonical")
		return nil
	}
	for _, msg := range report.Messages() {
		fmt.Printf("- %s\n", msg)
	}
	return fmt.Errorf("%d config format issue(s)", len(report.Unknown)+len(report.Legacy))
}

func printNormalizedPreview(normalized []byte) {
	var v any
	if err := json.Unmarshal(normalized, &v); err != nil {
		fmt.Println(string(normalized))
		return
	}
	redacted := config.RedactConfigForDisplay(v)
	b, err := json.MarshalIndent(redacted, "", "  ")
	if err != nil {
		fmt.Println(string(normalized))
		return
	}
	fmt.Println("normalized (secrets redacted):")
	fmt.Println(string(b))
}

func logConfigWarnings(cfg *config.Config) {
	if cfg == nil {
		return
	}
	for _, w := range cfg.Warnings {
		log.Printf("config warning: %s", w)
	}
}

func runMCP(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: puru mcp <list|add|remove> ...")
	}
	// parse global-ish --config
	configPath := ""
	rest := []string{}
	for i := 0; i < len(args); i++ {
		if args[i] == "--config" && i+1 < len(args) {
			configPath = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if len(rest) == 0 {
		return errors.New("usage: puru mcp <list|add|remove|mode|timeout|repair> ...")
	}
	// config is optional for mcp; we only need config dir/workspace defaults.
	cfg, err := config.Load(configPath)
	if err != nil {
		// fallback to defaults
		cfg = &config.Config{Workspace: filepath.Join(config.DefaultDir(), "workspace"), ConfigDir: config.DefaultDir()}
	}
	store := mcp.NewStore(cfg.ConfigDir)
	mgr := mcp.NewManager(store, cfg.Workspace, cfg.ConfigDir)
	opTimeout := 60 * time.Second
	if to := mgr.Timeouts(); to.InstallTimeout() > opTimeout {
		opTimeout = to.InstallTimeout()
	}
	if to := mgr.Timeouts(); to.ConnectTimeout() > opTimeout {
		opTimeout = to.ConnectTimeout()
	}
	ctx, cancel := context.WithTimeout(context.Background(), opTimeout)
	defer cancel()
	switch rest[0] {
	case "list":
		if err := mgr.ConfigError(); err != nil {
			fmt.Println("config error:", err)
		}
		st := mgr.Statuses()
		if len(st) == 0 {
			fmt.Println("No MCP servers configured.")
			fmt.Println("Config:", store.Path)
			return nil
		}
		fmt.Println("Config:", store.Path)
		for _, s := range st {
			fmt.Printf("- %s [%s] enabled=%v connected=%v tools=%d\n", s.Name, s.Transport, s.Enabled, s.Connected, s.ToolCount)
			if s.Command != "" {
				fmt.Println("  command:", s.Command)
			}
			if s.URL != "" {
				fmt.Println("  url:", s.URL)
			}
			if s.LastError != "" {
				fmt.Println("  last_error:", s.LastError)
			}
		}
		return nil
	case "add":
		if len(rest) < 3 {
			return errors.New("usage: puru mcp add <name> <command> [args...]")
		}
		name := rest[1]
		command := rest[2]
		var cmdArgs []string
		if len(rest) > 3 {
			cmdArgs = rest[3:]
		}
		st, err := mgr.AddServer(ctx, name, mcp.ServerConfig{Transport: "stdio", Command: command, Args: cmdArgs, Enabled: boolPtr(true)})
		if err != nil {
			fmt.Println("saved with error:", err)
		}
		fmt.Printf("server=%s transport=%s enabled=%v connected=%v tools=%d\n", st.Name, st.Transport, st.Enabled, st.Connected, st.ToolCount)
		return nil
	case "remove":
		if len(rest) < 2 {
			return errors.New("usage: puru mcp remove <name>")
		}
		if err := mgr.RemoveServer(rest[1]); err != nil {
			return err
		}
		fmt.Println("removed", rest[1])
		return nil
	case "mode":
		if len(rest) < 2 {
			fmt.Println("ai_install mode:", mgr.AIInstallMode())
			return nil
		}
		if err := mgr.SetAIInstallMode(rest[1]); err != nil {
			return err
		}
		fmt.Println("ai_install mode:", mgr.AIInstallMode())
		return nil
	case "timeout":
		show := func() {
			to := mgr.Timeouts()
			fmt.Printf("connect=%ds call=%ds install=%ds\n", to.ConnectTimeoutSeconds, to.CallTimeoutSeconds, to.InstallTimeoutSeconds)
		}
		if len(rest) < 3 {
			show()
			return nil
		}
		secs, err := strconv.Atoi(rest[2])
		if err != nil {
			return fmt.Errorf("timeout must be seconds (1-%d)", mcp.MaxTimeoutSeconds)
		}
		if err := mgr.SetTimeout(rest[1], secs); err != nil {
			return err
		}
		show()
		return nil
	case "repair":
		if err := mgr.RestoreBackup(); err != nil {
			return err
		}
		fmt.Println("restored config from backup:", store.Path+".bak")
		return nil
	default:
		return fmt.Errorf("unknown mcp command %q", rest[0])
	}
}

func boolPtr(v bool) *bool { return &v }
