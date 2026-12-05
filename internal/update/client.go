package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Client struct {
	Repo      string
	HTTP      *http.Client
	UserAgent string
}

func NewClient(repo string, hc *http.Client) *Client {
	if strings.TrimSpace(repo) == "" {
		repo = DefaultRepo
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &Client{Repo: repo, HTTP: hc, UserAgent: "puru-updater"}
}

func (c *Client) FetchManifest(ctx context.Context) (*Manifest, error) {
	// Try latest/download manifest first.
	url := ManifestURL(c.Repo, "")
	m, err := c.fetchManifestURL(ctx, url)
	if err == nil {
		return m, nil
	}
	// Fallback: resolve latest tag via API then try release asset.
	tag, tagErr := c.fetchLatestTag(ctx)
	if tagErr != nil {
		return nil, err
	}
	m2, err2 := c.fetchManifestURL(ctx, ManifestURL(c.Repo, tag))
	if err2 == nil {
		return m2, nil
	}
	// Last fallback: synthetic manifest from tag only.
	return &Manifest{Version: tag, Assets: map[string]ManifestPlatform{}}, nil
}

func (c *Client) fetchManifestURL(ctx context.Context, url string) (*Manifest, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		return nil, fmt.Errorf("manifest http %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	var m Manifest
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&m); err != nil {
		return nil, err
	}
	m.Version = NormalizeVersion(m.Version)
	if m.Version == "" {
		return nil, errors.New("manifest missing version")
	}
	if m.Assets == nil {
		m.Assets = map[string]ManifestPlatform{}
	}
	return &m, nil
}

func (c *Client) fetchLatestTag(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, LatestReleaseAPI(c.Repo), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	res, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return "", fmt.Errorf("latest release http %d", res.StatusCode)
	}
	var body struct {
		TagName string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&body); err != nil {
		return "", err
	}
	tag := strings.TrimSpace(body.TagName)
	if tag == "" {
		return "", errors.New("latest release missing tag_name")
	}
	return tag, nil
}

// DownloadAsset downloads url to dest atomically and verifies sha256 if provided.
func (c *Client) DownloadAsset(ctx context.Context, url, dest, wantSHA string, wantSize int64) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp := dest + ".part"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	res, err := c.HTTP.Do(req)
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		_ = os.Remove(tmp)
		return fmt.Errorf("download http %d: %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	n, err := io.Copy(f, res.Body)
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if wantSize > 0 && n != wantSize {
		_ = os.Remove(tmp)
		return fmt.Errorf("size mismatch: got %d want %d", n, wantSize)
	}
	if strings.TrimSpace(wantSHA) != "" {
		got, err := SHA256File(tmp)
		if err != nil {
			_ = os.Remove(tmp)
			return err
		}
		if !strings.EqualFold(got, strings.TrimSpace(wantSHA)) {
			_ = os.Remove(tmp)
			return fmt.Errorf("sha256 mismatch: got %s want %s", got, wantSHA)
		}
	}
	if GOOS() != "windows" {
		_ = os.Chmod(tmp, 0o755)
	}
	return os.Rename(tmp, dest)
}

func (m *Manifest) Platform(goos, goarch string) (ManifestPlatform, bool) {
	if m == nil {
		return ManifestPlatform{}, false
	}
	p, ok := m.Assets[goos+"-"+goarch]
	return p, ok
}

func (c *Client) ResolveCoreAsset(m *Manifest, goos, goarch string) (name, url, sha string, size int64, err error) {
	if m == nil {
		return "", "", "", 0, errors.New("nil manifest")
	}
	ver := NormalizeVersion(m.Version)
	plat, ok := m.Platform(goos, goarch)
	if ok && strings.TrimSpace(plat.Core) != "" {
		name = plat.Core
		sha = plat.SHA256["core"]
		size = plat.Size["core"]
		url = AssetDownloadURL(c.Repo, ver, name)
		return name, url, sha, size, nil
	}
	// Fallback: deterministic name without serial (may not exist for serial-named assets) then with no serial.
	name = CoreAssetName(ver, m.Serial, goos, goarch)
	url = AssetDownloadURL(c.Repo, ver, name)
	return name, url, "", 0, nil
}

func (c *Client) ResolveUpdaterAsset(m *Manifest, goos, goarch string) (name, url, sha string, size int64, err error) {
	ver := NormalizeVersion(m.Version)
	if m != nil {
		if plat, ok := m.Platform(goos, goarch); ok && strings.TrimSpace(plat.Updater) != "" {
			name = plat.Updater
			sha = plat.SHA256["updater"]
			size = plat.Size["updater"]
			return name, AssetDownloadURL(c.Repo, ver, name), sha, size, nil
		}
	}
	name = UpdaterAssetName(goos, goarch)
	// updater may be unversioned name in release assets
	tag := ver
	if tag == "" {
		tag = "latest"
	}
	return name, AssetDownloadURL(c.Repo, tag, name), "", 0, nil
}
