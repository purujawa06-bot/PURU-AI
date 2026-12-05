package update

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	StateFile      = "current.json"
	PendingFile    = "pending.json"
	CheckFile      = "update-check.json"
	NotifyFile     = "update-notify.json"
	JournalFile    = "journal.json"
	LockFile       = "launcher.lock"
	DefaultRepo    = "purujawa06-bot/PURU-AI"
	DefaultChannel = "stable"
	CheckInterval  = 6 * time.Hour
)

type Manifest struct {
	Version     string                      `json:"version"`
	Serial      string                      `json:"serial,omitempty"`
	MinLauncher string                      `json:"min_launcher,omitempty"`
	Assets      map[string]ManifestPlatform `json:"assets"`
}

type ManifestPlatform struct {
	Launcher string            `json:"launcher"`
	Core     string            `json:"core"`
	Updater  string            `json:"updater"`
	SHA256   map[string]string `json:"sha256"`
	Size     map[string]int64  `json:"size"`
}

type CurrentState struct {
	Version     string    `json:"version"`
	Serial      string    `json:"serial,omitempty"`
	Path        string    `json:"path"`
	SHA256      string    `json:"sha256,omitempty"`
	InstalledAt time.Time `json:"installed_at"`
}

type PendingState struct {
	Version  string    `json:"version"`
	Serial   string    `json:"serial,omitempty"`
	Path     string    `json:"path"`
	SHA256   string    `json:"sha256,omitempty"`
	ChatID   int64     `json:"chat_id,omitempty"`
	StagedAt time.Time `json:"staged_at"`
}

type CheckState struct {
	Latest      string    `json:"latest"`
	MinLauncher string    `json:"min_launcher,omitempty"`
	CheckedAt   time.Time `json:"checked_at"`
}

type NotifyState struct {
	ChatID  int64  `json:"chat_id"`
	Version string `json:"version"`
}

type Journal struct {
	Op        string    `json:"op"`
	Step      string    `json:"step"`
	From      string    `json:"from,omitempty"`
	To        string    `json:"to,omitempty"`
	Backup    string    `json:"backup,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

func BinDir() string {
	if v := strings.TrimSpace(os.Getenv("PURU_BIN_DIR")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		home = "."
	}
	return filepath.Join(home, ".puru", "bin")
}

func GOOS() string {
	if v := strings.TrimSpace(os.Getenv("PURU_GOOS")); v != "" {
		return v
	}
	return runtime.GOOS
}

func GOARCH() string {
	if v := strings.TrimSpace(os.Getenv("PURU_GOARCH")); v != "" {
		return v
	}
	return runtime.GOARCH
}

func PlatformKey() string { return GOOS() + "-" + GOARCH() }

func ExeSuffix() string {
	if GOOS() == "windows" {
		return ".exe"
	}
	return ""
}

func AssetName(base, goos, goarch string) string {
	name := base + "-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

func CoreAssetName(version, serial, goos, goarch string) string {
	ver := NormalizeVersion(version)
	base := "puru-core-" + ver
	if strings.TrimSpace(serial) != "" {
		base += "-" + strings.TrimSpace(serial)
	}
	return AssetName(base, goos, goarch)
}

func LauncherAssetName(goos, goarch string) string { return AssetName("puru", goos, goarch) }
func UpdaterAssetName(goos, goarch string) string  { return AssetName("puru-updater", goos, goarch) }

func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return "v" + v[1:]
	}
	return "v" + v
}

func DisplayVersion(v string) string { return NormalizeVersion(v) }

func CompareVersions(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)
	for i := 0; i < 3; i++ {
		if pa[i] > pb[i] {
			return 1
		}
		if pa[i] < pb[i] {
			return -1
		}
	}
	return 0
}

func IsNewer(latest, current string) bool {
	latest = NormalizeVersion(latest)
	current = NormalizeVersion(current)
	if latest == "" || latest == "vdev" {
		return false
	}
	if current == "" || current == "vdev" {
		return false
	}
	return CompareVersions(latest, current) > 0
}

func parseSemver(v string) [3]int {
	v = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(v), "v"), "V")
	// strip suffix like -dirty
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		n := 0
		for _, r := range parts[i] {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out[i] = n
	}
	return out
}

func RandomSerial() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b[:])
}

func ReadJSON(path string, dst any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func WriteJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func ManifestURL(repo, tag string) string {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if repo == "" {
		repo = DefaultRepo
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		tag = "latest/download"
		return "https://github.com/" + repo + "/releases/" + tag + "/puru-manifest.json"
	}
	return "https://github.com/" + repo + "/releases/download/" + tag + "/puru-manifest.json"
}

func LatestReleaseAPI(repo string) string {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if repo == "" {
		repo = DefaultRepo
	}
	return "https://api.github.com/repos/" + repo + "/releases/latest"
}

func AssetDownloadURL(repo, tag, name string) string {
	repo = strings.Trim(strings.TrimSpace(repo), "/")
	if repo == "" {
		repo = DefaultRepo
	}
	return "https://github.com/" + repo + "/releases/download/" + tag + "/" + name
}

func IsManaged() bool { return strings.TrimSpace(os.Getenv("PURU_MANAGED")) == "1" }

func CoreVersion() string     { return strings.TrimSpace(os.Getenv("PURU_CORE_VERSION")) }
func LauncherVersion() string { return strings.TrimSpace(os.Getenv("PURU_LAUNCHER_VERSION")) }

func ShouldDisableUpdate(version string) bool {
	v := strings.TrimSpace(version)
	if v == "" || v == "dev" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("PURU_UPDATE_DISABLED")), "1") {
		return true
	}
	return false
}
