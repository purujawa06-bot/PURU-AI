# PURU-AI

[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat&logo=go&logoColor=white)](https://golang.org/)
[![License](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Docker Image](https://img.shields.io/badge/Docker-GHCR-blue?logo=docker&logoColor=white)](https://github.com/purujawa06-bot/PURU-AI/pkgs/container/puru-ai)

**PURU-AI** is a lightweight, high-performance AI assistant for Telegram, engineered in Go. It bridges OpenAI-compatible and Gemini models with a local execution engine and workspace memory.

[English](#english) | [Bahasa Indonesia](#bahasa-indonesia)

---

## English

### Highlights

- **Fast & lightweight** — Single Go binary, small footprint.
- **Local tools** — File operations, shell execution, web fetch/search, scheduled jobs.
- **Context management** — Long-term memory in `memory/MEMORY.md`, automatic compaction summaries in `memory/context/`; summaries are injected as conversation checkpoint messages (not system prompt).
- **LLM goal loop** — Detects user goals with an LLM classifier, judges completion after each turn, and continues until done/paused/blocked.
- **Bilingual UI** — Bot command/menu messages in English (`lang: "en"`) or Indonesian (`lang: "id"`).
- **Skills** — `skills/*/SKILL.md` catalog loaded on demand via `read_file`.
- **Security controls** — Workspace restriction, allowed Telegram users, exec memory cap. An empty `telegram_allowed_users` lets anyone use the bot; set your Telegram user ID to restrict access.

### Architecture

```mermaid
graph TD
    User[Telegram User] <--> Engine(PURU-AI Engine)
    Engine <--> LLM{AI Model API}
    Engine <--> Goal[Goal Classifier/Judge]
    Engine <--> Workspace[Local Workspace]
    Workspace --- Files[File System]
    Workspace --- Shell[Shell Exec]
    Workspace --- Skills[skills/SKILL.md]
    Engine --- State[memory/MEMORY.md + memory/context + History]
```

### Install

#### npm (recommended)

```bash
npm i -g @rikipurpur/puru-ai
puru setup
puru gateway
```

Useful commands:

```bash
puru setup        # interactive wizard, writes ~/.puru/config.json
puru gateway      # run Telegram bot (long-polling)
puru gateway --health --port 8080
puru chat "hello" # local debug without Telegram
puru doctor       # environment/config report
puru config check --config ~/.puru/config.json
puru config normalize --config ~/.puru/config.json --write
```

#### Docker

```bash
docker run -d --name puru-ai \
  -e TELEGRAM_BOT_TOKEN="YOUR_TOKEN" \
  -e PURU_PORT=8080 \
  -v puru-data:/root/.puru \
  ghcr.io/purujawa06-bot/puru-ai:latest
```

Config precedence: env overrides `TELEGRAM_BOT_TOKEN`, `PURU_HOST`, `PURU_PORT` at startup > file (`--config` > `PURU_CONFIG` > `~/.puru/config.json`). Only those three env vars are read (see `.env.example`); everything else lives in `config.json` and can be edited from Telegram `/settings` even when the config started from env.

#### Build from source

```bash
git clone https://github.com/purujawa06-bot/PURU-AI.git
cd PURU-AI
go build -o puru-ai ./cmd/puru
./puru-ai setup
./puru-ai gateway
```

### Telegram Commands

| Command | Description |
|---|---|
| `/menu` or `/help` | Show command menu |
| `/init` | Set up your profile (guided interview) |
| `/clear` | Clear history and goal |
| `/token` | Show token/context usage |
| `/stop` | Stop the running task |
| `/model` | List or switch AI model (`/model <name>`, `/model default`) |
| `/goal` | Show/set/pause/resume/clear goal |
| `/sched` | List scheduled jobs (`/sched remove <id>`) |
| `/mcp` | Manage MCP servers (`/mcp list|add|remove|enable|disable|runtimes|mode|repair`) |
| `/skills` | List installed skills |

In groups, use `/ai <question>`.
Unknown commands return a hint and are not sent to the AI.

`/init` runs as a guided session: it keeps asking until every `USER.md` field is filled, shows profile progress as `n/total` in the menu (✅ when complete), and offers a Stop button. Once the profile is complete, `/init` is no longer needed.

### Goal Behavior

PURU-AI goal mode is LLM-driven and compaction-triggered:

- A goal is created/updated **only when mid-run compaction is needed** (token overflow/limit), to reduce API cost.
- If no goal exists, the classifier LLM creates one from the current turn using the latest user message plus recent conversation transcript (so vague follow-ups like "send it here" can be resolved into a concrete deliverable).
- If a goal is `active`, it is kept as-is during compaction (no classifier call).
- If a goal is `paused` or `blocked`, the classifier may overwrite it on the next mid-run compaction.
- After each agent turn, an LLM judge returns `done`, `continue`, `blocked`, or `paused`. The judge trusts the assistant's final answer as primary evidence; missing tool-output evidence alone does not force `continue`.
- `continue` runs another turn automatically (max rounds/stalls limited).
- `done` marks the goal complete and clears it.
- `/goal <text>` sets a goal manually and starts immediately (kickoff).
- `/goal pause`, `/goal resume`, `/goal clear` are supported.

### Configuration

Canonical example: `example.config.json`.

Default workspace `AGENTS.md` / `SOUL.md` content was reorganized so each file owns one kind of rule (personality in `SOUL.md`, conventions/workflow in `AGENTS.md`, base safety rules in the system prompt). Existing workspace files are never rewritten; users with an older `SOUL.md` keep their current behavior. To adopt the new wording, copy from `internal/workspace/defaults/` or delete the file and let it be re-seeded.

```json
{
  "telegram_bot_token": "your_telegram_bot_token_here",
  "model": {
    "provider": "openai",
    "base_url": "https://api.openai.com/v1",
    "api_key": "sk-replace-with-openai-key",
    "default": "gpt-4o-mini",
    "temperature": 0.7,
    "tools_method": "native",
    "models": [
      { "name": "gpt-4o-mini", "model": "gpt-4o-mini", "context_window": 128000 }
    ]
  },
  "compaction": { "compact_at_percent": 75, "keep_percent": 10 },
  "lang": "en",
  "goal": { "enabled": true, "max_rounds": 10, "max_stalls": 3, "model": "" }
}
```

Important fields:

| Field | Description |
|---|---|
| `lang` | UI/command language: `en` or `id` (default `en`). |
| `model.tools_method` | Default tool protocol: `native` (default), `puru`, or `morph`. Use `puru`/`morph` for endpoints that reject native function calling. |
| `model.temperature` | Chat sampling temperature (default `0.7`). Explicit `0` uses the provider default. |
| `model.models[].context_window` | Model context window for compaction budgeting. |
| `compaction.compact_at_percent` | Trigger compaction when total request reaches this percent of context window. |
| `compaction.keep_percent` | Keep this percent of context window as recent tail after compaction. |
| `goal.enabled` | Enable LLM goal classifier/judge loop. |
| `goal.max_rounds` | Max continuation rounds (1-50, default 10). |
| `goal.max_stalls` | Pause after repeated no-progress rounds (default 3). |
| `goal.model` | Optional model alias for goal classifier/judge; empty uses active/default model. |
| `restrict_workspace` | Jail file tools and the shell working directory to the workspace (the example config sets `true`). |
| `telegram_allowed_users` | Telegram user IDs allowed to use the bot. Empty = anyone can use it; set your ID to restrict access. |

Legacy `history_token_limit` is still accepted for backward compatibility and normalized to `compaction`.

### Development

```bash
gofmt -s -w .
go vet ./...
go test ./...
go build ./...
```

---

## Bahasa Indonesia

### Sorotan

- **Cepat & ringan** — Satu binary Go, footprint kecil.
- **Tool lokal** — Operasi file, eksekusi shell, web fetch/search, jadwal.
- **Manajemen konteks** — Memori jangka panjang di `memory/MEMORY.md`, ringkasan compaction otomatis di `memory/context/`; ringkasan disuntikkan sebagai pesan checkpoint percakapan (bukan system prompt).
- **Goal loop berbasis LLM** — Mendeteksi goal user lewat classifier LLM, menilai selesai/tidak setelah tiap turn, dan melanjutkan otomatis sampai selesai/paused/blocked.
- **UI bilingual** — Pesan command/menu bot bisa English (`lang: "en"`) atau Indonesia (`lang: "id"`).
- **Skills** — Katalog `skills/*/SKILL.md` dimuat on demand via `read_file`.
- **Kontrol keamanan** — Pembatasan workspace, allowlist user Telegram, batas RAM exec. `telegram_allowed_users` kosong berarti siapa pun bisa memakai bot; isi Telegram user ID Anda untuk membatasi akses.

### Arsitektur

```mermaid
graph TD
    User[Pengguna Telegram] <--> Engine(PURU-AI Engine)
    Engine <--> LLM{API Model AI}
    Engine <--> Goal[Classifier/Judge Goal]
    Engine <--> Workspace[Workspace Lokal]
    Workspace --- Files[Sistem File]
    Workspace --- Shell[Eksekusi Shell]
    Workspace --- Skills[skills/SKILL.md]
    Engine --- State[memory/MEMORY.md + memory/context + Riwayat]
```

### Instalasi

#### npm (disarankan)

```bash
npm i -g @rikipurpur/puru-ai
puru setup
puru gateway
```

Perintah berguna:

```bash
puru setup        # wizard interaktif, menulis ~/.puru/config.json
puru gateway      # jalankan bot Telegram (long-polling)
puru gateway --health --port 8080
puru chat "halo"  # debug lokal tanpa Telegram
puru doctor       # laporan lingkungan/config
puru config check --config ~/.puru/config.json
puru config normalize --config ~/.puru/config.json --write
```

#### Docker

```bash
docker run -d --name puru-ai \
  -e TELEGRAM_BOT_TOKEN="TOKEN_ANDA" \
  -e PURU_PORT=8080 \
  -v puru-data:/root/.puru \
  ghcr.io/purujawa06-bot/puru-ai:latest
```

Prioritas config: override env `TELEGRAM_BOT_TOKEN`, `PURU_HOST`, `PURU_PORT` saat startup > file (`--config` > `PURU_CONFIG` > `~/.puru/config.json`). Hanya tiga env itu yang dibaca (lihat `.env.example`); sisanya ada di `config.json` dan tetap bisa diedit lewat Telegram `/settings` walaupun config awal berasal dari env.

#### Build dari source

```bash
git clone https://github.com/purujawa06-bot/PURU-AI.git
cd PURU-AI
go build -o puru-ai ./cmd/puru
./puru-ai setup
./puru-ai gateway
```

### Perintah Telegram

| Perintah | Deskripsi |
|---|---|
| `/menu` atau `/help` | Tampilkan menu perintah |
| `/init` | Atur profil Anda (wawancara singkat) |
| `/clear` | Bersihkan riwayat dan goal |
| `/token` | Lihat penggunaan token/konteks |
| `/stop` | Hentikan tugas yang berjalan |
| `/model` | Lihat atau ganti model AI (`/model <nama>`, `/model default`) |
| `/goal` | Lihat/atur/jeda/lanjutkan/hapus goal |
| `/sched` | Daftar jadwal (`/sched remove <id>`) |
| `/mcp` | Kelola server MCP (`/mcp list|add|remove|enable|disable|runtimes|mode|repair`) |
| `/skills` | Daftar skill terpasang |

Di grup, gunakan `/ai <pertanyaan>`.
Command yang tidak dikenal akan dibalas dengan petunjuk dan tidak dikirim ke AI.

`/init` berjalan sebagai sesi terpandu: bot terus bertanya sampai semua field `USER.md` terisi, menampilkan progres profil `n/total` di menu (✅ saat selesai), dan menyediakan tombol Hentikan. Setelah profil lengkap, `/init` tidak diperlukan lagi.

### Perilaku Goal

Mode goal PURU-AI berbasis LLM dan dipicu saat compaction:

- Goal dibuat/diperbarui **hanya saat mid-run compaction dibutuhkan** (overflow/batas token), untuk hemat API.
- Jika belum ada goal, classifier LLM membuat goal dari pesan turn saat ini memakai pesan user terbaru plus transkrip percakapan terbaru (supaya tindak lanjut yang samar seperti "kirim ke sini" bisa diubah jadi deliverable yang konkret).
- Jika goal `active`, goal dipertahankan saat compaction (tanpa panggilan classifier).
- Jika goal `paused` atau `blocked`, classifier boleh menimpa pada mid-run compaction berikutnya.
- Setelah tiap turn agent selesai, judge LLM mengembalikan `done`, `continue`, `blocked`, atau `paused`. Judge mempercayai jawaban akhir asisten sebagai bukti utama; tidak adanya bukti output tool saja tidak memaksa `continue`.
- `continue` menjalankan turn berikutnya otomatis (dibatasi max rounds/stalls).
- `done` menandai goal selesai dan menghapus goal.
- `/goal <text>` mengatur goal manual dan langsung mulai (kickoff).
- `/goal pause`, `/goal resume`, `/goal clear` didukung.

### Konfigurasi

Contoh kanonik: `example.config.json`.

Isi default `AGENTS.md` / `SOUL.md` di workspace dirapikan agar tiap file punya satu jenis aturan (kepribadian di `SOUL.md`, konvensi/alur kerja di `AGENTS.md`, aturan dasar keselamatan di system prompt). File workspace yang sudah ada tidak pernah ditimpa; user dengan `SOUL.md` lama tetap memakai perilaku file mereka. Untuk memakai susunan baru, salin dari `internal/workspace/defaults/` atau hapus file itu lalu biarkan di-seed ulang.

```json
{
  "telegram_bot_token": "your_telegram_bot_token_here",
  "model": {
    "provider": "openai",
    "base_url": "https://api.openai.com/v1",
    "api_key": "sk-replace-with-openai-key",
    "default": "gpt-4o-mini",
    "temperature": 0.7,
    "tools_method": "native",
    "models": [
      { "name": "gpt-4o-mini", "model": "gpt-4o-mini", "context_window": 128000 }
    ]
  },
  "compaction": { "compact_at_percent": 75, "keep_percent": 10 },
  "lang": "en",
  "goal": { "enabled": true, "max_rounds": 10, "max_stalls": 3, "model": "" }
}
```

Field penting:

| Field | Deskripsi |
|---|---|
| `lang` | Bahasa UI/command: `en` atau `id` (default `en`). |
| `model.tools_method` | Protokol tool default: `native` (default), `puru`, atau `morph`. Pakai `puru`/`morph` untuk endpoint yang menolak native function calling. |
| `model.temperature` | Temperature sampling chat (default `0.7`). `0` eksplisit memakai default provider. |
| `model.models[].context_window` | Jendela konteks model untuk perhitungan compaction. |
| `compaction.compact_at_percent` | Trigger ringkas saat total request mencapai persen ini dari context window. |
| `compaction.keep_percent` | Simpan persen ini dari context window sebagai tail terbaru setelah ringkas. |
| `goal.enabled` | Aktifkan classifier/judge goal LLM. |
| `goal.max_rounds` | Maksimal putaran lanjutan (1-50, default 10). |
| `goal.max_stalls` | Jeda setelah putaran tanpa kemajuan berulang (default 3). |
| `goal.model` | Alias model opsional untuk classifier/judge goal; kosong = model aktif/default. |
| `restrict_workspace` | Kurung tool file dan direktori kerja shell di dalam workspace (contoh config memakai `true`). |
| `telegram_allowed_users` | ID user Telegram yang boleh memakai bot. Kosong = siapa pun bisa; isi ID Anda untuk membatasi akses. |

`history_token_limit` lama masih diterima untuk kompatibilitas dan dinormalisasi ke `compaction`.

### Pengembangan

```bash
gofmt -s -w .
go vet ./...
go test ./...
go build ./...
```

---

## License

MIT. See `LICENSE`.
