package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

func modelPath(chatID int64) string {
	return filepath.Join(config.DefaultDir(), "model", strconv.FormatInt(chatID, 10)+".txt")
}

func saveModelName(chatID int64, name string) error {
	path := modelPath(chatID)
	name = strings.TrimSpace(name)
	if name == "" {
		return clearModelName(chatID)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(name), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func loadModelName(chatID int64) string {
	b, err := os.ReadFile(modelPath(chatID))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func clearModelName(chatID int64) error {
	if err := os.Remove(modelPath(chatID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
