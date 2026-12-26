// Package profile stores per-user /init session state.
package profile

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/sqlstore"
)

type State struct {
	Active    bool  `json:"active"`
	UpdatedAt int64 `json:"updated_at"`
}

const nsProfile = "profile"

func dir() string { return filepath.Join(config.DefaultDir(), "profile") }

func dbPath() string { return filepath.Join(dir(), "puru.db") }

var profileInited sync.Map

func profileDB() (*sql.DB, error) {
	db, err := sqlstore.Open(dbPath())
	if err != nil {
		return nil, err
	}
	if _, done := profileInited.Load(dbPath()); !done {
		migrateProfileLegacy(db)
		profileInited.Store(dbPath(), true)
	}
	return db, nil
}

// migrateProfileLegacy imports legacy <userID>.json files into SQLite once
// per database path; imported files are renamed to *.migrated.
func migrateProfileLegacy(db *sql.DB) {
	entries, err := os.ReadDir(dir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		idStr := strings.TrimSuffix(e.Name(), ".json")
		if _, err := strconv.ParseInt(idStr, 10, 64); err != nil {
			continue
		}
		path := filepath.Join(dir(), e.Name())
		if _, ok, err := sqlstore.KVGet(db, nsProfile, idStr); err == nil && ok {
			sqlstore.RenameMigrated(path)
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) == 0 {
			continue
		}
		var st State
		if json.Unmarshal(raw, &st) != nil {
			continue
		}
		if err := sqlstore.KVSet(db, nsProfile, idStr, string(raw)); err == nil {
			sqlstore.RenameMigrated(path)
		}
	}
}

func path(userID int64) string {
	return filepath.Join(dir(), strconv.FormatInt(userID, 10)+".json")
}

func Load(userID int64) *State {
	if db, err := profileDB(); err == nil {
		if raw, ok, kerr := sqlstore.KVGet(db, nsProfile, strconv.FormatInt(userID, 10)); kerr == nil && ok {
			var st State
			if err := json.Unmarshal([]byte(raw), &st); err != nil {
				return nil
			}
			return &st
		}
	}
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
	if db, derr := profileDB(); derr == nil {
		return sqlstore.KVSet(db, nsProfile, strconv.FormatInt(userID, 10), string(b))
	}
	tmp := path(userID) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path(userID))
}

func Clear(userID int64) error {
	if db, err := profileDB(); err == nil {
		if err := sqlstore.KVDelete(db, nsProfile, strconv.FormatInt(userID, 10)); err != nil {
			return err
		}
	}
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
