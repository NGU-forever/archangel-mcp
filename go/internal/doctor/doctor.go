// Package doctor implements `sc-search install` and `sc-search doctor`.
package doctor

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/db"
	"github.com/frankxiong/sc-search/internal/repo"
	scversion "github.com/frankxiong/sc-search/internal/version"
)

// Check status values.
const (
	StatusOK   = "OK"
	StatusWarn = "WARN"
	StatusFail = "FAIL"
)

// Check is one line of the local environment report.
type Check struct {
	Name   string         `json:"name"`
	Status string         `json:"status"`
	Detail string         `json:"detail"`
	Fix    string         `json:"fix,omitempty"`
	Data   map[string]any `json:"data,omitempty"`
}

// Report is the machine-readable doctor result (doctor --json).
type Report struct {
	OK          bool    `json:"ok"`
	Version     string  `json:"version"`
	OS          string  `json:"os"`
	Arch        string  `json:"arch"`
	ConfigPath  string  `json:"config_path"`
	DBPath      string  `json:"db_path,omitempty"`
	BinaryPath  string  `json:"binary_path,omitempty"`
	GeneratedAt string  `json:"generated_at"`
	Checks      []Check `json:"checks"`
}

// Options lets the CLI and tests pin every path that doctor inspects.
type Options struct {
	Version    string
	Root       string
	DBPath     string
	ConfigPath string
	HomeDir    string
	WorkDir    string
	BinaryPath string
}

type env struct {
	opts   Options
	config repo.UserConfig
	cfgOK  bool
	cfgErr error
	conn   *sql.DB
}

// Run performs all five checks. A missing optional layer is WARN, never FAIL;
// only a broken binary/config/DB/private-memory path fails the report.
func Run(ctx context.Context, opts Options) Report {
	if opts.Version == "" {
		opts.Version = scversion.Version
	}
	if opts.HomeDir == "" {
		opts.HomeDir, _ = os.UserHomeDir()
	}
	if opts.WorkDir == "" {
		opts.WorkDir, _ = os.Getwd()
	}
	if opts.ConfigPath == "" {
		opts.ConfigPath = repo.UserConfigPath()
	}
	if opts.BinaryPath == "" {
		opts.BinaryPath, _ = os.Executable()
	}
	e := &env{opts: opts}
	if cfg, err := repo.LoadUserConfigAt(opts.ConfigPath); err == nil {
		e.config, e.cfgOK = cfg, true
	} else if !os.IsNotExist(err) {
		e.cfgErr = err
	}
	if opts.DBPath == "" {
		opts.DBPath = repo.ResolveDBPath(opts.Root)
		if !fileExists(opts.DBPath) && e.cfgOK && e.config.DBPath != "" && fileExists(e.config.DBPath) {
			opts.DBPath = e.config.DBPath
		}
	}
	opts.DBPath = repo.ResolveDBPathFor(opts.Root, opts.DBPath)
	e.opts = opts
	if opts.DBPath != "" {
		if conn, err := db.OpenReadOnly(opts.DBPath); err == nil {
			e.conn = conn
			defer conn.Close()
		}
	}

	report := Report{
		OK:          true,
		Version:     opts.Version,
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		ConfigPath:  opts.ConfigPath,
		DBPath:      opts.DBPath,
		BinaryPath:  opts.BinaryPath,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
	}
	report.Checks = []Check{
		checkBinaryConfig(e),
		checkKnowledgeDB(e),
		checkFreshness(ctx, e),
		checkPrivateMemory(e),
		checkHostConflict(e),
	}
	for _, c := range report.Checks {
		if c.Status == StatusFail {
			report.OK = false
		}
	}
	return report
}

// Print writes the human-readable report. It is CLI output, never MCP stdout.
func Print(r Report) {
	for _, c := range r.Checks {
		fmt.Printf("[%s] %s: %s\n", c.Status, c.Name, c.Detail)
		if c.Fix != "" && c.Status != StatusOK {
			fmt.Printf("       fix: %s\n", c.Fix)
		}
	}
	if r.OK {
		fmt.Println("\n环境检查通过（WARN 项为可选增强或建议修复）。")
		return
	}
	fmt.Println("\n环境检查发现 FAIL 项，请按上面的 fix 处理。")
}

func firstExisting(paths ...string) string {
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func expandHome(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}
