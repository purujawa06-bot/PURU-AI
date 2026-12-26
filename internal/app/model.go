package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/sqlstore"
)

const nsModel = "model"

func modelDir() string { return filepath.Join(config.DefaultDir(), "model") }

func modelPath(chatID int64) string {
	return filepath.Join(modelDir(), strconv.FormatInt(chatID, 10)+".txt")
}

func modelDBPath() string { return filepath.Join(modelDir(), "puru.db") }

var modelInited sync.Map

func modelDB() (*sql.DB, error) {
	db, err := sqlstore.Open(modelDBPath())
	if err != nil {
		return nil, err
	}
	if _, done := modelInited.Load(modelDBPath()); !done {
		migrateModelLegacy(db)
		modelInited.Store(modelDBPath(), true)
	}
	return db, nil
}

// migrateModelLegacy imports legacy <chatID>.txt model selections into
// SQLite once per database path; imported files are renamed to *.migrated.
func migrateModelLegacy(db *sql.DB) {
	entries, err := os.ReadDir(modelDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		idStr := strings.TrimSuffix(e.Name(), ".txt")
		if _, err := strconv.ParseInt(idStr, 10, 64); err != nil {
			continue
		}
		path := filepath.Join(modelDir(), e.Name())
		if _, ok, err := sqlstore.KVGet(db, nsModel, idStr); err == nil && ok {
			sqlstore.RenameMigrated(path)
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(raw))
		if name == "" {
			sqlstore.RenameMigrated(path)
			continue
		}
		if err := sqlstore.KVSet(db, nsModel, idStr, name); err == nil {
			sqlstore.RenameMigrated(path)
		}
	}
}

func saveModelName(chatID int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return clearModelName(chatID)
	}
	if db, err := modelDB(); err == nil {
		return sqlstore.KVSet(db, nsModel, strconv.FormatInt(chatID, 10), name)
	}
	path := modelPath(chatID)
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
	if db, err := modelDB(); err == nil {
		if v, ok, kerr := sqlstore.KVGet(db, nsModel, strconv.FormatInt(chatID, 10)); kerr == nil && ok {
			return strings.TrimSpace(v)
		}
	}
	b, err := os.ReadFile(modelPath(chatID))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func clearModelName(chatID int64) error {
	if db, err := modelDB(); err == nil {
		if err := sqlstore.KVDelete(db, nsModel, strconv.FormatInt(chatID, 10)); err != nil {
			return err
		}
	}
	if err := os.Remove(modelPath(chatID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
