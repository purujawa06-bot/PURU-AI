// Package i18n provides UI/command message catalogs for PURU-AI.
package i18n

import (
	"fmt"
	"strings"
)

// Lang is a supported UI language.
type Lang string

const (
	EN Lang = "en"
	ID Lang = "id"
)

// Normalize canonicalizes a language code. Empty/unknown defaults to English.
func Normalize(s string) Lang {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "id", "indonesia", "id-id", "in":
		return ID
	default:
		return EN
	}
}

// Messages contains UI strings for one language.
type Messages struct {
	Lang Lang

	Unauthorized          string
	GroupAIHint           string
	Busy                  string
	Queued                string
	StopStopped           string
	StopNone              string
	HistoryCleared        string
	DownloadFailed        func(err string) string
	ResponseTooLongNotice string
	ResponseTooLongFile   string
	Thinking              string
	Compacting            string
	InitUserMessage       string
	MenuProfile           string
	InitInProgress        func(filled, total int) string
	InitComplete          string
	InitAlreadyComplete   string
	InitStopped           string

	Help        string
	MenuCommand string
	HelpCommand string

	TokenTitle       string
	TokenUsage       func(used, limit, pct, left string) string
	TokenWindow      func(window string, assumed bool) string
	TokenPolicy      func(compactAt, compactAtPct, keep, keepPct string) string
	TokenRemaining   func(left string) string
	TokenAssumed     string
	TokenNoAutoLimit string
	CompactNone      string
	CompactDone      func(tokens int) string
	CompactFailed    string

	GoalNone             string
	GoalShow             func(objective, status, reason string, rounds, maxRounds int) string
	GoalSet              string
	GoalCleared          string
	GoalPaused           string
	GoalResumed          string
	GoalComplete         string
	GoalLimit            func(maxRounds int) string
	GoalStalled          func(reason string) string
	GoalBlocked          func(reason string) string
	GoalPausedByUser     string
	GoalNoActive         string
	GoalNoPaused         string
	GoalNoGoal           string
	GoalUsage            string
	GoalSaveFailed       func(err string) string
	GoalDisabled         string
	GoalPausedByRestart  string
	GoalObjectiveTooLong func(limit int) string

	ModelNotConfigured string
	ModelNotReady      string
	SettingsTitle      string
	SettingsNotPrivate string
	SettingsSaved      string
	SettingsCancelled  string
	SettingsInvalid    func(err string) string
	SettingsAsk        func(field, current string) string
	SettingsClosed     string
	SettingsUnknown    string
	UnknownCommand     func(cmd string) string
	ModelListTitle     string
	ModelListHint      string
	ModelReset         func(name string) string
	ModelUnknown       func(name string) string
	ModelSet           func(name string) string
	ModelSaveFailed    func(err string) string

	SchedUnavailable func(err string) string
	SchedRemoved     func(id string) string
	SchedRemoveFail  func(err string) string
	SchedListFail    func(err string) string
	SchedNone        string
	SchedListTitle   string

	SkillsUnavailable func(err string) string
	SkillsNone        string
	SkillsTitle       func(installed int) string

	ScheduleEmptyOutput string
	ScheduleFileCaption string

	// Navigation / menu screens
	MenuTitle              string
	MenuHomeHint           string
	MenuClosed             string
	BtnBack                string
	BtnHome                string
	BtnClose               string
	BtnRefresh             string
	BtnCancel              string
	BtnOpenSettings        string
	BtnModel               string
	BtnGoal                string
	BtnSched               string
	BtnSkills              string
	BtnToken               string
	BtnMCP                 string
	BtnClear               string
	BtnStop                string
	BtnInit                string
	BtnInitStop            string
	MenuModel              string
	MenuGoal               string
	MenuSched              string
	MenuSkills             string
	MenuToken              string
	MenuMCP                string
	MenuClearConfirm       string
	MenuClearYes           string
	MenuClearDone          string
	MenuStopResult         string
	MenuNoModel            string
	MenuGoalNoneShort      string
	MenuGoalAsk            string
	MenuGoalAskGroup       string
	MenuSchedEmpty         string
	MenuSchedDeleted       func(id string) string
	MenuSchedToggled       func(name string, enabled bool) string
	MenuSchedNotFound      string
	MenuSchedConfirmDelete func(name string) string
	MenuSchedDeleteYes     string
	MenuSchedToggleOn      string
	MenuSchedToggleOff     string
	MenuSchedDeleteBtn     string
	MenuModelReset         string
	MenuModelSet           func(name string) string
	MenuModelUnknown       string
	MenuActionFailed       func(err string) string
	MenuPrivateOnly        string

	// Update
	BtnUpdate             string
	BtnUpdateNow          string
	BtnUpdateCheck        string
	MenuUpdateTitle       string
	MenuUpdateCurrent     func(cur, latest, launcher string) string
	MenuUpdateAvailable   func(latest string) string
	MenuUpdateNone        string
	MenuUpdateChecking    string
	MenuUpdateStaged      func(ver string) string
	MenuUpdateDisabled    string
	MenuUpdateFailed      func(err string) string
	MenuUpdateLauncherOld func(min string) string

	MenuNotModified        string
	MenuUseCommand         func(cmd string) string
	SettingsAddUserPrompt  string
	SettingsAddUserWarn    string
	SettingsTimezonePrompt string
	SettingsBack           string
	SettingsCloseBtn       string
	SettingsCancelBtn      string
	SettingsRefreshBtn     string
}

// M returns the message catalog for lang.
func M(lang Lang) Messages {
	if lang == ID {
		return indonesian
	}
	return english
}

var english = Messages{
	Lang:           EN,
	Unauthorized:   "⛔ <b>Access denied.</b>\nYou are not registered to use this bot.",
	GroupAIHint:    "Use <code>/ai &lt;question&gt;</code> to ask me in this group.",
	Busy:           "⏳ I’m still processing your previous message. Please wait a moment.",
	Queued:         "📝 Message received. I’ll include it in the current task.",
	StopStopped:    "⏹️ <b>Stopped.</b>\nThe running task has been cancelled.",
	StopNone:       "No task is currently running.",
	HistoryCleared: "✅ <b>History cleared.</b>",
	DownloadFailed: func(err string) string {
		return "⛔ <b>Failed to download the uploaded file.</b>\n<code>" + htmlEscape(err) + "</code>"
	},
	ResponseTooLongNotice: "⚠️ The response is too long and was sent as a file.",
	ResponseTooLongFile:   "Full response.",
	Thinking:              "⏳ Working…",
	Compacting:            "🗜️ Compacting memory…",
	InitUserMessage:       "Set up my profile.",
	MenuProfile:           "Profile",
	InitInProgress: func(filled, total int) string {
		return fmt.Sprintf("🧭 <b>Profile setup in progress.</b>\nProgress: <code>%d/%d</code> sections filled.\n\nReply with your answer, or press Stop setup to leave.", filled, total)
	},
	InitComplete:        "✅ <b>Profile setup complete.</b>\nYour USER.md is filled in.",
	InitAlreadyComplete: "✅ Your profile is already complete. /init is no longer needed.",
	InitStopped:         "⏹️ <b>Profile setup stopped.</b>\nYou can run /init again anytime.",
	MenuCommand:         "menu",
	HelpCommand:         "help",
	Help: strings.Join([]string{
		"<b>PURU-AI</b>",
		"Send any message to start a conversation.",
		"",
		"<b>Commands</b>",
		"<code>/menu</code> — Show this menu",
		"<code>/init</code> — Set up your profile",
		"<code>/settings</code> — Configure bot (model, access, language)",
		"<code>/clear</code> — Clear history and goal",
		"<code>/token</code> — Show token usage",
		"<code>/compact</code> — Summarize conversation history now",
		"<code>/stop</code> — Stop the running task",
		"<code>/model</code> — List or switch AI model",
		"<code>/goal</code> — Show, set, pause, resume, or clear goal",
		"<code>/sched</code> — List scheduled jobs",
		"<code>/mcp</code> — Manage MCP servers (list/add/remove/enable/disable)",
		"<code>/skills</code> — List installed skills",
		"<code>/update</code> — Check/install the latest PURU version",
		"",
		"<b>Groups</b>",
		"Use <code>/ai &lt;question&gt;</code> to ask a question.",
	}, "\n"),
	TokenTitle: "📊 <b>Token Usage</b>",
	TokenUsage: func(used, limit, pct, left string) string {
		return "<b>Memory:</b> <code>" + used + " / " + limit + "</code> (" + pct + ")"
	},
	TokenWindow: func(window string, assumed bool) string {
		s := "<b>Context window:</b> <code>" + window + "</code>"
		if assumed {
			s += " <i>(assumed)</i>"
		}
		return s
	},
	TokenPolicy: func(compactAt, compactAtPct, keep, keepPct string) string {
		return "<b>Compaction:</b> at <code>" + compactAt + "</code> (" + compactAtPct + "%), keep <code>" + keep + "</code> (" + keepPct + "%)"
	},
	TokenRemaining:   func(left string) string { return "<b>Remaining before compaction:</b> <code>" + left + "</code>" },
	TokenAssumed:     "assumed",
	TokenNoAutoLimit: "📊 <b>Token Usage</b>\n<b>Auto-compaction:</b> <i>off for this model (context window unknown)</i>\nUse <code>/compact</code> to compact manually, or set context_window in config.",
	CompactNone:      "Nothing to compact yet — no conversation history.",
	CompactDone: func(tokens int) string {
		return "🗜️ <b>Compacted.</b> History is now ~" + fmt.Sprintf("%d", tokens) + " tokens."
	},
	CompactFailed: "⛔ <b>Compaction failed.</b> History was kept as-is; try again in a moment.",

	GoalNone: "No goal is currently set. Use <code>/goal &lt;text&gt;</code> to set one.",
	GoalShow: func(objective, status, reason string, rounds, maxRounds int) string {
		b := strings.Builder{}
		b.WriteString("🎯 <b>Goal</b>\n")
		b.WriteString("<b>Status:</b> <code>" + htmlEscape(status) + "</code>\n")
		b.WriteString("<b>Rounds:</b> <code>" + fmt.Sprintf("%d/%d", rounds, maxRounds) + "</code>\n")
		if strings.TrimSpace(reason) != "" {
			b.WriteString("<b>Last reason:</b> " + htmlEscape(reason) + "\n")
		}
		b.WriteString("\n<b>Objective</b>\n" + htmlEscape(objective))
		return b.String()
	},
	GoalSet:      "🎯 <b>Goal set.</b> Starting now.",
	GoalCleared:  "✅ <b>Goal cleared.</b>",
	GoalPaused:   "⏸️ <b>Goal paused.</b>",
	GoalResumed:  "▶️ <b>Goal resumed.</b>",
	GoalComplete: "✅ <b>Goal achieved.</b>",
	GoalLimit: func(maxRounds int) string {
		return "⏸️ <b>Goal paused.</b>\nReached the limit of " + fmt.Sprintf("%d", maxRounds) + " rounds."
	},
	GoalStalled: func(reason string) string {
		return "⏸️ <b>Goal paused.</b>\nNot making progress: " + htmlEscape(reason)
	},
	GoalBlocked:      func(reason string) string { return "⚠️ <b>Goal blocked.</b>\n" + htmlEscape(reason) },
	GoalPausedByUser: "Paused by the user.",
	GoalNoActive:     "No active goal to pause.",
	GoalNoPaused:     "No paused goal to resume.",
	GoalNoGoal:       "No goal is set.",
	GoalUsage:        "Usage: <code>/goal &lt;objective&gt;</code> | <code>pause</code> | <code>resume</code> | <code>clear</code>",
	GoalSaveFailed: func(err string) string {
		return "⛔ <b>Failed to save goal.</b>\n<code>" + htmlEscape(err) + "</code>"
	},
	GoalDisabled:        "Goal automation is disabled in config (<code>goal.enabled=false</code>).",
	GoalPausedByRestart: "Paused after restart (previous run was interrupted). Use /goal resume to continue.",
	GoalObjectiveTooLong: func(limit int) string {
		return "⛔ <b>Goal objective too long.</b>\nLimited to " + fmt.Sprintf("%d", limit) + " characters."
	},

	ModelNotConfigured: "Model registry is not configured.",
	ModelNotReady:      "⚠️ <b>AI model is not configured yet.</b>\nOpen <code>/settings</code> to set provider, API key, and default model.",
	SettingsTitle:      "⚙️ <b>Settings</b>",
	SettingsNotPrivate: "Buka <code>/settings</code> di chat private dengan bot (bukan di grup).",
	SettingsSaved:      "✅ Tersimpan.",
	SettingsCancelled:  "Dibatalkan.",
	SettingsInvalid:    func(err string) string { return "⛔ Nilai tidak valid: <code>" + htmlEscape(err) + "</code>" },
	SettingsAsk: func(field, current string) string {
		cur := strings.TrimSpace(current)
		if cur == "" {
			cur = "(kosong)"
		}
		return "✏️ <b>" + htmlEscape(field) + "</b>\nSekarang: <code>" + htmlEscape(cur) + "</code>\n\nKirim nilai baru sebagai pesan.\nKetik <code>/cancel</code> untuk batal."
	},
	SettingsClosed:  "Settings closed.",
	SettingsUnknown: "Unknown settings action.",
	UnknownCommand: func(cmd string) string {
		return "❓ <b>Unknown command:</b> <code>" + htmlEscape(cmd) + "</code>\nType <code>/menu</code> to see available commands."
	},
	ModelListTitle:  "<b>Models</b>",
	ModelListHint:   "Use <code>/model &lt;name&gt;</code> to switch. Use <code>/model default</code> to reset.",
	ModelReset:      func(name string) string { return "✅ Model reset to default: <code>" + htmlEscape(name) + "</code>" },
	ModelUnknown:    func(name string) string { return "Unknown model: <code>" + htmlEscape(name) + "</code>" },
	ModelSet:        func(name string) string { return "✅ Model set to <code>" + htmlEscape(name) + "</code>" },
	ModelSaveFailed: func(err string) string { return "⛔ Failed to save model: <code>" + htmlEscape(err) + "</code>" },

	SchedUnavailable: func(err string) string { return "Schedule unavailable: <code>" + htmlEscape(err) + "</code>" },
	SchedRemoved:     func(id string) string { return "✅ Removed job <code>" + htmlEscape(id) + "</code>." },
	SchedRemoveFail:  func(err string) string { return "Cannot remove job: <code>" + htmlEscape(err) + "</code>" },
	SchedListFail:    func(err string) string { return "Cannot list jobs: <code>" + htmlEscape(err) + "</code>" },
	SchedNone:        "No scheduled jobs.\nAsk me to schedule something, e.g. <i>\"every day at 06:00 check stock prices\"</i>.",
	SchedListTitle:   "⏰ <b>Scheduled Jobs</b>",

	SkillsUnavailable: func(err string) string { return "Skills unavailable: <code>" + htmlEscape(err) + "</code>" },
	SkillsNone:        "No skills installed. Ask me to find one, e.g. <i>\"find a skill for PDF\"</i>.",
	SkillsTitle: func(installed int) string {
		return fmt.Sprintf("🧩 <b>Skills</b> (%d installed)", installed)
	},

	ScheduleEmptyOutput: "Scheduled task finished with no output.",
	ScheduleFileCaption: "Scheduled task output.",

	MenuTitle:         "🏠 <b>PURU Menu</b>",
	MenuHomeHint:      "Choose an action below.",
	MenuClosed:        "Menu closed.",
	BtnBack:           "⬅️ Back",
	BtnHome:           "🏠 Menu",
	BtnClose:          "✖️ Close",
	BtnRefresh:        "🔄 Refresh",
	BtnCancel:         "✖️ Cancel",
	BtnOpenSettings:   "⚙️ Settings",
	BtnModel:          "🤖 Model",
	BtnGoal:           "🎯 Goal",
	BtnSched:          "⏰ Schedule",
	BtnSkills:         "🧩 Skills",
	BtnToken:          "📊 Token",
	BtnMCP:            "🔌 MCP",
	BtnClear:          "🧹 Clear",
	BtnStop:           "⏹ Stop",
	BtnInit:           "🧭 Setup profile",
	BtnInitStop:       "⏹ Stop setup",
	MenuModel:         "🤖 <b>Model</b>",
	MenuGoal:          "🎯 <b>Goal</b>",
	MenuSched:         "⏰ <b>Schedule</b>",
	MenuSkills:        "🧩 <b>Skills</b>",
	MenuToken:         "📊 <b>Token</b>",
	MenuMCP:           "🔌 <b>MCP</b>",
	MenuClearConfirm:  "🧹 <b>Clear history & goal?</b>\nThis will remove conversation history and the active goal for this chat.",
	MenuClearYes:      "✅ Yes, clear",
	MenuClearDone:     "✅ <b>History and goal cleared.</b>",
	MenuStopResult:    "⏹ <b>Stop</b>",
	MenuNoModel:       "⚠️ not configured",
	MenuGoalNoneShort: "No active goal.",
	MenuGoalAsk:       "🎯 <b>Set goal</b>\nSend the goal objective as a message.\nType <code>/cancel</code> to cancel.",
	MenuGoalAskGroup:  "Use <code>/goal &lt;objective&gt;</code> in this group to set a goal.",
	MenuSchedEmpty:    "No scheduled jobs.",
	MenuSchedDeleted:  func(id string) string { return "✅ Job <code>" + htmlEscape(id) + "</code> deleted." },
	MenuSchedToggled: func(name string, enabled bool) string {
		state := "paused"
		if enabled {
			state = "enabled"
		}
		return "✅ <b>" + htmlEscape(name) + "</b>: " + state + "."
	},
	MenuSchedNotFound: "Job not found (it may have been removed).",
	MenuSchedConfirmDelete: func(name string) string {
		return "🗑 <b>Delete schedule?</b>\n" + htmlEscape(name)
	},
	MenuSchedDeleteYes: "✅ Yes, delete",
	MenuSchedToggleOn:  "▶️ Enable",
	MenuSchedToggleOff: "⏸ Pause",
	MenuSchedDeleteBtn: "🗑 Delete",
	MenuModelReset:     "Use default",
	MenuModelSet:       func(name string) string { return "✅ Model set to <code>" + htmlEscape(name) + "</code>" },
	MenuModelUnknown:   "Model not found. Refresh the list and try again.",
	MenuActionFailed:   func(err string) string { return "⚠️ Action failed: <code>" + htmlEscape(err) + "</code>" },
	MenuPrivateOnly:    "Open this in a private chat with the bot.",

	BtnUpdate:       "⬆️ Update",
	BtnUpdateNow:    "⬆️ Update now",
	BtnUpdateCheck:  "🔄 Check update",
	MenuUpdateTitle: "⬆️ <b>Update</b>",
	MenuUpdateCurrent: func(cur, latest, launcher string) string {
		return "Core: <code>" + htmlEscape(cur) + "</code>\nLatest: <code>" + htmlEscape(latest) + "</code>\nLauncher: <code>" + htmlEscape(launcher) + "</code>"
	},
	MenuUpdateAvailable: func(latest string) string { return "Update available: <code>" + htmlEscape(latest) + "</code>" },
	MenuUpdateNone:      "✅ Already up to date.",
	MenuUpdateChecking:  "Checking for updates...",
	MenuUpdateStaged: func(ver string) string {
		return "✅ Update <code>" + htmlEscape(ver) + "</code> downloaded. Restarting..."
	},
	MenuUpdateDisabled: "Update is disabled (dev/unmanaged build).",
	MenuUpdateFailed:   func(err string) string { return "❌ Update failed: <code>" + htmlEscape(err) + "</code>" },
	MenuUpdateLauncherOld: func(min string) string {
		return "Launcher too old. Minimum: <code>" + htmlEscape(min) + "</code>. Run: <code>npm i -g @rikipurpur/puru-ai</code>"
	},
	MenuNotModified:        "Already up to date.",
	MenuUseCommand:         func(cmd string) string { return "Use " + cmd + " to continue." },
	SettingsAddUserPrompt:  "Add Telegram user ID (number)",
	SettingsAddUserWarn:    "⚠️ Allowlist is empty: anyone who finds this bot can open settings. Add your ID.",
	SettingsTimezonePrompt: "IANA timezone (example: Asia/Jakarta)",
	SettingsBack:           "⬅️ Back",
	SettingsCloseBtn:       "✖️ Close",
	SettingsCancelBtn:      "✖️ Cancel",
	SettingsRefreshBtn:     "🔄 Refresh",
}

var indonesian = Messages{
	Lang:           ID,
	Unauthorized:   "⛔ <b>Akses ditolak.</b>\nAnda tidak terdaftar untuk menggunakan bot ini.",
	GroupAIHint:    "Gunakan <code>/ai &lt;pertanyaan&gt;</code> untuk bertanya di grup ini.",
	Busy:           "⏳ Saya masih memproses pesan sebelumnya. Mohon tunggu sebentar.",
	Queued:         "📝 Pesan diterima. Saya akan memasukkannya ke tugas yang sedang berjalan.",
	StopStopped:    "⏹️ <b>Dihentikan.</b>\nTugas yang sedang berjalan telah dibatalkan.",
	StopNone:       "Tidak ada tugas yang sedang berjalan.",
	HistoryCleared: "✅ <b>Riwayat dibersihkan.</b>",
	DownloadFailed: func(err string) string {
		return "⛔ <b>Gagal mengunduh file.</b>\n<code>" + htmlEscape(err) + "</code>"
	},
	ResponseTooLongNotice: "⚠️ Respons terlalu panjang dan dikirim sebagai file.",
	ResponseTooLongFile:   "Respons lengkap.",
	Thinking:              "⏳ Sedang bekerja…",
	Compacting:            "🗜️ Meringkas memori…",
	InitUserMessage:       "Atur profil saya.",
	MenuProfile:           "Profil",
	InitInProgress: func(filled, total int) string {
		return fmt.Sprintf("🧭 <b>Setup profil sedang berjalan.</b>\nProgres: <code>%d/%d</code> bagian terisi.\n\nBalas dengan jawaban Anda, atau tekan Hentikan setup untuk keluar.", filled, total)
	},
	InitComplete:        "✅ <b>Setup profil selesai.</b>\nUSER.md Anda sudah terisi.",
	InitAlreadyComplete: "✅ Profil Anda sudah lengkap. /init tidak diperlukan lagi.",
	InitStopped:         "⏹️ <b>Setup profil dihentikan.</b>\nAnda bisa jalankan /init lagi kapan saja.",
	MenuCommand:         "menu",
	HelpCommand:         "help",
	Help: strings.Join([]string{
		"<b>PURU-AI</b>",
		"Kirim pesan apa saja untuk mulai percakapan.",
		"",
		"<b>Perintah</b>",
		"<code>/menu</code> — Tampilkan menu ini",
		"<code>/init</code> — Atur profil Anda",
		"<code>/settings</code> — Atur bot (model, akses, bahasa)",
		"<code>/clear</code> — Bersihkan riwayat dan goal",
		"<code>/token</code> — Lihat penggunaan token",
		"<code>/compact</code> — Ringkas riwayat percakapan sekarang",
		"<code>/stop</code> — Hentikan tugas yang berjalan",
		"<code>/model</code> — Lihat atau ganti model AI",
		"<code>/goal</code> — Lihat, atur, jeda, lanjutkan, atau hapus goal",
		"<code>/sched</code> — Daftar jadwal",
		"<code>/mcp</code> — Kelola server MCP (list/add/remove/enable/disable)",
		"<code>/skills</code> — Daftar skill terpasang",
		"<code>/update</code> — Cek/pasang versi PURU terbaru",
		"",
		"<b>Grup</b>",
		"Gunakan <code>/ai &lt;pertanyaan&gt;</code> untuk bertanya.",
	}, "\n"),
	TokenTitle: "📊 <b>Penggunaan Token</b>",
	TokenUsage: func(used, limit, pct, left string) string {
		return "<b>Memori:</b> <code>" + used + " / " + limit + "</code> (" + pct + ")"
	},
	TokenWindow: func(window string, assumed bool) string {
		s := "<b>Jendela konteks:</b> <code>" + window + "</code>"
		if assumed {
			s += " <i>(asumsi)</i>"
		}
		return s
	},
	TokenPolicy: func(compactAt, compactAtPct, keep, keepPct string) string {
		return "<b>Ringkas:</b> pada <code>" + compactAt + "</code> (" + compactAtPct + "%), simpan <code>" + keep + "</code> (" + keepPct + "%)"
	},
	TokenRemaining:   func(left string) string { return "<b>Sisa sebelum ringkas:</b> <code>" + left + "</code>" },
	TokenAssumed:     "asumsi",
	TokenNoAutoLimit: "📊 <b>Penggunaan Token</b>\n<b>Ringkas otomatis:</b> <i>nonaktif untuk model ini (jendela konteks tidak diketahui)</i>\nGunakan <code>/compact</code> untuk ringkas manual, atau atur context_window di config.",
	CompactNone:      "Belum ada yang bisa diringkas — riwayat percakapan kosong.",
	CompactDone: func(tokens int) string {
		return "🗜️ <b>Diringkas.</b> Riwayat sekarang ~" + fmt.Sprintf("%d", tokens) + " token."
	},
	CompactFailed: "⛔ <b>Ringkas gagal.</b> Riwayat dipertahankan apa adanya; coba lagi sebentar.",

	GoalNone: "Belum ada goal. Gunakan <code>/goal &lt;teks&gt;</code> untuk mengatur.",
	GoalShow: func(objective, status, reason string, rounds, maxRounds int) string {
		b := strings.Builder{}
		b.WriteString("🎯 <b>Goal</b>\n")
		b.WriteString("<b>Status:</b> <code>" + htmlEscape(status) + "</code>\n")
		b.WriteString("<b>Putaran:</b> <code>" + fmt.Sprintf("%d/%d", rounds, maxRounds) + "</code>\n")
		if strings.TrimSpace(reason) != "" {
			b.WriteString("<b>Alasan terakhir:</b> " + htmlEscape(reason) + "\n")
		}
		b.WriteString("\n<b>Objective</b>\n" + htmlEscape(objective))
		return b.String()
	},
	GoalSet:      "🎯 <b>Goal diatur.</b> Mulai sekarang.",
	GoalCleared:  "✅ <b>Goal dihapus.</b>",
	GoalPaused:   "⏸️ <b>Goal dijeda.</b>",
	GoalResumed:  "▶️ <b>Goal dilanjutkan.</b>",
	GoalComplete: "✅ <b>Goal tercapai.</b>",
	GoalLimit: func(maxRounds int) string {
		return "⏸️ <b>Goal dijeda.</b>\nMencapai batas " + fmt.Sprintf("%d", maxRounds) + " putaran."
	},
	GoalStalled: func(reason string) string {
		return "⏸️ <b>Goal dijeda.</b>\nTidak ada kemajuan: " + htmlEscape(reason)
	},
	GoalBlocked:      func(reason string) string { return "⚠️ <b>Goal terblokir.</b>\n" + htmlEscape(reason) },
	GoalPausedByUser: "Dijeda oleh pengguna.",
	GoalNoActive:     "Tidak ada goal aktif untuk dijeda.",
	GoalNoPaused:     "Tidak ada goal yang dijeda untuk dilanjutkan.",
	GoalNoGoal:       "Belum ada goal.",
	GoalUsage:        "Penggunaan: <code>/goal &lt;objective&gt;</code> | <code>pause</code> | <code>resume</code> | <code>clear</code>",
	GoalSaveFailed: func(err string) string {
		return "⛔ <b>Gagal menyimpan goal.</b>\n<code>" + htmlEscape(err) + "</code>"
	},
	GoalDisabled:        "Otomasi goal dinonaktifkan di config (<code>goal.enabled=false</code>).",
	GoalPausedByRestart: "Dijeda setelah restart (iterasi sebelumnya terhenti). Gunakan /goal resume untuk melanjutkan.",
	GoalObjectiveTooLong: func(limit int) string {
		return "⛔ <b>Objective goal terlalu panjang.</b>\nBatas " + fmt.Sprintf("%d", limit) + " karakter."
	},

	ModelNotConfigured: "Registri model belum dikonfigurasi.",
	ModelNotReady:      "⚠️ <b>Model AI belum disiapkan.</b>\nBuka <code>/settings</code> untuk mengisi provider, API key, dan model default.",
	SettingsTitle:      "⚙️ <b>Settings</b>",
	SettingsNotPrivate: "Buka <code>/settings</code> di chat private dengan bot (bukan di grup).",
	SettingsSaved:      "✅ Tersimpan.",
	SettingsCancelled:  "Dibatalkan.",
	SettingsInvalid:    func(err string) string { return "⛔ Nilai tidak valid: <code>" + htmlEscape(err) + "</code>" },
	SettingsAsk: func(field, current string) string {
		cur := strings.TrimSpace(current)
		if cur == "" {
			cur = "(kosong)"
		}
		return "✏️ <b>" + htmlEscape(field) + "</b>\nSekarang: <code>" + htmlEscape(cur) + "</code>\n\nKirim nilai baru sebagai pesan.\nKetik <code>/cancel</code> untuk batal."
	},
	SettingsClosed:  "Settings ditutup.",
	SettingsUnknown: "Aksi settings tidak dikenal.",
	UnknownCommand: func(cmd string) string {
		return "❓ <b>Command tidak dikenal:</b> <code>" + htmlEscape(cmd) + "</code>\nKetik <code>/menu</code> untuk melihat daftar command."
	},
	ModelListTitle:  "<b>Model</b>",
	ModelListHint:   "Gunakan <code>/model &lt;nama&gt;</code> untuk mengganti. Gunakan <code>/model default</code> untuk reset.",
	ModelReset:      func(name string) string { return "✅ Model direset ke default: <code>" + htmlEscape(name) + "</code>" },
	ModelUnknown:    func(name string) string { return "Model tidak dikenal: <code>" + htmlEscape(name) + "</code>" },
	ModelSet:        func(name string) string { return "✅ Model diatur ke <code>" + htmlEscape(name) + "</code>" },
	ModelSaveFailed: func(err string) string { return "⛔ Gagal menyimpan model: <code>" + htmlEscape(err) + "</code>" },

	SchedUnavailable: func(err string) string { return "Jadwal tidak tersedia: <code>" + htmlEscape(err) + "</code>" },
	SchedRemoved:     func(id string) string { return "✅ Job <code>" + htmlEscape(id) + "</code> dihapus." },
	SchedRemoveFail:  func(err string) string { return "Tidak dapat menghapus job: <code>" + htmlEscape(err) + "</code>" },
	SchedListFail:    func(err string) string { return "Tidak dapat menampilkan jadwal: <code>" + htmlEscape(err) + "</code>" },
	SchedNone:        "Belum ada jadwal.\nMinta saya menjadwalkan sesuatu, misalnya <i>\"setiap hari jam 06:00 cek harga saham\"</i>.",
	SchedListTitle:   "⏰ <b>Jadwal</b>",

	SkillsUnavailable: func(err string) string { return "Skill tidak tersedia: <code>" + htmlEscape(err) + "</code>" },
	SkillsNone:        "Belum ada skill terpasang. Minta saya mencari, misalnya <i>\"cari skill untuk PDF\"</i>.",
	SkillsTitle: func(installed int) string {
		return fmt.Sprintf("🧩 <b>Skill</b> (%d terpasang)", installed)
	},

	ScheduleEmptyOutput: "Tugas terjadwal selesai tanpa output.",
	ScheduleFileCaption: "Output tugas terjadwal.",

	MenuTitle:         "🏠 <b>Menu PURU</b>",
	MenuHomeHint:      "Pilih aksi di bawah.",
	MenuClosed:        "Menu ditutup.",
	BtnBack:           "⬅️ Kembali",
	BtnHome:           "🏠 Menu",
	BtnClose:          "✖️ Tutup",
	BtnRefresh:        "🔄 Refresh",
	BtnCancel:         "✖️ Batal",
	BtnOpenSettings:   "⚙️ Settings",
	BtnModel:          "🤖 Model",
	BtnGoal:           "🎯 Goal",
	BtnSched:          "⏰ Jadwal",
	BtnSkills:         "🧩 Skill",
	BtnToken:          "📊 Token",
	BtnMCP:            "🔌 MCP",
	BtnClear:          "🧹 Clear",
	BtnStop:           "⏹ Stop",
	BtnInit:           "🧭 Atur profil",
	BtnInitStop:       "⏹ Hentikan setup",
	MenuModel:         "🤖 <b>Model</b>",
	MenuGoal:          "🎯 <b>Goal</b>",
	MenuSched:         "⏰ <b>Jadwal</b>",
	MenuSkills:        "🧩 <b>Skill</b>",
	MenuToken:         "📊 <b>Token</b>",
	MenuMCP:           "🔌 <b>MCP</b>",
	MenuClearConfirm:  "🧹 <b>Hapus riwayat & goal?</b>\nIni akan menghapus riwayat percakapan dan goal aktif untuk chat ini.",
	MenuClearYes:      "✅ Ya, hapus",
	MenuClearDone:     "✅ <b>Riwayat dan goal dibersihkan.</b>",
	MenuStopResult:    "⏹ <b>Stop</b>",
	MenuNoModel:       "⚠️ belum diset",
	MenuGoalNoneShort: "Belum ada goal aktif.",
	MenuGoalAsk:       "🎯 <b>Atur goal</b>\nKirim objective goal sebagai pesan.\nKetik <code>/cancel</code> untuk batal.",
	MenuGoalAskGroup:  "Gunakan <code>/goal &lt;objective&gt;</code> di grup ini untuk mengatur goal.",
	MenuSchedEmpty:    "Belum ada jadwal.",
	MenuSchedDeleted:  func(id string) string { return "✅ Job <code>" + htmlEscape(id) + "</code> dihapus." },
	MenuSchedToggled: func(name string, enabled bool) string {
		state := "dijeda"
		if enabled {
			state = "aktif"
		}
		return "✅ <b>" + htmlEscape(name) + "</b>: " + state + "."
	},
	MenuSchedNotFound: "Job tidak ditemukan (mungkin sudah dihapus).",
	MenuSchedConfirmDelete: func(name string) string {
		return "🗑 <b>Hapus jadwal?</b>\n" + htmlEscape(name)
	},
	MenuSchedDeleteYes: "✅ Ya, hapus",
	MenuSchedToggleOn:  "▶️ Aktifkan",
	MenuSchedToggleOff: "⏸ Jeda",
	MenuSchedDeleteBtn: "🗑 Hapus",
	MenuModelReset:     "Pakai default",
	MenuModelSet:       func(name string) string { return "✅ Model diatur ke <code>" + htmlEscape(name) + "</code>" },
	MenuModelUnknown:   "Model tidak ditemukan. Refresh daftar lalu coba lagi.",
	MenuActionFailed:   func(err string) string { return "⚠️ Aksi gagal: <code>" + htmlEscape(err) + "</code>" },
	MenuPrivateOnly:    "Buka ini di chat private dengan bot.",

	BtnUpdate:       "⬆️ Update",
	BtnUpdateNow:    "⬆️ Update sekarang",
	BtnUpdateCheck:  "🔄 Cek update",
	MenuUpdateTitle: "⬆️ <b>Update</b>",
	MenuUpdateCurrent: func(cur, latest, launcher string) string {
		return "Core: <code>" + htmlEscape(cur) + "</code>\nTerbaru: <code>" + htmlEscape(latest) + "</code>\nLauncher: <code>" + htmlEscape(launcher) + "</code>"
	},
	MenuUpdateAvailable: func(latest string) string { return "Update tersedia: <code>" + htmlEscape(latest) + "</code>" },
	MenuUpdateNone:      "✅ Sudah versi terbaru.",
	MenuUpdateChecking:  "Mengecek update...",
	MenuUpdateStaged: func(ver string) string {
		return "✅ Update <code>" + htmlEscape(ver) + "</code> diunduh. Restarting..."
	},
	MenuUpdateDisabled: "Update nonaktif (build dev/unmanaged).",
	MenuUpdateFailed:   func(err string) string { return "❌ Update gagal: <code>" + htmlEscape(err) + "</code>" },
	MenuUpdateLauncherOld: func(min string) string {
		return "Launcher terlalu lama. Minimum: <code>" + htmlEscape(min) + "</code>. Jalankan: <code>npm i -g @rikipurpur/puru-ai</code>"
	},
	MenuNotModified:        "Sudah terbaru.",
	MenuUseCommand:         func(cmd string) string { return "Gunakan " + cmd + " untuk lanjut." },
	SettingsAddUserPrompt:  "Tambah ID user Telegram (angka)",
	SettingsAddUserWarn:    "⚠️ Allowlist kosong: siapa pun yang menemukan bot ini bisa membuka settings. Tambahkan ID Anda.",
	SettingsTimezonePrompt: "Timezone IANA (contoh: Asia/Jakarta)",
	SettingsBack:           "⬅️ Kembali",
	SettingsCloseBtn:       "✖️ Tutup",
	SettingsCancelBtn:      "✖️ Batal",
	SettingsRefreshBtn:     "🔄 Refresh",
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
