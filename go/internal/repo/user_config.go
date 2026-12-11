package repo

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// EnvConfig overrides the global config path (tests and portable installs).
const EnvConfig = "SC_SEARCH_CONFIG"

// UserConfig is contract D: the cross-platform global anchor written by
// `sc-search install` and reused by the MCP/CLI/HTTP entrypoints.
type UserConfig struct {
	BinPath         string `json:"bin_path,omitempty"`
	DBPath          string `json:"db_path,omitempty"`
	TipsPath        string `json:"tips_path,omitempty"`
	UserAliasesPath string `json:"user_aliases_path,omitempty"`
	UpdatedAt       string `json:"updated_at,omitempty"`
}

// UserConfigPath returns the global config path:
//   - SC_SEARCH_CONFIG when set;
//   - %APPDATA%\sc-search\config.json on Windows;
//   - $XDG_CONFIG_HOME/sc-search/config.json, else ~/.config/sc-search/config.json.
func UserConfigPath() string {
	if p := strings.TrimSpace(os.Getenv(EnvConfig)); p != "" {
		return expandHome(p)
	}
	if runtime.GOOS == "windows" {
		if dir := strings.TrimSpace(os.Getenv("APPDATA")); dir != "" {
			return filepath.Join(dir, "sc-search", "config.json")
		}
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "AppData", "Roaming", "sc-search", "config.json")
		}
		return ""
	}
	if dir := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); dir != "" {
		return filepath.Join(dir, "sc-search", "config.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "sc-search", "config.json")
}

// LoadUserConfig reads the global config. A missing file is an error wrapping
// os.ErrNotExist; malformed JSON is returned as a normal error so doctor can
// report it while MCP startup degrades to the next fallback.
func LoadUserConfig() (UserConfig, error) {
	return LoadUserConfigAt(UserConfigPath())
}

// LoadUserConfigAt reads an explicit config path.
func LoadUserConfigAt(path string) (UserConfig, error) {
	var cfg UserConfig
	if path == "" {
		return cfg, fmt.Errorf("config: cannot resolve user config path: %w", os.ErrNotExist)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return UserConfig{}, fmt.Errorf("config %s: %w", path, err)
	}
	cfg.BinPath = strings.TrimSpace(cfg.BinPath)
	cfg.DBPath = strings.TrimSpace(cfg.DBPath)
	cfg.TipsPath = strings.TrimSpace(cfg.TipsPath)
	cfg.UserAliasesPath = strings.TrimSpace(cfg.UserAliasesPath)
	return cfg, nil
}

// SaveUserConfig atomically writes the global config, stamping updated_at.
func SaveUserConfig(cfg UserConfig) error {
	return WriteUserConfig(UserConfigPath(), cfg)
}

// WriteUserConfig atomically writes cfg to an explicit path.
func WriteUserConfig(path string, cfg UserConfig) error {
	if path == "" {
		return fmt.Errorf("config: cannot resolve user config path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ResolveDBPath applies contract D priority: SC_SEARCH_DB, the binary-adjacent
// release layout, then the global config db_path. It returns "" when nothing
// resolves so callers can emit a helpful error.
func ResolveDBPath(repoRoot string) string {
	if p := strings.TrimSpace(os.Getenv("SC_SEARCH_DB")); p != "" {
		return expandHome(p)
	}
	if repoRoot != "" {
		cand := filepath.Join(repoRoot, "data", "sc_knowledge.sqlite")
		if fileExists(cand) {
			return cand
		}
	}
	if cfg, err := LoadUserConfig(); err == nil && cfg.DBPath != "" && fileExists(cfg.DBPath) {
		return cfg.DBPath
	}
	if repoRoot != "" {
		return filepath.Join(repoRoot, "data", "sc_knowledge.sqlite")
	}
	return ""
}

// ResolveDBPathFor is like ResolveDBPath but also accepts an explicit override
// (used by CLI --db flags and doctor options).
func ResolveDBPathFor(repoRoot, explicit string) string {
	if p := strings.TrimSpace(explicit); p != "" {
		return expandHome(p)
	}
	return ResolveDBPath(repoRoot)
}

func expandHome(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}
