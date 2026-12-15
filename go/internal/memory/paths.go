// Package memory owns the user-private layer: personal ship/commodity aliases
// and TIPS.md notes. Nothing here is ever written into the public SQLite DB or
// shipped in a Release zip.
package memory

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// ConfigDir returns the per-user sc-search config directory.
func ConfigDir() string {
	if dir := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); dir != "" {
		return filepath.Join(dir, "sc-search")
	}
	if runtime.GOOS == "windows" {
		if appdata := strings.TrimSpace(os.Getenv("APPDATA")); appdata != "" {
			return filepath.Join(appdata, "sc-search")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "sc-search")
}

// ResolveUserAliasesPath implements contract D: explicit env, then existing
// user config, then the release/data layout next to SC_SEARCH_DB, then the
// user config path (the default write target).
func ResolveUserAliasesPath() string {
	return resolvePrivate("SC_SEARCH_USER_ALIASES", "user_aliases.json")
}

// ResolveTipsPath is the same precedence for the private TIPS.md file.
func ResolveTipsPath() string {
	return resolvePrivate("SC_SEARCH_TIPS", "TIPS.md")
}

// ResolveUserSourcesPath locates the user's private SOURCES.md without falling
// back to the repository's public SOURCES.md.
func ResolveUserSourcesPath() string {
	if p := strings.TrimSpace(os.Getenv("SC_SEARCH_USER_SOURCES")); p != "" {
		return p
	}
	if dir := ConfigDir(); dir != "" {
		return filepath.Join(dir, "SOURCES.md")
	}
	return ""
}

func resolvePrivate(envVar, name string) string {
	if p := strings.TrimSpace(os.Getenv(envVar)); p != "" {
		return p
	}
	cfg := ""
	if dir := ConfigDir(); dir != "" {
		cfg = filepath.Join(dir, name)
		if isRegularFile(cfg) {
			return cfg
		}
	}
	for _, cand := range dataLayoutCandidates(name) {
		if isRegularFile(cand) {
			return cand
		}
	}
	if cfg != "" {
		return cfg
	}
	if cands := dataLayoutCandidates(name); len(cands) > 0 {
		return cands[0]
	}
	return ""
}

func dataLayoutCandidates(name string) []string {
	if dbPath := strings.TrimSpace(os.Getenv("SC_SEARCH_DB")); dbPath != "" {
		dataDir := filepath.Dir(dbPath)
		return []string{
			filepath.Join(dataDir, name),
			filepath.Join(filepath.Dir(dataDir), name),
		}
	}
	out := []string{}
	if wd, err := os.Getwd(); err == nil {
		for _, dir := range []string{wd, filepath.Dir(wd)} {
			out = append(out, filepath.Join(dir, name))
		}
	}
	if bin, err := os.Executable(); err == nil {
		out = append(out, filepath.Join(filepath.Dir(filepath.Dir(bin)), name))
	}
	return out
}

func isRegularFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
