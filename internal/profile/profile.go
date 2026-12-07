// Package profile stores per-user /init session state.
package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

type State struct {
	Active    bool  `json:"active"`
	UpdatedAt int64 `json:"updated_at"`
}

func dir() string { return filepath.Join(config.DefaultDir(), "profile") }

func path(userID int64) string {
	return filepath.Join(dir(), strconv.FormatInt(userID, 10)+".json")
}

func Load(userID int64) *State {
	b, err := os.ReadFile(path(userID))
	if err != nil {
		return nil
	}
	var st State
	if err := json.Unmarshal(b, &st); err != nil {
		return nil
	}
	return &st
}

func Save(userID int64, st *State) error {
	if st == nil {
		return Clear(userID)
	}
	if err := os.MkdirAll(dir(), 0o755); err != nil {
		return err
	}
	st.UpdatedAt = time.Now().UnixMilli()
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := path(userID) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path(userID))
}

func Clear(userID int64) error {
	err := os.Remove(path(userID))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func Active(userID int64) bool {
	st := Load(userID)
	return st != nil && st.Active
}
