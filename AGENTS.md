# AGENTS.md

PURU-AI is a Go 1.26 Telegram AI assistant (OpenAI-compatible + Gemini) with local file/shell tools, workspace memory, skills, and scheduled jobs. Single Go module; no frontend.

## Commands

- Normal workflow: do **not** run `go test`/`go vet`/`go build`/cross-builds locally unless asked; CI `verify` runs `go vet ./...` → `go test ./...` → `go build ./...`. `gofmt -s -w .` on touched Go files is fine. (See `.opencode/skills/puru-workflow/SKILL.md`.)
- One test (when asked): `go test ./internal/ai -run TestToolProtocolPuruParse -v` (package path first, then `-run`).
- Run core CLI: `go run ./cmd/puru setup|gateway|chat|fetch|doctor|config ...` (`setup` token-only by default; `--full` prompts all).
- Debug without Telegram: prefer `go run ./cmd/puru chat "message"` (`go run ./cmd/cli "message"` is legacy).
- Inspect prompt/tools: `go run ./cmd/dump-prompt --out SYSTEMPROMPT.md`, `go run ./cmd/dump-tools --out tool-dump`.
- npm checks (no build): `node --check npm/bin/puru.js`, `node --check npm/scripts/install.js`, `node --check npm/scripts/binary.js`, `node --test npm/scripts/install.test.js`.

## Entrypoints

- `cmd/launcher` (`puru`) ensures `puru-core`/`puru-updater`, checks/applies staged updates, then runs core; npm/Docker use it.
- `cmd/puru` core binary (setup/gateway/chat/fetch/doctor/config); release assets `puru-core-<tag>-<serial>-<os>-<arch>`.
- `cmd/updater` applies staged updates (`apply --bin-dir ...`) with journal/backup. State in `~/.puru/bin` (`current/pending/update-check/update-notify/journal`); `PURU_CORE_PATH`/`PURU_BIN_DIR`/`PURU_MANAGED` override, `version==dev` disables update UI/actions.
- Root `main.go` is legacy `go run .`; Docker uses launcher + core. Startup wiring duplicated between `main.go` and `cmd/puru gateway` (signals/cancel cause, services) — mirror changes in both. Both call `App.PauseInterruptedGoals()` after init and `defer app.Close()` (closes MCP manager) so changes must be mirrored.
- `cmd/cli` legacy REPL. Flow: Telegram long-poll → `ai.Agent.ProcessMessage` → langchaingo executor → tools (bounded by `max_iterations` default 500, `loop_delay_seconds` 3s; `run_shell_command` default 60s, max 300s).

## Telegram app (internal/app)

- Transport: `internal/telegram` over telego; test seam `newWithServer`, custom logger redacts tokens/suppresses expected `getUpdates` noise (don’t revert). `PollUpdates` treats cancel as clean stop with backoff on 409/network.
- Commands/callbacks/group `/ai`: `app.go` + `settings.go`; menu `menu.go` (`nav:*`), settings `st:*` in `settings.go`/`settings_manage.go` (keep old callback data). Unknown slash cmds return localized “not found”, not forwarded to AI; path-like text still normal. New slash command must be added to `builtinCommands` in `app.go` (allow-list; missing => rejected as unknown before handler), `handleCommand` switch, `botCommands()` in `internal/telegram/telegram.go`, menu/i18n as needed, and `internal/app/command_boundary_test.go`. Callback handlers run on the poll loop; long actions (MCP connect/restart/add, etc.) must answer callback then run async and edit the message.
- **Scope gotcha (important):** goal/model/token/history/profile are **user-scoped** (`msg.From.ID` / userID). Schedules are **chat-scoped** (`Chat.ID`). Menu callbacks receive both; use `userID` for goal/model/token/history/clear/profile and `chatID` for schedules. Group menus must not read/write goal via `chatID`.
- Compaction checkpoints stored in history as checkpoint user messages (not injected into system prompt). Goal state persisted per user under `~/.puru/goal/<userID>.json` (`.txt` legacy migrated). On startup, `PauseInterruptedGoals()` pauses any `active` goals (set to `paused` with restart reason) so `/goal resume` works after crash/restart. Profile setup state is `~/.puru/profile/<userID>.json` (`active` flag only); profile content/progress comes from `workspace.USER.md` (`workspace.ProfileProgress`).

## AI/tools/config notes (high-signal)

- Goal mode (`internal/goal` + app): `/goal`, mid-run compaction can create/update goals; judge may continue/pause/block/complete. Judge/continuation behavior unchanged by restart pause (paused goals resume via command/menu).
- Tools: `internal/ai/tools.go` registers; `tools_schema.go` is source of truth for descriptions/params. New tool needs impl + schema + tests. `normalizeToolOutput` (`tool_result.go`, called from `agent.go`) produces JSON envelope `{ok,tool,...}`. Default 12 tools; `web_search` opt-in (13th) when `web_search.aistudio` active; `mcp_manage` + dynamic `mcp__<server>__<tool>` proxies appear only when `Agent.MCP` is wired (MCP proxy tools are built directly, not via `toolDescription()`/`toolSchemas`). `TestToolSchemaJSONSingleSource` exempts `web_search` and `mcp_manage` as opt-in. Skills loaded on-demand by reading `skills/<name>/SKILL.md` via `read_file` (no active-skill tool system). `tools_method`: `native`/`puru`/`morph` (parsed by `PuruToolsParser`); providers `internal/ai/openai`, `internal/ai/genai`; aliases from `model.models[]`.
- MCP: `internal/mcp` (manager/store/transport). Config is separate `~/.puru/mcp.json` (`PURU_MCP_CONFIG` overrides), **not** part of `config.json`/inspect/normalize. `mcp_manage add/remove` is gated by `settings.ai_install` (`confirm` default) via `ProcessOptions.Confirm` (Telegram inline buttons `mcp:confirm:`/`mcp:deny:`); CLI `puru mcp list|add|remove`. Prompt catalog wired via `PromptSlotMCP`/`Request.MCP`.
- Config/runtime: precedence inline `CONFIG` > `--config` > `PURU_CONFIG` > `~/.puru/config.json`. `config.Load` creates workspace/seeds bootstrap+skills and ensures `~/.puru/history` (history stays under `~/.puru` even if `--config` elsewhere). Only `telegram_bot_token` required; model may be empty (token-only) and gateway can run then `/settings` live-reloads. Empty `telegram_allowed_users` = open access (warn only). `restrict_workspace` jails file tools + shell start `cwd` only (shell can still hit any host path the process can). Canonical `example.config.json` enforced by `TestExampleConfigIsCanonical`; unknown keys warn/fail `puru config check`/`doctor` (fix via `puru config normalize --write`, creates `.bak`). Compaction % over model `context_window` (assumed 40k if unknown); legacy `history_token_limit` still accepted. `model.models[]` inherit top-level fields when omitted; `context_window:0` => assumed default. `memory/context/` managed by system; long-term memory `memory/MEMORY.md`. Default temp 0.7 if omitted; explicit 0 means provider default (no temp sent). `/settings` writes atomically with `.bak`, reloads via `config.Load`; on invalid save restores backup. `EffectiveGoalConfig()`/`EffectiveUpdateConfig()` return values but `GoalEnabled()`/`UpdateEnabled()`/`AutoCheckEnabled()` are pointer-receiver methods — call on addressable vars.

## Release and CI

- Tag push `v*`/`V*` (or manual dispatch bump) runs Release: verify → tag → build launcher/core/updater (linux/darwin/windows × amd64/arm64 + linux/arm) → Docker GHCR → GitHub Release → npm publish (conditional).
- `npm-publish` runs only if changes since previous version tag touch `cmd/launcher`, `internal/update`, `npm`, `go.mod`, `go.sum`, `Dockerfile`, or `.github/workflows/release.yml`; core-only skips npm (launcher auto-updates core).
- Manual dispatch bumps latest `v*/V*`; when npm publishes, workflow syncs `npm/package.json` from tag (don’t hand-bump for release). Assets include `puru-<goos>-<goarch>` (launcher), `puru-core-<tag>-<serial>-<goos>-<goarch>`, `puru-updater-<goos>-<goarch>`, `puru-manifest.json`, `checksums.txt`. npm postinstall downloads launcher only; launcher fetches core/updater.
- CI pushes generated `SYSTEMPROMPT.md`/tool dumps to `debug-systemprompt`/`debug-output-tools`, release logs to `info` (don’t edit). `openclaw-reference/` is gitignored read-only.

## Gotchas

- Linux-only tests: `internal/ai/exec_*_linux_test.go`, `exec_zombie_test.go` use `//go:build linux`; Windows skips, CI (ubuntu-24.04) runs them.
- Root `AGENTS.md` is gitignored (`.gitignore: AGENTS.md`) and stays local/untracked; do not expect it in commits.
- Profile setup (`/init`, private): guided session, not one-shot. `internal/profile` stores only `active`; progress = `workspace.ProfileProgress(USER.md)` (`##` sections without `PLACEHOLDER`). While active, non-command private messages route to setup (no busy-queue replay, no goal classify/judge/mid-run goal creation); `/cancel`, `/stop`, and the Stop button clear it; a complete profile blocks `/init`. `USER.md` placeholders are intentional markers.