// Package sqlstore provides the shared SQLite backbone for PURU's runtime
// state (session history, goal/profile/model state, MCP config, schedules).
//
// Safety: rollback-journal DELETE mode + synchronous=FULL + busy_timeout,
// single-writer connection pool, and transactional upserts replace the
// previous tmp-file+rename writes. DELETE (not WAL) is deliberate: with a
// single writer connection there are no concurrent readers to serve, and
// avoiding persistent -wal/-shm sidecars keeps TempDir cleanup race-free
// when a store is opened inside a test temp dir. Legacy JSON/TXT stores
// are migrated automatically on first use (files renamed to *.migrated,
// never deleted silently).
//
// Open is cached by absolute path: stores are recreated frequently (and
// tests point HOME at a fresh temp dir), so the same *sql.DB handle is
// reused per database file for the life of the process.
package sqlstore

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

var (
	cacheMu sync.Mutex
	cache   = map[string]*sql.DB{}
)

const schema = `
CREATE TABLE IF NOT EXISTS kv (
  ns TEXT NOT NULL,
  key TEXT NOT NULL,
  value TEXT NOT NULL,
  updated_at INTEGER NOT NULL,
  PRIMARY KEY (ns, key)
);
CREATE TABLE IF NOT EXISTS migrations (
  name TEXT PRIMARY KEY,
  applied_at INTEGER NOT NULL
);`

// Open returns the cached SQLite handle for path, creating the schema on
// first use.
func Open(path string) (*sql.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = filepath.Clean(path)
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if db, ok := cache[abs]; ok {
		return db, nil
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return nil, fmt.Errorf("create sqlite dir: %w", err)
	}
	dsnPath := strings.ReplaceAll(abs, "\\", "/") // Windows-safe DSN path
	dsn := "file:" + dsnPath + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(DELETE)&_pragma=synchronous(FULL)&_pragma=foreign_keys(ON)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", abs, err)
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init sqlite %s: %w", abs, err)
	}
	cache[abs] = db
	return db, nil
}

// KVGet reads one namespaced value. ok=false means no row exists.
func KVGet(db *sql.DB, ns, key string) (string, bool, error) {
	var v string
	err := db.QueryRow(`SELECT value FROM kv WHERE ns = ? AND key = ?`, ns, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// KVSet upserts one namespaced value.
func KVSet(db *sql.DB, ns, key, value string) error {
	_, err := db.Exec(`INSERT INTO kv(ns, key, value, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(ns, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		ns, key, value, time.Now().UnixMilli())
	return err
}

// KVSetMany upserts several values in one transaction (e.g. current+backup).
func KVSetMany(db *sql.DB, entries map[[2]string]string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UnixMilli()
	stmt, err := tx.Prepare(`INSERT INTO kv(ns, key, value, updated_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(ns, key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for k, v := range entries {
		if _, err := stmt.Exec(k[0], k[1], v, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// KVDelete removes one namespaced value.
func KVDelete(db *sql.DB, ns, key string) error {
	_, err := db.Exec(`DELETE FROM kv WHERE ns = ? AND key = ?`, ns, key)
	return err
}

// KVKeys lists all keys in a namespace.
func KVKeys(db *sql.DB, ns string) ([]string, error) {
	rows, err := db.Query(`SELECT key FROM kv WHERE ns = ? ORDER BY key`, ns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// HasMigration reports whether a named one-shot migration already ran.
func HasMigration(db *sql.DB, name string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM migrations WHERE name = ?`, name).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// MarkMigration records a one-shot migration as applied.
func MarkMigration(db *sql.DB, name string) error {
	_, err := db.Exec(`INSERT OR IGNORE INTO migrations(name, applied_at) VALUES (?, ?)`, name, time.Now().UnixMilli())
	return err
}

// RenameMigrated renames a legacy file aside after successful import.
// Best-effort: the imported DB row is authoritative, and a leftover legacy
// file is skipped on later runs because its row already exists.
func RenameMigrated(path string) {
	_ = os.Rename(path, path+".migrated")
}
