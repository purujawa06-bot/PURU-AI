package mcp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreLoadRecoversBackup(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	good := `{"mcpServers":{"demo":{"transport":"stdio","command":"node"}}}`
	if err := os.WriteFile(s.Path+".bak", []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.Path, []byte(`{"mcpServers":`), 0o600); err != nil {
		t.Fatal(err)
	}

	f, err := s.Load()
	if err != nil {
		t.Fatalf("Load should recover from backup: %v", err)
	}
	if _, ok := f.MCPServers["demo"]; !ok {
		t.Fatalf("backup not recovered: %+v", f.MCPServers)
	}

	var repaired File
	b, err := os.ReadFile(s.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &repaired); err != nil {
		t.Fatalf("main config was not repaired: %v", err)
	}
	if _, ok := repaired.MCPServers["demo"]; !ok {
		t.Fatalf("repaired config missing server: %+v", repaired.MCPServers)
	}

	matches, _ := filepath.Glob(s.Path + ".corrupt-*")
	if len(matches) == 0 {
		t.Fatal("broken config copy was not preserved")
	}
}

func TestStoreLoadInvalidWithoutBackup(t *testing.T) {
	dir := t.TempDir()
	s := NewStore(dir)
	if err := os.WriteFile(s.Path, []byte(`{"mcpServers":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); err == nil {
		t.Fatal("expected parse error without backup")
	}
}

func TestSetAIInstallMode(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(NewStore(dir), dir, dir)
	if got := mgr.AIInstallMode(); got != AIInstallConfirm {
		t.Fatalf("default mode = %q", got)
	}
	if err := mgr.SetAIInstallMode("auto"); err != nil {
		t.Fatal(err)
	}
	if got := mgr.AIInstallMode(); got != AIInstallAuto {
		t.Fatalf("mode = %q, want auto", got)
	}
	if err := mgr.SetAIInstallMode("bogus"); err == nil {
		t.Fatal("expected invalid mode error")
	}
}
