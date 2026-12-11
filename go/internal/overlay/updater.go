package overlay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxManifestBytes = 1 << 20
	maxDownloadBytes = 64 << 20
)

// UpdateOptions controls one `sc-search update` run.
type UpdateOptions struct {
	// ManifestURL may be a manifest.json URL or a mirror base directory.
	ManifestURL string
	// DataDir is where market_overlay.json.gz is written. Empty = ResolveDataDir().
	DataDir string
	// Client overrides the HTTP client (tests).
	Client *http.Client
}

// UpdateResult summarizes a successful update/no-op.
type UpdateResult struct {
	Status       string `json:"status"`
	GameVersion  string `json:"game_version"`
	GeneratedAt  string `json:"generated_at"`
	RowCount     int    `json:"row_count"`
	SHA256       string `json:"sha256"`
	Path         string `json:"path"`
	ManifestPath string `json:"manifest_path"`
}

// Update fetches the remote manifest, verifies the package digest, and
// atomically replaces the local overlay. A rejected package never touches
// the existing file.
func Update(opts UpdateOptions) (*UpdateResult, error) {
	manifestURL := NormalizeManifestURL(opts.ManifestURL)
	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = ResolveDataDir()
	}
	if dataDir == "" {
		return nil, fmt.Errorf("overlay update: cannot resolve data dir; pass --data-dir or SC_SEARCH_DB")
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	manifestRaw, err := fetchBytes(client, manifestURL, maxManifestBytes, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("overlay update: manifest: %w", err)
	}
	manifest, err := DecodeManifest(manifestRaw)
	if err != nil {
		return nil, err
	}
	localPath := filepath.Join(dataDir, OverlayFileName)
	expected := strings.ToLower(strings.TrimSpace(manifest.SHA256))
	if st, statErr := os.Stat(localPath); statErr == nil && st.Size() <= maxDownloadBytes {
		if data, readErr := os.ReadFile(localPath); readErr == nil && SHA256Hex(data) == expected {
			return &UpdateResult{
				Status: "up-to-date", GameVersion: manifest.GameVersion,
				GeneratedAt: manifest.GeneratedAt, RowCount: manifest.RowCount,
				SHA256: expected, Path: localPath,
				ManifestPath: filepath.Join(dataDir, LocalManifestFileName),
			}, nil
		}
	}
	packageURL, err := resolveURL(manifestURL, manifest.URL)
	if err != nil {
		return nil, fmt.Errorf("overlay update: package url: %w", err)
	}
	data, err := fetchBytes(client, packageURL, maxDownloadBytes, 60*time.Second)
	if err != nil {
		return nil, fmt.Errorf("overlay update: download: %w", err)
	}
	if got := SHA256Hex(data); got != expected {
		return nil, fmt.Errorf("overlay update: sha256 mismatch (got %s want %s)", got, expected)
	}
	ov, err := UnmarshalOverlay(data)
	if err != nil {
		return nil, err
	}
	if manifest.RowCount > 0 && manifest.RowCount != ov.RowCount() {
		return nil, fmt.Errorf("overlay update: row_count mismatch (manifest %d package %d)", manifest.RowCount, ov.RowCount())
	}
	if strings.TrimSpace(manifest.GameVersion) != strings.TrimSpace(ov.GameVersion) {
		return nil, fmt.Errorf("overlay update: game_version mismatch (manifest %q package %q)", manifest.GameVersion, ov.GameVersion)
	}
	if err := atomicWrite(localPath, data, 0o644); err != nil {
		return nil, fmt.Errorf("overlay update: write: %w", err)
	}
	manifestPath := filepath.Join(dataDir, LocalManifestFileName)
	if err := atomicWrite(manifestPath, append(manifestRaw, '\n'), 0o644); err != nil {
		return nil, fmt.Errorf("overlay update: cache manifest: %w", err)
	}
	ResetCache()
	return &UpdateResult{
		Status: "updated", GameVersion: manifest.GameVersion,
		GeneratedAt: manifest.GeneratedAt, RowCount: manifest.RowCount,
		SHA256: expected, Path: localPath, ManifestPath: manifestPath,
	}, nil
}

func fetchBytes(client *http.Client, rawURL string, limit int64, timeout time.Duration) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "SC_Search-overlay-updater/1.0")
	req.Header.Set("Accept", "application/json, application/gzip, */*")
	ctx, cancel := context.WithTimeout(req.Context(), timeout)
	defer cancel()
	resp, err := client.Do(req.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes", limit)
	}
	return data, nil
}

func resolveURL(base, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("empty url")
	}
	u, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	if u.IsAbs() {
		return u.String(), nil
	}
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	return b.ResolveReference(u).String(), nil
}

// LocalSHA256 returns the digest of the installed package, or "" when absent.
func LocalSHA256(dataDir string) string {
	path := filepath.Join(dataDir, OverlayFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return SHA256Hex(data)
}

// MarshalManifest is a small helper for callers that cache a manifest.
func MarshalManifest(m *Manifest) ([]byte, error) {
	return json.MarshalIndent(m, "", "  ")
}
