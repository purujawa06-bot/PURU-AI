# CHANGELOG-PLAN.md

## 1) Daftar commit (branch `feat/telegram-ux-overhaul`)

1. `fe641c6` — `chore: baseline prompt dump and tool dump`
2. `4e88d77` — `feat(tgfmt): add Telegram HTML formatter package`
3. `f0adba5` — `refactor(app): unify Telegram send pipeline on tgfmt`
4. `f434c43` — `feat(ui): command cards, brand fix, and output style`
5. `b7185ff` — `feat(ai,ui): two-phase ToolEvent hook and live tool preview`
6. `c34ce12` — `fix(skills): remove use_skill remnants and add /skills on|off|info`
7. `db66845` — `feat(persona,onboarding): /start welcome, soul rewrite, prompt style, typing`

> Catatan: commit 5+6 digabung karena perubahan hook/renderer saling bergantung pada file yang sama.

## 2) Status item

| Item | Status | Alasan singkat |
|---|---:|---|
| Fase 0 baseline | ✅ | `go build/vet/test` hijau sebelum perubahan; baseline dump prompt/tools disimpan di `docs/`. |
| Fase 2 tgfmt package | ⚠️ | Ada `Escape`, `MarkdownToHTML` (goldmark), `Split` UTF-16 + reopen/close tag, `ToPlain`, `Trunc`, `Card`, test+fuzz seed; belum semua edge case plan diuji (tabel lebar/runewidth penuh, validator 30s fuzz, semua kasus markdown plan). |
| Fase 2 pipeline HTML tunggal | ⚠️ | `safeSend`/`safeReplyHTML` lewat pipeline HTML+split+fallback 400+retry 429; `parse_mode "Markdown"` tidak dipakai di jalur kirim; `EditMessage` dukung parse_mode; belum semua command direfactor ke builder Card penuh. |
| Fase 2 command cards/branding | ⚠️ | Branding ke PuruClaw, Help/Stop/Clear/Model/Goal/Token diperbaiki; belum semua command punya design system penuh/paginasi/hint konsisten total. |
| Fase 2 Output Style prompt | ✅ | Blok `Output Style` disuntikkan via `PromptSlotOutput`/`PromptSourceOutputPolicy`. |
| Fase 3 ToolEvent dua fase | ✅ | `ProcessOptions.OnTool` kini `func(ToolEvent)`, `ToolPhaseStart/End`, wrapper tool emit Start/End, caller/test utama diperbarui. |
| Fase 3 tool preview | ⚠️ | Preview HTML status 🔄/✅/❌, 8 langkah terakhir, durasi, label untuk 10 tool nyata, flush End; belum ada ticker goroutine debounce terpisah, belum masking secret penuh, belum config `tools_preview_mode`, belum renderer paket `internal/toolview` terpisah. |
| Fase 1 hapus use_skill | ✅ | Referensi `use_skill/stop_skill/run_shell_command/telegram_sendfile/edit_file_by_line` di `*.go` bersih (grep kosong). |
| Fase 1 /skills on/off/info | ⚠️ | Subcommand `on/off/info` ditambah, validasi policy, tulis atomik `active-skills.txt`; belum ada test khusus app untuk on/off/info/error/policy, scope masih global (diputuskan global). |
| Fase 1 skillstate/config | ✅ | Paket `internal/skillstate` dihapus; `SkillStateDir` dihapus dari config; mkdir skillstate dihapus. |
| Fase 4 SOUL/USER/prompt | ⚠️ | SOUL.md default ditulis ulang, migrasi hash SOUL/USER lama default, USER.md tanpa PLACEHOLDER, prompt kernel tidak lagi "act silently"; belum ada blok First contact penuh/profil per-id/language_code Telegram/sapaan >12 jam/eval 10 skenario. |
| Fase 4 /start & onboarding | ⚠️ | `/start` dikenali, ada sambutan statis; belum ada deteksi first contact penuh, profil `~/.puru/users/<id>.json`, onboarding config, /reset-profile, /clear tetap aman tapi profil belum ada. |
| Fase 4 typing action | ⚠️ | `SendChatAction` wrapper ditambah dan typing loop dipakai di path proses utama; belum diverifikasi manual di Telegram. |
| B-bugs B-1..B-15 | ⚠️ | Sebagian teratasi (B-1,B-2,B-3,B-5,B-6,B-7,B-9,B-10 sebagian,B-11,B-12 sebagian,B-13,B-15). Belum audit/tes lengkap semua item; B-4/B-8/B-14 belum ditutup penuh. |
| V-1..V-6 verifikasi | ⚠️ | V-3/V-4 sebagian ter-cover; V-1/V-2/V-5/V-6 belum diaudit penuh. |
| Fase 5 wajib | ❌ | Belum implement `/status`, deteksi tool-loop berulang, slog terstruktur; batas iterasi sudah ada di agent tapi belum disesuaikan ke UX plan. |
| Fase 6/penutup | ❌ | README/example.config.json belum diperbarui; `-race` CI belum ditambah; CHANGELOG ini dibuat; belum ada full verifikasi manual Telegram. |

## 3) Keputusan desain

- **Active skills scope = global workspace** (`<workspace>/skills/active-skills.txt`). Alasan: sesuai perilaku v6.11.0 yang baru dirilis dan implementasi existing; Opsi C per-chat butuh migrasi/state lebih besar. Risiko: multi-user/grup berbagi skill aktif. Dicatat sebagai keterbatasan.
- **Markdown->HTML pakai goldmark + renderer custom** (bukan regex berantai) untuk keamanan tag/code fence; dependensi baru: `github.com/yuin/goldmark`, `github.com/mattn/go-runewidth`.
- **Pipeline kirim tunggal HTML**: AI markdown dikonversi ke HTML lalu split; command tetap HTML. Fallback plain text saat parse error 400; retry 429 dengan `retry_after`.
- **OnTool dua fase** diubah langsung di satu commit dengan update caller/test (tanpa adapter lama) karena codebase kecil dan compiler menangkap call site.
- **Preview HTML di EditMessage**: sekarang edit dengan `parse_mode=HTML`; throttle 1.2s + flush pada End. Belum ticker goroutine terpisah.
- **`/start` ditambah sebagai command**; sambutan statis (tanpa LLM). First-contact profiling penuh belum selesai.

## 4) Hasil verifikasi

Jalankan ulang dan lampirkan output mentah di laporan akhir.

- `go build ./...` — ✅
- `go vet ./...` — ✅
- `go test ./...` — ✅ (lihat output terlampir saat run final)
- `grep -rn "use_skill\|run_shell_command\|telegram_sendfile\|edit_file_by_line" --include=*.go .` — ✅ kosong
- `grep parse_mode "Markdown"` jalur kirim — ✅ tidak ada; hanya test telegram lama yang sempat ada sudah diubah ke HTML
- Diff `cmd/dump-prompt` vs `docs/baseline-prompt.txt` — ⚠️ berubah sesuai Output Style, identitas, conversation style (disengaja). Perlu regenerate dan lampirkan diff.
- `go test ./internal/tgfmt/...` — ✅
- Fuzz 30 detik — ❌ belum dijalankan
- `go test -race ./...` — ❌ belum dijalankan penuh (dan CI belum diubah)

## 5) Risiko & hal yang perlu diuji manual

- **Belum diuji manual Telegram** (semua skenario plan 2.9/3.4/4.6/5/penutup): `/start`, welcome, command cards, `/skills on|off|info`, preview tool HTML, jawaban panjang/code block/tabel, grup `/ai`, flood 429, typing action. **Jangan anggap lulus.**
- **Multi-user scope skills** masih global; perlu keputusan produk.
- **Renderer preview** belum ticker/debounce sempurna; event bisa jarang telat tampil jika tidak ada End.
- **Command formatting** belum sepenuhnya seragam via `tgfmt.Card`.
- **Onboarding/profile** belum lengkap (tidak ada `~/.puru/users/<id>.json`, tidak ada first-contact prompt block). /start saat ini hanya sambutan.
- **Secret masking** di preview belum lengkap.
- **README/example.config.json/CI -race** belum diperbarui.
