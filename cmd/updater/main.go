package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/update"
)

var version = "dev"

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "apply":
		if err := runApply(os.Args[2:]); err != nil {
			log.Fatalf("updater apply: %v", err)
		}
	case "version", "--version", "-v":
		fmt.Println("puru-updater " + version)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Println("puru-updater apply --bin-dir DIR")
}

func runApply(args []string) error {
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	binDir := fs.String("bin-dir", update.BinDir(), "bin dir")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := *binDir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	// Recover unfinished journal first.
	if err := recoverJournal(dir); err != nil {
		return err
	}

	pending, err := update.LoadPending(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if pending.Path == "" {
		_ = update.ClearPending(dir)
		return nil
	}
	if _, err := os.Stat(pending.Path); err != nil {
		return fmt.Errorf("pending core missing: %w", err)
	}

	cur, _ := update.LoadCurrent(dir)
	j := &update.Journal{Op: "swap-core", Step: "start", To: pending.Path, StartedAt: time.Now()}
	if cur != nil {
		j.From = cur.Path
	}
	if err := update.WriteJSONAtomic(update.JournalPath(dir), j); err != nil {
		return err
	}

	// Backup current by renaming to .bak (keep path known)
	backup := ""
	if cur != nil && cur.Path != "" && fileExists(cur.Path) && !updateSamePath(cur.Path, pending.Path) {
		backup = cur.Path + ".bak"
		_ = os.Remove(backup)
		j.Step = "backup"
		j.Backup = backup
		_ = update.WriteJSONAtomic(update.JournalPath(dir), j)
		if err := os.Rename(cur.Path, backup); err != nil {
			// Windows may fail to rename running? shouldn't happen because core exited; still report.
			return fmt.Errorf("backup current: %w", err)
		}
	}

	// Ensure pending path is the target name in place (it already is). Mark installed.
	j.Step = "activate"
	_ = update.WriteJSONAtomic(update.JournalPath(dir), j)
	newState := &update.CurrentState{
		Version:     pending.Version,
		Serial:      pending.Serial,
		Path:        pending.Path,
		SHA256:      pending.SHA256,
		InstalledAt: time.Now(),
	}
	if err := update.SaveCurrent(dir, newState); err != nil {
		// try rollback
		if backup != "" {
			_ = os.Rename(backup, cur.Path)
		}
		return err
	}
	if err := update.ClearPending(dir); err != nil {
		return err
	}
	j.Step = "done"
	_ = update.WriteJSONAtomic(update.JournalPath(dir), j)
	_ = os.Remove(update.JournalPath(dir))

	// keep backup around for rollback by launcher; clean old cores later.
	_ = backup
	update.CleanOldCores(dir, newState.Path, backup)
	return nil
}

func recoverJournal(dir string) error {
	var j update.Journal
	if err := update.ReadJSON(update.JournalPath(dir), &j); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	switch j.Step {
	case "done":
		_ = os.Remove(update.JournalPath(dir))
		return nil
	case "backup":
		// backup may have been moved; try to restore if current missing
		if j.Backup != "" && j.From != "" && !fileExists(j.From) && fileExists(j.Backup) {
			_ = os.Rename(j.Backup, j.From)
		}
		_ = os.Remove(update.JournalPath(dir))
		return nil
	case "activate":
		// if current.json exists, assume ok
		if _, err := update.LoadCurrent(dir); err == nil {
			_ = update.ClearPending(dir)
			_ = os.Remove(update.JournalPath(dir))
			return nil
		}
		// rollback
		if j.Backup != "" && j.From != "" && fileExists(j.Backup) {
			_ = os.Rename(j.Backup, j.From)
			// reconstruct current
			_ = update.SaveCurrent(dir, &update.CurrentState{Version: "unknown", Path: j.From, InstalledAt: time.Now()})
		}
		_ = os.Remove(update.JournalPath(dir))
		return nil
	default:
		// unknown/start: if backup exists restore, else ignore
		if j.Backup != "" && j.From != "" && !fileExists(j.From) && fileExists(j.Backup) {
			_ = os.Rename(j.Backup, j.From)
		}
		_ = os.Remove(update.JournalPath(dir))
		return nil
	}
}

func fileExists(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func updateSamePath(a, b string) bool {
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 == nil && err2 == nil {
		return aa == bb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
