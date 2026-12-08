package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Store manages ~/.puru/mcp.json (or PURU_MCP_CONFIG override).
type Store struct {
	Path string
}

func DefaultPath(configDir string) string {
	if v := strings.TrimSpace(os.Getenv("PURU_MCP_CONFIG")); v != "" {
		return expandHome(v)
	}
	return filepath.Join(configDir, "mcp.json")
}

func NewStore(configDir string) *Store {
	return &Store{Path: DefaultPath(configDir)}
}

func (s *Store) Load() (File, error) {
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
		if rec, rerr := s.recoverBackup(b, err); rerr == nil {
			rec.normalize()
			return rec, nil
		}
		return f, fmt.Errorf("parse mcp config %s: %w (fix the JSON or restore %s.bak with /mcp repair)", s.Path, err, s.Path)
	}
	f.normalize()
	return f, nil
}

// recoverBackup restores mcp.json from its .bak when the main file is corrupt.
// The broken file is preserved as mcp.json.corrupt-<timestamp> so nothing is
// silently lost. Returns an error when there is no usable backup.
func (s *Store) recoverBackup(broken []byte, parseErr error) (File, error) {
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
	if err := s.writeRaw(backup); err != nil {
		return File{}, err
	}
	log.Printf("[mcp] recovered %s from backup after parse error: %v (broken copy: %s)", s.Path, parseErr, corrupt)
	return f, nil
}

// RestoreBackup replaces mcp.json with the last known good .bak.
func (s *Store) RestoreBackup() error {
	backup, err := os.ReadFile(s.Path + ".bak")
	if err != nil {
		return fmt.Errorf("read mcp backup %s.bak: %w", s.Path, err)
	}
	var f File
	if err := json.Unmarshal(backup, &f); err != nil {
		return fmt.Errorf("parse mcp backup %s.bak: %w", s.Path, err)
	}
	f.normalize()
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal mcp backup: %w", err)
	}
	b = append(b, '\n')
	return s.writeRaw(b)
}

// writeRaw atomically writes b to the store path without touching .bak.
func (s *Store) writeRaw(b []byte) error {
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
	f.normalize()
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return fmt.Errorf("mkdir mcp config dir: %w", err)
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal mcp config: %w", err)
	}
	b = append(b, '\n')
	if old, err := os.ReadFile(s.Path); err == nil {
		_ = os.WriteFile(s.Path+".bak", old, 0o600)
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
