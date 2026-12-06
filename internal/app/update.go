package app

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/telegram"
	"github.com/purujawa06-bot/PURU-AI/internal/update"
)

const (
	navUpdate      = "nav:update"
	navUpdateCheck = "nav:update:check"
	navUpdateNow   = "nav:update:now"
)

func (a *App) updateEnabled() bool {
	cfg := a.getCfg()
	if cfg == nil {
		return false
	}
	u := cfg.EffectiveUpdateConfig()
	if !u.UpdateEnabled() {
		return false
	}
	core, _, _, _, _ := a.versionInfo()
	return !update.ShouldDisableUpdate(core)
}

func (a *App) updateRepo() string {
	cfg := a.getCfg()
	if cfg == nil {
		return update.DefaultRepo
	}
	return cfg.EffectiveUpdateConfig().Repo
}

func (a *App) updateAvailable() (bool, string) {
	core, _, latest, _, _ := a.versionInfo()
	if latest == "" {
		// try cache file
		st, err := update.LoadCheck(update.BinDir())
		if err == nil && st != nil {
			latest = st.Latest
			a.setLatestUpdate(st.Latest, st.MinLauncher)
		}
	}
	if !update.IsNewer(latest, core) {
		return false, ""
	}
	return true, latest
}

func (a *App) refreshUpdateCheck(ctx context.Context) (*update.CheckState, *update.Manifest, error) {
	client := update.NewClient(a.updateRepo(), &http.Client{Timeout: 20 * time.Second})
	st, m, err := update.CheckLatest(ctx, client, update.BinDir())
	if err == nil && st != nil {
		a.setLatestUpdate(st.Latest, st.MinLauncher)
	}
	return st, m, err
}

func (a *App) renderUpdateScreen() (string, *telegram.InlineKeyboard) {
	m := a.msg()
	core, launcher, latest, minLauncher, checkedAt := a.versionInfo()
	if core == "" {
		core = "dev"
	}
	if launcher == "" {
		launcher = "unknown"
	}
	if latest == "" {
		if st, err := update.LoadCheck(update.BinDir()); err == nil && st != nil {
			latest = st.Latest
			minLauncher = st.MinLauncher
			checkedAt = st.CheckedAt
			a.setLatestUpdate(latest, minLauncher)
		}
	}
	if latest == "" {
		latest = "-"
	}

	var b strings.Builder
	b.WriteString(m.MenuUpdateTitle + "\n")
	b.WriteString("────────────────\n")
	b.WriteString(m.MenuUpdateCurrent(core, latest, launcher))
	if !checkedAt.IsZero() {
		b.WriteString("\nChecked: <code>" + htmlEscape(checkedAt.Format(time.RFC3339)) + "</code>")
	}
	b.WriteString("\n")

	rows := [][]telegram.Button{{{Text: m.BtnUpdateCheck, Data: navUpdateCheck}}}
	if !a.updateEnabled() {
		b.WriteString("\n" + m.MenuUpdateDisabled)
	} else if minLauncher != "" && launcher != "" && launcher != "unknown" && update.IsNewer(minLauncher, launcher) {
		b.WriteString("\n" + m.MenuUpdateLauncherOld(minLauncher))
	} else if update.IsNewer(latest, core) {
		b.WriteString("\n" + m.MenuUpdateAvailable(latest))
		rows = append(rows, []telegram.Button{{Text: m.BtnUpdateNow, Data: navUpdateNow}})
	} else {
		b.WriteString("\n" + m.MenuUpdateNone)
	}
	rows = append(rows, a.navBackHomeRow())
	return b.String(), &telegram.InlineKeyboard{Rows: rows}
}

func (a *App) handleUpdateNow(ctx context.Context, cb *telegram.CallbackQuery) (string, *telegram.InlineKeyboard, string) {
	m := a.msg()
	if !a.updateEnabled() {
		return m.MenuUpdateTitle + "\n\n" + m.MenuUpdateDisabled, &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}, ""
	}
	core, launcher, _, minLauncher, _ := a.versionInfo()
	// refresh
	st, manifest, err := a.refreshUpdateCheck(ctx)
	if err != nil {
		return m.MenuUpdateTitle + "\n\n" + m.MenuUpdateFailed(err.Error()), &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnUpdateCheck, Data: navUpdateCheck}}, a.navBackHomeRow()}}, ""
	}
	if minLauncher == "" {
		minLauncher = st.MinLauncher
	}
	if minLauncher != "" && launcher != "" && launcher != "unknown" && update.IsNewer(minLauncher, launcher) {
		return m.MenuUpdateTitle + "\n\n" + m.MenuUpdateLauncherOld(minLauncher), &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}, ""
	}
	if !update.IsNewer(st.Latest, core) {
		a.setLatestUpdate(st.Latest, st.MinLauncher)
		return m.MenuUpdateTitle + "\n\n" + m.MenuUpdateNone, &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}, ""
	}
	client := update.NewClient(a.updateRepo(), &http.Client{Timeout: 10 * time.Minute})
	if _, err := update.StageCoreDownload(ctx, client, update.BinDir(), manifest, cb.Chat.ID); err != nil {
		return m.MenuUpdateTitle + "\n\n" + m.MenuUpdateFailed(err.Error()), &telegram.InlineKeyboard{Rows: [][]telegram.Button{{{Text: m.BtnUpdateCheck, Data: navUpdateCheck}}, a.navBackHomeRow()}}, ""
	}
	// save notify so new core can report back
	_ = update.SaveNotify(update.BinDir(), &update.NotifyState{ChatID: cb.Chat.ID, Version: st.Latest})
	log.Printf("update: staged %s, restarting", st.Latest)
	text := m.MenuUpdateTitle + "\n\n" + m.MenuUpdateStaged(st.Latest)
	kb := &telegram.InlineKeyboard{Rows: [][]telegram.Button{a.navBackHomeRow()}}
	return text, kb, "restart"
}

// maybeNotifyUpdate sends a post-update notification once.
func (a *App) NotifyUpdateIfAny(ctx context.Context) {
	n, err := update.LoadNotify(update.BinDir())
	if err != nil || n == nil || n.ChatID == 0 {
		return
	}
	_ = update.ClearNotify(update.BinDir())
	core, _, _, _, _ := a.versionInfo()
	msg := "✅ PURU updated to <code>" + htmlEscape(core) + "</code>."
	if n.Version != "" && core == "" {
		msg = "✅ PURU updated to <code>" + htmlEscape(n.Version) + "</code>."
	}
	_, _ = a.tg.SendMessage(ctx, n.ChatID, msg, map[string]any{"parse_mode": "HTML"})
}

// isUpdateAllowed returns true for private chats from allowed users.
func (a *App) isUpdateAllowed(chatType string, userID int64) bool {
	if isGroupChat(chatType) {
		return false
	}
	cfg := a.getCfg()
	if cfg == nil {
		return false
	}
	return cfg.IsUserAllowed(userID)
}
