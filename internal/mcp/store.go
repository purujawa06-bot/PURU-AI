package mcp

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/sqlstore"
)

// Store manages MCP config in SQLite (<configDir>/puru.db, kv ns='mcp',
// keys 'file' = current config blob, 'backup' = last known good blob).
// Legacy mcp.json files are migrated automatically on first use and renamed
// to mcp.json.migrated; the old .bak recovery flow is preserved (a corrupt
// legacy file is recovered from mcp.json.bak, and a .corrupt-<ts> copy of
// the broken file is kept). If SQLite cannot be opened, Load/Save fall back
// to the legacy mcp.json file.
type Store struct {
	Path string

	mu      sync.Mutex
	db      *sql.DB // nil when SQLite unavailable (legacy file fallback)
	inited  bool
	initErr error
}

const (
	nsMCP      = "mcp"
	mcpFileKey = "file"
	mcpBakKey  = "backup"
)

func DefaultPath(configDir string) string {
	if v := strings.TrimSpace(os.Getenv("PURU_MCP_CONFIG")); v != "" {
		return expandHome(v)
	}
	return filepath.Join(configDir, "mcp.json")
}

func NewStore(configDir string) *Store {
	return &Store{Path: DefaultPath(configDir)}
}

// DBPath reports the SQLite backing file (next to the legacy mcp.json path).
func (s *Store) DBPath() string {
	if s == nil {
		return ""
	}
	return filepath.Join(filepath.Dir(s.Path), "puru.db")
}

// ensureInitLocked opens SQLite (once) and migrates any legacy mcp.json.
func (s *Store) ensureInitLocked() error {
	if s.inited {
		return s.initErr
	}
	s.inited = true
	db, err := sqlstore.Open(s.DBPath())
	if err != nil {
		s.initErr = err
		return err
	}
	s.db = db
	if _, ok, err := sqlstore.KVGet(db, nsMCP, mcpFileKey); err != nil {
		s.initErr = err
		return err
	} else if ok {
		return nil
	}
	// No SQLite row yet: migrate the legacy file if present.
	if err := s.importLegacyLocked(); err != nil {
		s.initErr = err
		return err
	}
	return nil
}

// importLegacyLocked migrates mcp.json (recovering from mcp.json.bak when
// corrupt) into SQLite. Called with s.mu held and s.db set.
func (s *Store) importLegacyLocked() error {
	b, err := os.ReadFile(s.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // no config yet: defaults until first Save
		}
		return fmt.Errorf("read mcp config: %w", err)
	}
	if strings.TrimSpace(string(b)) == "" {
		var f File
		f.normalize()
		return s.importBlobLocked(marshalFile(f))
	}
	var f File
	if err := json.Unmarshal(b, &f); err == nil {
		return s.importBlobLocked(marshalFile(f))
	} else {
		// Corrupt main file: try the .bak backup, preserving a copy of
		// the broken file (mirrors the previous file-based recovery).
		backup, rerr := os.ReadFile(s.Path + ".bak")
		if rerr != nil {
			return fmt.Errorf("parse mcp config %s: %w (fix the JSON or restore %s.bak with /mcp repair)", s.Path, err, s.Path)
		}
		var rec File
		if uerr := json.Unmarshal(backup, &rec); uerr != nil {
			return fmt.Errorf("parse mcp config %s: %w (fix the JSON or restore %s.bak with /mcp repair)", s.Path, err, s.Path)
		}
		corrupt := s.Path + ".corrupt-" + time.Now().UTC().Format("20060102-150405")
		_ = os.WriteFile(corrupt, b, 0o600)
		log.Printf("[mcp] recovered %s from backup after parse error: %v (broken copy: %s)", s.Path, err, corrupt)
		return s.importBlobLocked(marshalFile(rec))
	}
}

func (s *Store) importBlobLocked(blob string) error {
	if err := sqlstore.KVSet(s.db, nsMCP, mcpFileKey, blob); err != nil {
		return err
	}
	sqlstore.RenameMigrated(s.Path)
	_ = os.Rename(s.Path+".bak", s.Path+".bak.migrated")
	return nil
}

func marshalFile(f File) string {
	f.normalize()
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(append(b, '\n'))
}

func (s *Store) Load() (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var f File
	if err := s.ensureInitLocked(); err != nil {
		if s.db == nil {
			return s.loadLegacyFile()
		}
		return f, err
	}
	if s.db != nil {
		raw, ok, err := sqlstore.KVGet(s.db, nsMCP, mcpFileKey)
		if err != nil {
			return f, err
		}
		if !ok {
			f.normalize()
			return f, nil
		}
		if err := json.Unmarshal([]byte(raw), &f); err != nil {
			return f, fmt.Errorf("parse mcp config %s: %w (fix the JSON or restore %s.bak with /mcp repair)", s.Path, err, s.Path)
		}
		f.normalize()
		return f, nil
	}
	return s.loadLegacyFile()
}

// loadLegacyFile is the pre-SQLite Load behavior, used only when the
// database cannot be opened.
func (s *Store) loadLegacyFile() (File, error) {
	var f File
	b, err := os.ReadFile(s.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			f.normalize()
			return f, nil
		}
		return f, fmt.Errorf("read mcp config: %w", err)
	}
	if strings.TrimSpace(string(b)) == "" {
		f.normalize()
		return f, nil
	}
	if err := json.Unmarshal(b, &f); err != nil {
		if rec, rerr := s.recoverBackupFile(b, err); rerr == nil {
			rec.normalize()
			return rec, nil
		}
		return f, fmt.Errorf("parse mcp config %s: %w (fix the JSON or restore %s.bak with /mcp repair)", s.Path, err, s.Path)
	}
	f.normalize()
	return f, nil
}

// recoverBackupFile restores mcp.json from its .bak (legacy fallback path).
func (s *Store) recoverBackupFile(broken []byte, parseErr error) (File, error) {
	backup, err := os.ReadFile(s.Path + ".bak")
	if err != nil {
		return File{}, err
	}
	var f File
	if err := json.Unmarshal(backup, &f); err != nil {
		return File{}, err
	}
	corrupt := s.Path + ".corrupt-" + time.Now().UTC().Format("20060102-150405")
	_ = os.WriteFile(corrupt, broken, 0o600)
	if err := s.writeRawFile(backup); err != nil {
		return File{}, err
	}
	log.Printf("[mcp] recovered %s from backup after parse error: %v (broken copy: %s)", s.Path, parseErr, corrupt)
	return f, nil
}

func (s *Store) writeRawFile(b []byte) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("mkdir mcp config dir: %w", err)
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return fmt.Errorf("write mcp config: %w", err)
	}
	if err := os.Rename(tmp, s.Path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("replace mcp config: %w", err)
	}
	return nil
}

func (s *Store) Save(f File) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	blob := marshalFile(f)
	_ = s.ensureInitLocked() // a legacy import error must not block saving
	if s.db == nil {
		return s.saveLegacyFile(f, blob)
	}
	entries := map[[2]string]string{{nsMCP, mcpFileKey}: blob}
	if prev, ok, err := sqlstore.KVGet(s.db, nsMCP, mcpFileKey); err == nil && ok {
		entries[[2]string{nsMCP, mcpBakKey}] = prev
	} else if bak, rerr := os.ReadFile(s.Path + ".bak"); rerr == nil {
		entries[[2]string{nsMCP, mcpBakKey}] = string(bak)
	}
	if err := sqlstore.KVSetMany(s.db, entries); err != nil {
		return fmt.Errorf("save mcp config: %w", err)
	}
	s.initErr = nil
	return nil
}

// saveLegacyFile is the pre-SQLite Save behavior (with .bak sidecar).
func (s *Store) saveLegacyFile(f File, blob string) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("mkdir mcp config dir: %w", err)
	}
	if old, err := os.ReadFile(s.Path); err == nil {
		_ = os.WriteFile(s.Path+".bak", old, 0o600)
	}
	return s.writeRawFile([]byte(blob))
}

// RestoreBackup replaces the current config with the last known good backup
// (the 'backup' row written by the previous Save).
func (s *Store) RestoreBackup() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.ensureInitLocked()
	if s.db != nil {
		bak, ok, err := sqlstore.KVGet(s.db, nsMCP, mcpBakKey)
		if err != nil {
			return err
		}
		if !ok {
			bakFile, rerr := os.ReadFile(s.Path + ".bak")
			if rerr != nil {
				return fmt.Errorf("read mcp backup %s.bak: %w", s.Path, rerr)
			}
			var f File
			if uerr := json.Unmarshal(bakFile, &f); uerr != nil {
				return fmt.Errorf("parse mcp backup %s.bak: %w", s.Path, uerr)
			}
			return sqlstore.KVSet(s.db, nsMCP, mcpFileKey, marshalFile(f))
		}
		var f File
		if err := json.Unmarshal([]byte(bak), &f); err != nil {
			return fmt.Errorf("parse mcp backup: %w", err)
		}
		return sqlstore.KVSet(s.db, nsMCP, mcpFileKey, marshalFile(f))
	}
	b, err := os.ReadFile(s.Path + ".bak")
	if err != nil {
		return fmt.Errorf("read mcp backup %s.bak: %w", s.Path, err)
	}
	var f File
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("parse mcp backup %s.bak: %w", s.Path, err)
	}
	f.normalize()
	return s.writeRawFile([]byte(marshalFile(f)))
}

func expandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p[0] != '~' {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		return filepath.Join(home, p[2:])
	}
	return p
}
