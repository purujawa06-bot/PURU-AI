package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func CurrentPath(dir string) string { return filepath.Join(dir, StateFile) }
func PendingPath(dir string) string { return filepath.Join(dir, PendingFile) }
func CheckPath(dir string) string   { return filepath.Join(dir, CheckFile) }
func NotifyPath(dir string) string  { return filepath.Join(dir, NotifyFile) }
func JournalPath(dir string) string { return filepath.Join(dir, JournalFile) }
func LockPath(dir string) string    { return filepath.Join(dir, LockFile) }

func LoadCurrent(dir string) (*CurrentState, error) {
	var s CurrentState
	if err := ReadJSON(CurrentPath(dir), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func SaveCurrent(dir string, s *CurrentState) error { return WriteJSONAtomic(CurrentPath(dir), s) }

func LoadPending(dir string) (*PendingState, error) {
	var s PendingState
	if err := ReadJSON(PendingPath(dir), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func SavePending(dir string, s *PendingState) error { return WriteJSONAtomic(PendingPath(dir), s) }

func ClearPending(dir string) error { return removeIfExists(PendingPath(dir)) }

func LoadCheck(dir string) (*CheckState, error) {
	var s CheckState
	if err := ReadJSON(CheckPath(dir), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func SaveCheck(dir string, s *CheckState) error { return WriteJSONAtomic(CheckPath(dir), s) }

func SaveNotify(dir string, s *NotifyState) error { return WriteJSONAtomic(NotifyPath(dir), s) }

func LoadNotify(dir string) (*NotifyState, error) {
	var s NotifyState
	if err := ReadJSON(NotifyPath(dir), &s); err != nil {
		return nil, err
	}
	return &s, nil
}

func ClearNotify(dir string) error { return removeIfExists(NotifyPath(dir)) }

func removeIfExists(path string) error {
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// StageCoreDownload downloads a core for the given manifest into bin dir and writes pending.json.
func StageCoreDownload(ctx context.Context, client *Client, dir string, m *Manifest, chatID int64) (*PendingState, error) {
	if m == nil {
		return nil, errors.New("nil manifest")
	}
	name, url, sha, size, err := client.ResolveCoreAsset(m, GOOS(), GOARCH())
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(url) == "" {
		return nil, errors.New("no core asset URL resolved")
	}
	dest := filepath.Join(dir, name)
	if err := client.DownloadAsset(ctx, url, dest, sha, size); err != nil {
		return nil, fmt.Errorf("download core: %w", err)
	}
	// compute sha if not provided
	if strings.TrimSpace(sha) == "" {
		if got, err := SHA256File(dest); err == nil {
			sha = got
		}
	}
	p := &PendingState{
		Version:  NormalizeVersion(m.Version),
		Serial:   m.Serial,
		Path:     dest,
		SHA256:   sha,
		ChatID:   chatID,
		StagedAt: time.Now(),
	}
	if err := SavePending(dir, p); err != nil {
		return nil, err
	}
	return p, nil
}

func NeedsUpdate(currentVersion string, check *CheckState) (bool, string) {
	if check == nil {
		return false, ""
	}
	latest := NormalizeVersion(check.Latest)
	if latest == "" {
		return false, ""
	}
	cur := NormalizeVersion(currentVersion)
	if cur == "" || cur == "vdev" {
		return false, ""
	}
	if IsNewer(latest, cur) {
		return true, latest
	}
	return false, ""
}

// CheckLatest fetches manifest and updates check cache. Returns check state.
func CheckLatest(ctx context.Context, client *Client, dir string) (*CheckState, *Manifest, error) {
	m, err := client.FetchManifest(ctx)
	if err != nil {
		return nil, nil, err
	}
	st := &CheckState{Latest: NormalizeVersion(m.Version), MinLauncher: strings.TrimSpace(m.MinLauncher), CheckedAt: time.Now()}
	_ = SaveCheck(dir, st)
	return st, m, nil
}

func ShouldCheck(check *CheckState, interval time.Duration) bool {
	if check == nil {
		return true
	}
	if check.CheckedAt.IsZero() {
		return true
	}
	if interval <= 0 {
		interval = CheckInterval
	}
	return time.Since(check.CheckedAt) >= interval
}

func StatusSummary(currentVersion string, dir string) string {
	cur := NormalizeVersion(currentVersion)
	if cur == "" {
		cur = "(unknown)"
	}
	check, _ := LoadCheck(dir)
	latest := "(never checked)"
	if check != nil && check.Latest != "" {
		latest = check.Latest
	}
	return fmt.Sprintf("core=%s latest=%s", cur, latest)
}

func CleanOldCores(dir string, keepPath string, keepBackup string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		name string
		path string
		mod  time.Time
	}
	var cores []item
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, "puru-core-") {
			continue
		}
		p := filepath.Join(dir, name)
		if samePath(p, keepPath) || samePath(p, keepBackup) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		cores = append(cores, item{name: name, path: p, mod: info.ModTime()})
	}
	// keep newest 1 old core as rollback candidate, remove rest
	if len(cores) <= 1 {
		return
	}
	// sort by mod desc (simple bubble; tiny N)
	for i := 0; i < len(cores); i++ {
		for j := i + 1; j < len(cores); j++ {
			if cores[j].mod.After(cores[i].mod) {
				cores[i], cores[j] = cores[j], cores[i]
			}
		}
	}
	for _, it := range cores[1:] {
		_ = os.Remove(it.path)
	}
}

func samePath(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 == nil && err2 == nil {
		return aa == bb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
