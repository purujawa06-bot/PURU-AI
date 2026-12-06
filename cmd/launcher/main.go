package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/update"
)

var version = "dev"

type launcherConfig struct {
	Update updateConfig `json:"update"`
}

type updateConfig struct {
	Enabled            *bool  `json:"enabled"`
	Repo               string `json:"repo"`
	Channel            string `json:"channel"`
	AutoCheck          *bool  `json:"auto_check"`
	CheckIntervalHours int    `json:"check_interval_hours"`
	AutoInstall        bool   `json:"auto_install"`
}

func (c updateConfig) enabled() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PURU_UPDATE_DISABLED")), "1") {
		return false
	}
	if c.Enabled == nil {
		return true
	}
	return *c.Enabled
}
func (c updateConfig) autoCheck() bool {
	if c.AutoCheck == nil {
		return true
	}
	return *c.AutoCheck
}
func (c updateConfig) repo() string {
	if v := strings.TrimSpace(os.Getenv("PURU_UPDATE_REPO")); v != "" {
		return v
	}
	if strings.TrimSpace(c.Repo) != "" {
		return strings.TrimSpace(c.Repo)
	}
	return update.DefaultRepo
}
func (c updateConfig) interval() time.Duration {
	h := c.CheckIntervalHours
	if h <= 0 {
		h = 6
	}
	return time.Duration(h) * time.Hour
}

func main() {
	log.SetFlags(0)
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "launcher-version":
			fmt.Println("puru launcher " + version)
			return
		case "update":
			if err := runUpdateCmd(os.Args[2:]); err != nil {
				log.Fatalf("update: %v", err)
			}
			return
		}
	}
	if err := run(os.Args[1:]); err != nil {
		log.Fatalf("puru: %v", err)
	}
}

func run(args []string) error {
	binDir := update.BinDir()
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return err
	}
	unlock, err := acquireLock(update.LockPath(binDir))
	if err != nil {
		// If another launcher is running, still try to run core directly? better fail clearly.
		return err
	}
	defer unlock()

	cfg := loadConfigBestEffort(args)
	hc := &http.Client{Timeout: 60 * time.Second}
	client := update.NewClient(cfg.Update.repo(), hc)

	// Apply any pending update first (core may have requested it).
	if p, _ := update.LoadPending(binDir); p != nil && p.Version != "" {
		log.Printf("update: applying pending %s", p.Version)
	}
	if err := applyPending(binDir); err != nil {
		log.Printf("update: apply pending: %v", err)
	}

	// Ensure updater exists (best effort; not required unless we need to apply).
	_ = ensureUpdater(context.Background(), client, binDir, "")

	// Ensure core exists.
	corePath, err := ensureCore(context.Background(), client, binDir, cfg)
	if err != nil {
		return err
	}

	// Background/inline version check (manual-update model: check only).
	if cfg.Update.enabled() && cfg.Update.autoCheck() && !update.ShouldDisableUpdate(version) {
		maybeCheck(context.Background(), client, binDir, cfg.Update.interval())
	}

	// Run core; restart if pending update was staged.
	return runCoreLoop(corePath, args, binDir)
}

func runCoreLoop(corePath string, args []string, binDir string) error {
	for {
		exitCode, err := runOnce(corePath, args, binDir)
		if err != nil {
			return err
		}
		// If a pending update exists, apply and restart.
		if _, err := os.Stat(update.PendingPath(binDir)); err == nil {
			pending, _ := update.LoadPending(binDir)
			if pending != nil && pending.Version != "" {
				log.Printf("update: applying pending %s", pending.Version)
			}
			if err := applyPending(binDir); err != nil {
				log.Printf("update: apply failed: %v", err)
				os.Exit(exitCode)
			}
			// refresh core path after apply
			if cur, err := update.LoadCurrent(binDir); err == nil && strings.TrimSpace(cur.Path) != "" {
				corePath = cur.Path
			}
			if pending != nil && pending.Version != "" {
				log.Printf("update: core switched to %s", pending.Version)
			}
			log.Printf("update: restarting core %s", filepath.Base(corePath))
			continue
		}
		os.Exit(exitCode)
	}
}

func runOnce(corePath string, args []string, binDir string) (int, error) {
	cmd := exec.Command(corePath, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = buildChildEnv(binDir)

	// Signal forwarding
	sigCh := make(chan os.Signal, 4)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	if err := cmd.Start(); err != nil {
		return 1, fmt.Errorf("start core %s: %w", corePath, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	for {
		select {
		case sig := <-sigCh:
			if cmd.Process != nil {
				_ = cmd.Process.Signal(sig)
			}
		case err := <-done:
			if err == nil {
				return 0, nil
			}
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return ee.ExitCode(), nil
			}
			return 1, err
		}
	}
}

func buildChildEnv(binDir string) []string {
	env := os.Environ()
	set := func(k, v string) {
		prefix := k + "="
		for i, e := range env {
			if strings.HasPrefix(e, prefix) {
				env[i] = prefix + v
				return
			}
		}
		env = append(env, prefix+v)
	}
	set("PURU_MANAGED", "1")
	set("PURU_LAUNCHER_VERSION", version)
	set("PURU_BIN_DIR", binDir)
	if cur, err := update.LoadCurrent(binDir); err == nil {
		set("PURU_CORE_VERSION", cur.Version)
	}
	if chk, err := update.LoadCheck(binDir); err == nil {
		set("PURU_UPDATE_LATEST", chk.Latest)
	}
	return env
}

func ensureCore(ctx context.Context, client *update.Client, binDir string, cfg launcherConfig) (string, error) {
	if v := strings.TrimSpace(os.Getenv("PURU_CORE_PATH")); v != "" {
		if _, err := os.Stat(v); err == nil {
			return v, nil
		}
		return "", fmt.Errorf("PURU_CORE_PATH not found: %s", v)
	}
	if cur, err := update.LoadCurrent(binDir); err == nil && strings.TrimSpace(cur.Path) != "" {
		if _, err := os.Stat(cur.Path); err == nil {
			return cur.Path, nil
		}
	}
	if !cfg.Update.enabled() {
		return "", errors.New("no core installed and updates are disabled; set PURU_CORE_PATH or install a core")
	}

	log.Printf("puru: core not found, downloading latest...")
	m, err := client.FetchManifest(ctx)
	if err != nil {
		// fallback: try to resolve tag only
		return "", fmt.Errorf("cannot fetch manifest: %w", err)
	}
	name, url, sha, size, err := client.ResolveCoreAsset(m, update.GOOS(), update.GOARCH())
	if err != nil {
		return "", err
	}
	dest := filepath.Join(binDir, name)
	log.Printf("puru: downloading %s (%s)", name, m.Version)
	dlCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := client.DownloadAsset(dlCtx, url, dest, sha, size); err != nil {
		return "", fmt.Errorf("download core: %w", err)
	}
	if strings.TrimSpace(sha) == "" {
		if got, err := update.SHA256File(dest); err == nil {
			sha = got
		}
	}
	st := &update.CurrentState{Version: update.NormalizeVersion(m.Version), Serial: m.Serial, Path: dest, SHA256: sha, InstalledAt: time.Now()}
	if err := update.SaveCurrent(binDir, st); err != nil {
		return "", err
	}
	_ = update.SaveCheck(binDir, &update.CheckState{Latest: st.Version, MinLauncher: m.MinLauncher, CheckedAt: time.Now()})
	log.Printf("puru: core installed %s", st.Version)
	return dest, nil
}

func ensureUpdater(ctx context.Context, client *update.Client, binDir string, ver string) error {
	name := update.UpdaterAssetName(update.GOOS(), update.GOARCH())
	dest := filepath.Join(binDir, name)
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	// best effort download; version may be unknown
	tag := update.NormalizeVersion(ver)
	if tag == "" || tag == "vdev" {
		// try latest
		tag = "latest/download"
		url := "https://github.com/" + client.Repo + "/releases/" + tag + "/" + name
		dlCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		if err := client.DownloadAsset(dlCtx, url, dest, "", 0); err != nil {
			return err
		}
		return nil
	}
	url := update.AssetDownloadURL(client.Repo, tag, name)
	dlCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return client.DownloadAsset(dlCtx, url, dest, "", 0)
}

func applyPending(binDir string) error {
	if _, err := os.Stat(update.PendingPath(binDir)); err != nil {
		return nil
	}
	updater := filepath.Join(binDir, update.UpdaterAssetName(update.GOOS(), update.GOARCH()))
	if _, err := os.Stat(updater); err != nil {
		// fallback locations (docker baked)
		for _, cand := range []string{
			filepath.Join(filepath.Dir(os.Args[0]), update.UpdaterAssetName(update.GOOS(), update.GOARCH())),
			"/usr/local/lib/puru/" + update.UpdaterAssetName(update.GOOS(), update.GOARCH()),
			"/app/" + update.UpdaterAssetName(update.GOOS(), update.GOARCH()),
		} {
			if _, err2 := os.Stat(cand); err2 == nil {
				updater = cand
				err = nil
				break
			}
		}
	}
	if _, err := os.Stat(updater); err != nil {
		// No updater binary; apply inline (safe on Unix; on Windows may fail if file locked).
		return applyPendingInline(binDir)
	}
	cmd := exec.Command(updater, "apply", "--bin-dir", binDir)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		// fallback inline
		log.Printf("update: updater failed (%v), trying inline apply", err)
		return applyPendingInline(binDir)
	}
	return nil
}

func applyPendingInline(binDir string) error {
	pending, err := update.LoadPending(binDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if pending.Path == "" {
		return update.ClearPending(binDir)
	}
	// just mark current to pending path
	st := &update.CurrentState{Version: pending.Version, Serial: pending.Serial, Path: pending.Path, SHA256: pending.SHA256, InstalledAt: time.Now()}
	if err := update.SaveCurrent(binDir, st); err != nil {
		return err
	}
	return update.ClearPending(binDir)
}

func maybeCheck(ctx context.Context, client *update.Client, binDir string, interval time.Duration) {
	check, _ := update.LoadCheck(binDir)
	if !update.ShouldCheck(check, interval) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, _, err := update.CheckLatest(ctx, client, binDir)
	if err != nil {
		// non-fatal
		return
	}
}

func runUpdateCmd(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	checkOnly := fs.Bool("check", false, "check only")
	now := fs.Bool("now", false, "download and stage update")
	if err := fs.Parse(args); err != nil {
		return err
	}
	_ = now
	binDir := update.BinDir()
	cfg := loadConfigBestEffort(nil)
	client := update.NewClient(cfg.Update.repo(), &http.Client{Timeout: 30 * time.Second})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st, m, err := update.CheckLatest(ctx, client, binDir)
	if err != nil {
		return err
	}
	fmt.Printf("latest: %s\n", st.Latest)
	cur, _ := update.LoadCurrent(binDir)
	curV := ""
	if cur != nil {
		curV = cur.Version
	}
	fmt.Printf("current: %s\n", curV)
	if *checkOnly || !*now {
		if update.IsNewer(st.Latest, curV) {
			fmt.Println("update available (run with --now to stage)")
		} else {
			fmt.Println("up to date")
		}
		return nil
	}
	if !update.IsNewer(st.Latest, curV) {
		fmt.Println("already up to date")
		return nil
	}
	p, err := update.StageCoreDownload(ctx, client, binDir, m, 0)
	if err != nil {
		return err
	}
	fmt.Printf("staged: %s -> %s\n", p.Version, p.Path)
	fmt.Println("restart puru to apply")
	return nil
}

func loadConfigBestEffort(args []string) launcherConfig {
	// try to locate --config arg
	path := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--config" && i+1 < len(args) {
			path = args[i+1]
			break
		}
		if strings.HasPrefix(a, "--config=") {
			path = strings.TrimPrefix(a, "--config=")
			break
		}
	}
	if path == "" {
		path = os.Getenv("PURU_CONFIG")
	}
	if path == "" {
		home, err := os.UserHomeDir()
		if err == nil {
			path = filepath.Join(home, ".puru", "config.json")
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return launcherConfig{}
	}
	var cfg launcherConfig
	_ = json.Unmarshal(b, &cfg)
	return cfg
}

func acquireLock(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return func() {}, err
	}
	// Simple lock: create file exclusively; stale lock overwritten if old.
	for i := 0; i < 2; i++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_, _ = fmt.Fprintf(f, "pid=%d time=%s\n", os.Getpid(), time.Now().Format(time.RFC3339))
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		// if exists, check staleness
		info, statErr := os.Stat(path)
		if statErr == nil && time.Since(info.ModTime()) > 24*time.Hour {
			_ = os.Remove(path)
			continue
		}
		// On Windows single-user this can be annoying; allow proceed if lock is ours-ish by age.
		if statErr == nil && time.Since(info.ModTime()) > 10*time.Minute {
			_ = os.Remove(path)
			continue
		}
		// don't block normal run: best-effort lock
		return func() {}, nil
	}
	return func() {}, nil
}

// ensure we can compile on windows without unused import issues
var _ = io.Discard
var _ = runtime.GOOS
