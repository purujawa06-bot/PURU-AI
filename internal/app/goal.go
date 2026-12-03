package app

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

const maxGoalChars = 4000

func goalPath(chatID int64) string {
	return filepath.Join(config.DefaultDir(), "goal", strconv.FormatInt(chatID, 10)+".txt")
}

func saveGoal(chatID int64, goal string) error {
	path := goalPath(chatID)
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return clearGoal(chatID)
	}
	if r := []rune(goal); len(r) > maxGoalChars {
		goal = string(r[:maxGoalChars])
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(goal), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadGoal(chatID int64) string {
	b, err := os.ReadFile(goalPath(chatID))
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(b))
	if r := []rune(s); len(r) > maxGoalChars {
		s = string(r[:maxGoalChars])
	}
	return s
}

func clearGoal(chatID int64) error {
	if err := os.Remove(goalPath(chatID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func ensureGoalKept(kept []*messages.Message, goal string) []*messages.Message {
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return kept
	}
	for _, m := range kept {
		if m != nil && m.Role == "user" && strings.Contains(m.Text(), "PINNED USER GOAL") && strings.Contains(m.Text(), goal) {
			return kept
		}
	}
	gm := &messages.Message{Role: "user"}
	messages.SetContentString(gm, "PINNED USER GOAL (verbatim, do not narrow):\n"+goal)
	return append([]*messages.Message{gm}, kept...)
}

var socialGoalExact = map[string]struct{}{
	"apa kabar": {}, "apa kabar?": {}, "gimana kabar": {}, "gmn kabar": {},
	"halo": {}, "hai": {}, "hi": {}, "hello": {}, "hey": {}, "yo": {},
	"p": {}, "ping": {}, "tes": {}, "test": {},
	"makasih": {}, "terima kasih": {}, "thanks": {}, "thank you": {}, "thx": {}, "tq": {},
	"ok": {}, "oke": {}, "okay": {}, "okey": {}, "sip": {}, "siap": {}, "baik": {}, "noted": {},
	"lanjut": {}, "lanjutkan": {}, "continue": {}, "go on": {}, "gas": {}, "oke lanjut": {},
	"ya": {}, "iya": {}, "yup": {}, "yoi": {}, "betul": {}, "benar": {},
	"tidak": {}, "nggak": {}, "gak": {}, "no": {}, "nope": {},
	"wkwk": {}, "haha": {}, "hehe": {}, "lol": {}, "wkwkwk": {},
	"mantap": {}, "nice": {}, "good": {}, "great": {}, "keren": {},
	"assalamualaikum": {}, "salam": {},
}

var taskCueRe = regexp.MustCompile(`(?i)\b(buat|bikin|tolong|coba|cek|periksa|perbaiki|fix|debug|kirim|kirimkan|upload|unduh|download|simpan|save|cari|carikan|temukan|find|search|jelaskan|explain|analisa|analisis|analyze|update|ubah|ganti|hapus|delete|remove|refactor|build|deploy|test|install|tulis|tuliskan|susun|ringkas|summarize|review|bandingkan|compare|migrasi|migrate|implement|tambahkan|add|buatkan)\b`)
var pathOrURLRe = regexp.MustCompile(`(?i)(https?://|[a-z]:[\/]|/[^\s]+|[\w./-]+\.(go|js|ts|tsx|py|md|json|yaml|yml|toml|txt|sh|bat|ps1|java|kt|rs|c|cpp|h|sql|html|css|csv))`)

// isTaskGoal reports whether msg should replace the pinned goal. Short
// social/ack messages keep the existing goal so small talk doesn't drift a
// long-running task.
func isTaskGoal(msg string) bool {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return false
	}
	norm := strings.ToLower(strings.Join(strings.Fields(msg), " "))
	norm = strings.Trim(norm, "!.?,;:()[]{}\"'`")
	if _, ok := socialGoalExact[norm]; ok {
		return false
	}
	if utf8.RuneCountInString(msg) >= 15 {
		return true
	}
	if taskCueRe.MatchString(msg) {
		return true
	}
	if pathOrURLRe.MatchString(msg) {
		return true
	}
	// Very short unknown messages are treated as social/ack.
	return utf8.RuneCountInString(norm) > 8
}

// updateGoalIfTask stores msg as the pinned goal when it looks like a task,
// or when no goal exists yet (first message seeds the goal).
func updateGoalIfTask(chatID int64, msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	if loadGoal(chatID) == "" || isTaskGoal(msg) {
		_ = saveGoal(chatID, msg)
	}
}
