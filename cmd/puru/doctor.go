package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

// doctorTools are the shell programs the agent relies on. Android ships a
// trimmed toybox: the report makes clear what is missing before a command
// silently fails in production.
var doctorTools = []string{"sh", "ls", "cat", "grep", "sed", "awk", "tar", "unzip", "curl", "wget", "git", "python3", "busybox", "puru"}

// runDoctor prints an environment report: config, workspace, shell and
// network. It is the first thing to run when a phone build misbehaves,
// because it separates "the bot is broken" from "this device cannot do X".
func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	configPath := fs.String("config", "", "path to config.json")
	offline := fs.Bool("offline", false, "skip DNS/TLS checks")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected args: %s", strings.Join(fs.Args(), " "))
	}

	path := config.ResolvePath(*configPath)
	fmt.Printf("puru %s doctor\n", version)
	fmt.Printf("platform : %s/%s, %s, HOME=%s, TMPDIR=%s\n", runtime.GOOS, runtime.GOARCH, runtime.Version(), os.Getenv("HOME"), os.Getenv("TMPDIR"))
	fmt.Printf("config   : %s\n", path)

	fails := 0
	check := func(name string, err error, detail string) {
		if err != nil {
			fails++
			fmt.Printf("FAIL %-10s %s: %v\n", name, detail, err)
			return
		}
		if detail == "" {
			fmt.Printf("OK   %-10s\n", name)
			return
		}
		fmt.Printf("OK   %-10s %s\n", name, detail)
	}

	cfg, err := config.Load(path)
	check("config", err, filepath.Base(path))
	if report, rerr := doctorInspectConfig(path); rerr == nil {
		if report.HasIssues() {
			fails += len(report.Unknown) + len(report.Legacy)
			for _, msg := range report.Messages() {
				fmt.Printf("FAIL format     %s\n", msg)
			}
		} else {
			fmt.Printf("OK   format     canonical\n")
		}
	} else if err == nil {
		// config loaded but inspect failed unexpectedly
		fails++
		fmt.Printf("FAIL format     %v\n", rerr)
	}
	var workspace string
	if err == nil {
		for _, w := range cfg.Warnings {
			_ = w // inspect format warnings already reported above
		}
		workspace = cfg.Workspace
		fmt.Printf("     workspace: %s\n", workspace)
		if len(cfg.TelegramAllowedUsers) == 0 {
			fmt.Printf("WARN  %-10s %s\n", "allowlist", config.WarnAllowlistEmpty)
		}
		if cfg.RestrictWorkspace {
			fmt.Printf("     restrict_workspace=true: the agent can only read/write inside the workspace above\n")
		} else {
			fmt.Printf("     restrict_workspace=false: the agent may touch any path its OS user can write\n")
		}
		models, err := cfg.Model.ResolvedModels()
		if err == nil {
			def, _ := cfg.Model.DefaultModelName()
			fmt.Printf("     model default: %s\n", def)
			for _, m := range models {
				host := baseURLHost(m.BaseURL)
				if host == "" {
					host = "(no base_url)"
				}
				method := string(m.ToolsMethod)
				if method == "" {
					method = "native"
				}
				fmt.Printf("     model: %s provider=%s model=%s host=%s tools=%s\n", m.Name, m.Provider, m.Model, host, method)
			}
		}
	}

	if workspace != "" {
		check("workspace", checkWritableDir(workspace), workspace)
	}
	check("home", checkWritableDir(os.Getenv("HOME")), "puru can write here")
	check("tmp", checkWritableDir(os.TempDir()), os.TempDir())

	check("shell", checkShell(), shellLine())
	fmt.Printf("     tools found:")
	found, missing := doctorToolReport(doctorTools)
	fmt.Printf(" %s\n", strings.Join(found, " "))
	if len(missing) > 0 {
		fmt.Printf("     tools missing: %s (use `puru fetch -o $HOME/bin/<name> <url>` to install a static build)\n", strings.Join(missing, " "))
	}

	if *offline {
		fmt.Printf("     dns/tls checks skipped (-offline)\n")
	} else {
		hosts := doctorHosts(cfg)
		for _, host := range hosts {
			started := time.Now()
			addrs, err := lookupHost(host)
			check("dns", err, fmt.Sprintf("%s -> %s in %s", host, strings.Join(addrs, ","), time.Since(started).Round(time.Millisecond)))
		}
		check("tls", checkTLS(), "https://api.telegram.org reachable")
	}

	fmt.Println()
	if fails > 0 {
		return fmt.Errorf("%d check(s) failed", fails)
	}
	fmt.Println("all checks passed")
	return nil
}

// doctorHosts are the hosts worth resolving: configured model endpoints,
// Telegram, and Gemini API when genai is configured.
func doctorHosts(cfg *config.Config) []string {
	seen := map[string]bool{}
	add := func(h string) {
		h = strings.TrimSpace(h)
		if h == "" || seen[h] {
			return
		}
		seen[h] = true
	}
	add("api.telegram.org")
	if cfg != nil {
		models, err := cfg.Model.ResolvedModels()
		if err == nil {
			for _, m := range models {
				if h := baseURLHost(m.BaseURL); h != "" {
					add(h)
				}
				if m.Provider == config.ProviderGenAI {
					add("generativelanguage.googleapis.com")
				}
			}
		} else if h := baseURLHost(cfg.Model.BaseURL); h != "" {
			add(h)
		}
	}
	out := make([]string, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	// stable order for readability
	// keep telegram first, then others sorted
	sortStrings(out)
	if len(out) > 0 && out[0] != "api.telegram.org" {
		for i, h := range out {
			if h == "api.telegram.org" {
				out[0], out[i] = out[i], out[0]
				break
			}
		}
	}
	return out
}

func sortStrings(s []string) {
	for i := 0; i < len(s); i++ {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
}

// baseURLHost extracts the host of a configured base_url ("" when unusable).
func baseURLHost(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

// lookupHost resolves with a bounded timeout: a hung resolver must not hang
// the whole report.
func lookupHost(host string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return net.DefaultResolver.LookupHost(ctx, host)
}

// checkTLS does a real HTTPS request so DNS, routing, TLS and CA trust all
// have to work for it to pass. Any HTTP status counts as success.
func checkTLS() error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://api.telegram.org/", nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "puru/"+version)
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return nil
}

// checkWritableDir creates and deletes a probe file, which is the only honest
// way to know the agent will be able to write (and delete) its files.
func checkWritableDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return fmt.Errorf("not set")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	probe := filepath.Join(dir, ".puru-doctor-probe")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return err
	}
	return os.Remove(probe)
}

// checkShell runs the same `sh -c` path the exec tool uses.
func checkShell() error {
	shell, prefix := shellCommand()
	args := append(append([]string{}, prefix...), "exit 0")
	out, err := exec.Command(shell, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v (%s)", shell, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// shellCommand is the shell the exec tool spawns; kept here so the report
// matches runtime behaviour on Windows too.
func shellCommand() (string, []string) {
	if runtime.GOOS == "windows" {
		return "cmd", []string{"/C"}
	}
	return "sh", []string{"-c"}
}

// shellLine shows the resolved shell and the PATH the agent will inherit.
func shellLine() string {
	shell, err := exec.LookPath(shellName())
	if err != nil {
		shell = shellName() + " (not on PATH!)"
	}
	path := os.Getenv("PATH")
	if len(path) > 300 {
		path = path[:300] + "…"
	}
	if path == "" {
		path = "(empty)"
	}
	return fmt.Sprintf("%s, PATH=%s", shell, path)
}

func shellName() string {
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	return "sh"
}

// doctorToolReport splits the interesting tools into present and missing.
func doctorToolReport(names []string) (found []string, missing []string) {
	for _, name := range names {
		if _, err := exec.LookPath(name); err == nil {
			found = append(found, name)
			continue
		}
		missing = append(missing, name)
	}
	return found, missing
}

func doctorInspectConfig(path string) (config.Report, error) {
	if inline := strings.TrimSpace(os.Getenv("CONFIG")); inline != "" {
		return config.Inspect([]byte(inline))
	}
	return config.InspectFile(path)
}
