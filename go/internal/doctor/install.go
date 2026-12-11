package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/frankxiong/sc-search/internal/repo"
	scversion "github.com/frankxiong/sc-search/internal/version"
)

// InstallOptions pins paths for `sc-search install` and its tests.
type InstallOptions struct {
	Version    string
	Root       string
	BinPath    string
	DBPath     string
	ConfigPath string
	HomeDir    string
	NoSymlink  bool
}

// InstallReport is the machine-readable result of `sc-search install --json`.
type InstallReport struct {
	OK              bool     `json:"ok"`
	Version         string   `json:"version"`
	ConfigPath      string   `json:"config_path"`
	BinPath         string   `json:"bin_path"`
	DBPath          string   `json:"db_path"`
	TipsPath        string   `json:"tips_path,omitempty"`
	UserAliasesPath string   `json:"user_aliases_path,omitempty"`
	SymlinkPath     string   `json:"symlink_path,omitempty"`
	SymlinkCreated  bool     `json:"symlink_created"`
	PathHint        string   `json:"path_hint,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
}

// Install writes the global config anchor and registers a user-level entry.
func Install(opts InstallOptions) (InstallReport, error) {
	if opts.Version == "" {
		opts.Version = scversion.Version
	}
	if opts.BinPath == "" {
		exe, err := os.Executable()
		if err != nil {
			return InstallReport{}, fmt.Errorf("resolve executable: %w", err)
		}
		opts.BinPath = exe
	}
	if opts.HomeDir == "" {
		opts.HomeDir, _ = os.UserHomeDir()
	}
	if opts.ConfigPath == "" {
		opts.ConfigPath = repo.UserConfigPath()
	}
	dbPath := repo.ResolveDBPathFor(opts.Root, opts.DBPath)
	if dbPath == "" || !fileExists(dbPath) {
		return InstallReport{}, fmt.Errorf("database not found (use --db): %q", dbPath)
	}
	report := InstallReport{
		OK: true, Version: opts.Version, ConfigPath: opts.ConfigPath,
		BinPath: opts.BinPath, DBPath: dbPath,
	}
	cfg := repo.UserConfig{BinPath: opts.BinPath, DBPath: dbPath}
	cfg.TipsPath = firstExisting(
		filepath.Join(filepath.Dir(dbPath), "TIPS.md"),
		filepath.Join(filepath.Dir(filepath.Dir(dbPath)), "TIPS.md"),
	)
	cfg.UserAliasesPath = firstExisting(
		filepath.Join(filepath.Dir(dbPath), "user_aliases.json"),
		filepath.Join(filepath.Dir(filepath.Dir(dbPath)), "user_aliases.json"),
	)
	report.TipsPath, report.UserAliasesPath = cfg.TipsPath, cfg.UserAliasesPath
	if err := repo.WriteUserConfig(opts.ConfigPath, cfg); err != nil {
		return report, fmt.Errorf("write config: %w", err)
	}
	if runtime.GOOS == "windows" || opts.NoSymlink {
		report.PathHint = windowsPathHint(opts.BinPath)
		return report, nil
	}
	report.SymlinkPath = filepath.Join(opts.HomeDir, ".local", "bin", "sc-search")
	created, warning := ensureSymlink(report.SymlinkPath, opts.BinPath)
	report.SymlinkCreated = created
	if warning != "" {
		report.Warnings = append(report.Warnings, warning)
	}
	if !pathContains(filepath.Dir(report.SymlinkPath)) {
		report.PathHint = fmt.Sprintf("export PATH=\"%s:$PATH\"   # 追加到 ~/.zshrc / ~/.bashrc", filepath.Dir(report.SymlinkPath))
	}
	return report, nil
}

func ensureSymlink(link, target string) (bool, string) {
	if samePath(link, target) {
		return false, ""
	}
	if st, err := os.Lstat(link); err == nil {
		if st.Mode()&os.ModeSymlink == 0 {
			return false, fmt.Sprintf("%s 已存在且不是软链，未覆盖；请手动处理", link)
		}
		if resolved, err := filepath.EvalSymlinks(link); err == nil && samePath(resolved, target) {
			return false, ""
		}
		if err := os.Remove(link); err != nil {
			return false, fmt.Sprintf("无法替换旧软链 %s: %v", link, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return false, fmt.Sprintf("无法创建 %s: %v", filepath.Dir(link), err)
	}
	if err := os.Symlink(target, link); err != nil {
		return false, fmt.Sprintf("无法创建软链 %s: %v", link, err)
	}
	return true, ""
}

func samePath(a, b string) bool {
	aa, errA := filepath.Abs(a)
	bb, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return aa == bb
}

func windowsPathHint(binPath string) string {
	dir := filepath.Dir(binPath)
	return fmt.Sprintf("把 %s 加入用户 PATH：setx PATH \"%%PATH%%;%s\"（新开终端生效）", dir, dir)
}

func pathContains(dir string) bool {
	for _, part := range filepath.SplitList(os.Getenv("PATH")) {
		if samePath(part, dir) {
			return true
		}
	}
	return false
}
