package overlay

import (
	"os"
	"path/filepath"
	"strings"
)

// ResolveDataDir returns the directory that owns the mutable data layer:
// SC_SEARCH_DATA_DIR, then the SC_SEARCH_DB directory, then a checkout's
// data/ directory. It never creates anything.
func ResolveDataDir() string {
	if dir := strings.TrimSpace(os.Getenv("SC_SEARCH_DATA_DIR")); dir != "" {
		return dir
	}
	if dbPath := strings.TrimSpace(os.Getenv("SC_SEARCH_DB")); dbPath != "" {
		return filepath.Dir(dbPath)
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	if filepath.Base(wd) == "go" {
		if st, statErr := os.Stat(filepath.Join(filepath.Dir(wd), "data")); statErr == nil && st.IsDir() {
			return filepath.Join(filepath.Dir(wd), "data")
		}
	}
	for _, dir := range []string{wd, filepath.Dir(wd)} {
		if st, statErr := os.Stat(filepath.Join(dir, "data")); statErr == nil && st.IsDir() {
			return filepath.Join(dir, "data")
		}
	}
	// Release zip launched from an arbitrary CWD: <bin>/.. is the package root.
	if bin, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(filepath.Dir(bin)), "data")
		if st, statErr := os.Stat(candidate); statErr == nil && st.IsDir() {
			return candidate
		}
	}
	return ""
}

// ResolveOverlayPath returns the runtime overlay package path (existing or
// not). Empty only when no data directory can be inferred.
func ResolveOverlayPath() string {
	if p := strings.TrimSpace(os.Getenv("SC_SEARCH_OVERLAY")); p != "" {
		return p
	}
	dir := ResolveDataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, OverlayFileName)
}

// ResolveManifestPath is where the last accepted manifest is cached locally.
func ResolveManifestPath() string {
	if p := strings.TrimSpace(os.Getenv("SC_SEARCH_OVERLAY_MANIFEST")); p != "" {
		return p
	}
	dir := ResolveDataDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, LocalManifestFileName)
}

// BaseURL returns the configured overlay base directory, without a trailing
// slash. Trailing "/overlay" duplication is avoided by callers joining names.
func BaseURL() string {
	if v := strings.TrimSpace(os.Getenv("SC_SEARCH_OVERLAY_BASE_URL")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return DefaultBaseURL
}

// ManifestURL returns the configured manifest URL. SC_SEARCH_OVERLAY_MANIFEST_URL
// wins; otherwise the base URL + manifest.json.
func ManifestURL() string {
	if v := strings.TrimSpace(os.Getenv("SC_SEARCH_OVERLAY_MANIFEST_URL")); v != "" {
		return v
	}
	return BaseURL() + "/" + ManifestFileName
}

// NormalizeManifestURL accepts either a full manifest URL or a mirror base
// directory (custom --overlay-url) and returns a manifest URL.
func NormalizeManifestURL(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ManifestURL()
	}
	if strings.HasSuffix(v, ".json") {
		return v
	}
	if strings.HasSuffix(v, OverlayFileName) {
		return strings.TrimSuffix(v, OverlayFileName) + ManifestFileName
	}
	return strings.TrimRight(v, "/") + "/" + ManifestFileName
}
