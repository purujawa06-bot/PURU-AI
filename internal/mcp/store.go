package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
		return f, fmt.Errorf("parse mcp config %s: %w", s.Path, err)
	}
	f.normalize()
	return f, nil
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
