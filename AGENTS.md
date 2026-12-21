# AGENTS.md

PURU-AI is a Go 1.26 Telegram AI assistant (OpenAI-compatible + Gemini) with local file/shell tools, workspace memory, skills, scheduled jobs, and optional MCP servers. Single Go module; no frontend.

## Commands

- Do **not** run `go test`/`go vet`/`go build`/cross-builds locally unless asked; CI is the verifier (`ci.yml` verify: `go vet ./...` → `go test ./...` → `go build -o /dev/null ./...`, plus npm checks). `gofmt -s -w .` on touched Go files is fine. Workflow details: `.opencode/skills/puru-workflow/SKILL.md`.
- Root `AGENTS.md` is tracked; when it changes, **always include `AGENTS.md` in the commit and push** (user-requested repo rule).
- One test (when asked): `go test ./internal/ai -run TestToolProtocolPuruParse -v` (package path first, then `-run`).
- Run core CLI: `go run ./cmd/puru setup|gateway|chat|fetch|doctor|config|mcp ...` (`setup` token-only by default; `--full` prompts all).
- Debug without Telegram: prefer `go run ./cmd/puru chat "message"` (`go run ./cmd/cli "message"` is legacy). `chat` wires an MCP manager, so MCP tools work locally.
- Inspect prompt/tools: `go run ./cmd/dump-prompt --out SYSTEMPROMPT.md`, `go run ./cmd/dump-tools --out tool-dump`.
- npm checks (no build): `node --check npm/bin/puru.js`, `node --check npm/scripts/install.js`, `node --check npm/scripts/binary.js`, `node --test npm/scripts/install.test.js`.

## Entrypoints

- `cmd/launcher` (`puru`) ensures `puru-core`/`puru-updater`, checks/applies staged updates, then runs core; npm/Docker use it.
- `cmd/puru` core binary (setup/gateway/chat/fetch/doctor/config/mcp); release assets `puru-core-<tag>-<serial>-<os>-<arch>`.
- `cmd/updater` applies staged updates (`apply --bin-dir ...`) with journal/backup. State in `~/.puru/bin` (`current/pending/update-check/update-notify/journal`); `PURU_CORE_PATH`/`PURU_BIN_DIR`/`PURU_MANAGED` override, `version==dev` disables update UI/actions.
- Root `main.go` is legacy `go run .`; Docker uses launcher + core. Startup wiring is duplicated between `main.go` and `cmd/puru gateway` (signals/cancel cause, services) — mirror changes in both. Both call `App.PauseInterruptedGoals()` after init and `defer app.Close()` (closes the MCP manager).
- `cmd/cli` legacy REPL. Flow: Telegram long-poll → `ai.Agent.ProcessMessage` → langchaingo executor → tools (bounded by `max_iterations` default 500, `loop_delay_seconds` 3s; `run_shell_command` default 60s, max 300s).

## Telegram app (internal/app)

- Transport: `internal/telegram` over telego; test seam `newWithServer`, custom logger redacts tokens/suppresses expected `getUpdates` noise (don’t revert). `PollUpdates` treats cancel as clean stop with backoff on 409/network.
- Commands/callbacks/group `/ai`: `app.go` + `settings.go`; menu `menu.go` (`nav:*`), settings `st:*` in `settings.go`/`settings_manage.go` (keep old callback data). Unknown slash cmds return localized “not found”, not forwarded to AI; path-like text still normal. New slash command must be added to `builtinCommands` in `app.go` (allow-list; missing => rejected as unknown before handler), `handleCommand` switch, `botCommands()` in `internal/telegram/telegram.go`, menu/i18n as needed, and `internal/app/command_boundary_test.go`. Callback handlers run on the poll loop; long actions (MCP connect/restart/add, etc.) must answer callback then run async and edit the message.
- **Scope gotcha (important):** goal/model/token/history/profile are **user-scoped** (`msg.From.ID` / userID). Schedules are **chat-scoped** (`Chat.ID`). Menu callbacks receive both; use `userID` for goal/model/token/history/clear/profile and `chatID` for schedules. Group menus must not read/write goal via `chatID`.
- Compaction checkpoints are stored in history as checkpoint user messages (not injected into the system prompt). Goal state is persisted per user under `~/.puru/goal/<userID>.json` (`.txt` legacy migrated). On startup, `PauseInterruptedGoals()` pauses `active` goals (sets `paused` with restart reason) so `/goal resume` works after a crash/restart. Profile setup state is `~/.puru/profile/<userID>.json` (`active` flag only); profile content/progress comes from `workspace.USER.md` (`workspace.ProfileProgress`).
- `/settings` saves atomically with `.bak` and live-reloads through `saveAndReload`; on invalid save it restores the backup. Reload must preserve `agent.MCP` and `agent.ToolsBuild` (recreate only when `ConfigDir`/`Workspace` changed) — dropping MCP makes every MCP surface report “MCP manager not configured”.

## AI/tools/config notes (high-signal)

- Goal mode (`internal/goal` + app): `/goal`, mid-run compaction can create/update goals; classifier gets recent conversation transcript + latest user message (not last message alone) to resolve vague follow-ups. Judge may continue/pause/block/complete; restart pause only pauses active goals (`/goal resume`).
- OpenAI-compatible client (`internal/ai/openai`) sends `stream:true` + `Accept: text/event-stream` when streaming and sniffs response bodies (SSE `data:`/`event:`/comment vs JSON `{`/`[`) instead of trusting `Content-Type`, so gateways that label SSE as JSON or return SSE to non-stream judge/classifier calls still parse.
- Tools: `internal/ai/tools.go` registers; `tools_schema.go` is the single source for descriptions/params/output messages. New tool needs impl + schema + tests. `normalizeToolOutput` (`tool_result.go`, called from `agent.go`) produces the JSON envelope `{ok,tool,...}`. Default 12 tools; `web_search` is opt-in (13th) when a web_search provider is active; `mcp_manage` + dynamic `mcp__<server>__<tool>` proxies appear only when `Agent.MCP` is wired (proxies are built directly, not via `toolDescription()`/`toolSchemas`). `TestToolSchemaJSONSingleSource` exempts `web_search` and `mcp_manage` as opt-in. Skills load on demand by reading `skills/<name>/SKILL.md` via `read_file` (no active-skill tool system). `tools_method`: `native`/`puru`/`morph` (parsed by `PuruToolsParser`); providers `internal/ai/openai`, `internal/ai/genai`; aliases come from `model.models[]`.
- File/shell tools refuse `mcp.json` and its sidecars (`internal/ai/mcp_guard.go`): `write_file`/`edit_file`/`edit_file_by_line`/`append_file` are blocked for the MCP store path (`.bak`, `.tmp`, `.corrupt-*` included) and `run_shell_command action=run` is blocked when the command mentions `mcp.json`. Keep this guard; hand-edits bypass `Store.Save` and break the manager.
- Config/runtime: path precedence `--config` > `PURU_CONFIG` > `~/.puru/config.json`; only env overrides are `TELEGRAM_BOT_TOKEN`, `PURU_HOST`, `PURU_PORT` (applied at startup in `config.Load`; `.env.example` documents them). No `CONFIG` inline JSON and no read-only mode: `/settings` always saves to the config file, and `saveAndReload` uses `config.LoadFile` so bot edits take effect even for env-seeded fields (env re-applies on next restart). Missing config file + `TELEGRAM_BOT_TOKEN` boots token-only and the first save creates the file. `config.Load` creates workspace/seeds bootstrap+skills and ensures `~/.puru/history` (history stays under `~/.puru` even if `--config` elsewhere). Only `telegram_bot_token` is required; model may be empty (token-only) and gateway can run, then `/settings` live-reloads. Empty `telegram_allowed_users` = open access (warn only). `restrict_workspace` jails file tools + shell start `cwd` only (shell can still hit any host path the process can). Canonical `example.config.json` is enforced by `TestExampleConfigIsCanonical`; unknown keys warn/fail `puru config check`/`doctor` (fix via `puru config normalize --write`, creates `.bak`). Compaction % is over model `context_window` (assumed 40k if unknown); legacy `history_token_limit` still accepted. `model.models[]` inherit top-level fields when omitted; `context_window:0` => assumed default. `memory/context/` is managed by the system; long-term memory is `memory/MEMORY.md`. Default temp 0.7 if omitted; explicit 0 means provider default (no temp sent). `EffectiveGoalConfig()`/`EffectiveUpdateConfig()` return values, but `GoalEnabled()`/`UpdateEnabled()`/`AutoCheckEnabled()` are pointer-receiver methods — call them on addressable vars.

## MCP (internal/mcp)

- Config is a separate `~/.puru/mcp.json` (`PURU_MCP_CONFIG` overrides), **not** part of `config.json`/inspect/normalize. `mcp.example.json` is the reference (`ai_install: "confirm"`).
- `settings.ai_install` = `confirm` (default) / `auto` / `off`. Only the user changes it: `/mcp mode confirm|auto|off` or `puru mcp mode ...` — deliberately not an `mcp_manage` action, so the model cannot disable its own confirmation gate.
- A declined or timed-out confirmation is a **soft, per-attempt** result: `errMCPUserCancelled` → `{ok:true, cancelled:true, applied:false, retryable:true}`. Never turn it into a permanent-looking failure; models otherwise stop calling `mcp_manage` for the rest of the session.
- `Store.Load` recovers a corrupt `mcp.json` from `.bak` and keeps the broken copy as `.corrupt-<timestamp>`; `/mcp repair` / `puru mcp repair` restore manually. Surface `Manager.ConfigError()` in UI/prompt/`mcp_manage list` — `Statuses()` is best-effort and silently hides parse errors.
- `add`/`restart` set the config even when the server fails to connect: report `{saved:true, connected:false, warning, hint}` (partial success), not a hard error, so the model does not “fix” mcp.json by hand.
- New server tools are available on the **next user message** (the executor builds its tool map once per `ProcessMessage`); no gateway restart is needed. Hints and the MCP prompt catalog must say this.
- Telegram confirmation uses `ProcessOptions.Confirm` (inline buttons `mcp:confirm:`/`mcp:deny:`); normal messages and goal kickoff both wire `makeMCPConfirm`. Prompt catalog is wired via `PromptSlotMCP`/`Request.MCP` from `PromptCatalog()`.
- `ensureMCP()` in `internal/app/mcp.go` is the lazy fallback when a reload or partial init left `Agent.MCP` nil; keep it on all `/mcp` paths.
- HTTP MCP transport sets `DisableStandaloneSSE: true` (servers returning 409 on the standalone GET make the SDK kill the session with `standalone SSE stream: Conflict`), and `CallTool` reconnects once on `ErrConnectionClosed`/`ErrSessionMissing`.

## Release and CI

- Tag push `v*`/`V*` (or manual dispatch bump) runs Release: verify → tag → build launcher/core/updater (linux/darwin/windows × amd64/arm64 + linux/arm) → Docker GHCR → GitHub Release → npm publish (conditional).
- `npm-publish` runs only if changes since the previous version tag touch `cmd/launcher`, `internal/update`, `npm`, `go.mod`, `go.sum`, `Dockerfile`, or `.github/workflows/release.yml`; core-only changes skip npm (launcher auto-updates core).
- Manual dispatch bumps the latest `v*/V*`; when npm publishes, the workflow syncs `npm/package.json` from the tag (don’t hand-bump for release). Assets include `puru-<goos>-<goarch>` (launcher), `puru-core-<tag>-<serial>-<goos>-<goarch>`, `puru-updater-<goos>-<goarch>`, `puru-manifest.json`, `checksums.txt`. npm postinstall downloads the launcher only; the launcher fetches core/updater.
- `ci.yml` runs verify-only on every push/PR plus `dump-prompt`/`dump-tools` jobs that push `SYSTEMPROMPT.md` to `debug-systemprompt` and tool dumps to `debug-output-tools`; release logs go to `info` (don’t edit those branches). `openclaw-reference/` is gitignored read-only.

## Gotchas

- Linux-only tests: `internal/ai/exec_*_linux_test.go`, `exec_zombie_test.go` use `//go:build linux`; Windows skips them, CI (ubuntu-24.04) runs them.
- Root `AGENTS.md` is **tracked** in git (commit `f148b13`), not gitignored — local edits show up in `git status`.
- Profile setup (`/init`, private): guided session, not one-shot. `internal/profile` stores only `active`; progress = `workspace.ProfileProgress(USER.md)` (`##` sections without `PLACEHOLDER`). While active, non-command private messages route to setup (no busy-queue replay, no goal classify/judge/mid-run goal creation); `/cancel`, `/stop`, and the Stop button clear it; a complete profile blocks `/init`. `USER.md` placeholders are intentional markers.
- `FINAL_COMMIT.md` is a human-maintained changelog; don’t rewrite it for feature work.
