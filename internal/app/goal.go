package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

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
