package doctor

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/frankxiong/sc-search/internal/db"
	"github.com/frankxiong/sc-search/internal/repo"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func fixtureDB(t *testing.T) string {
	t.Helper()
	conn := testfixture.New(t)
	var path string
	if err := conn.QueryRow(`SELECT file FROM pragma_database_list WHERE name='main'`).Scan(&path); err != nil {
		t.Fatalf("fixture path: %v", err)
	}
	return path
}

func writeJSONFile(t *testing.T, path string, value any) {
	t.Helper()
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestConfigFallbackLocatesDBFromOtherDirectory(t *testing.T) {
	dbPath := fixtureDB(t)
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config", "config.json")
	if err := repo.WriteUserConfig(configPath, repo.UserConfig{
		BinPath: os.Args[0], DBPath: dbPath,
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SC_SEARCH_CONFIG", configPath)
	t.Setenv("SC_SEARCH_DB", "")
	t.Chdir(t.TempDir())

	conn, err := db.Open("")
	if err != nil {
		t.Fatalf("db.Open with config fallback: %v", err)
	}
	defer conn.Close()
	var n int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM entities`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("entities=%d err=%v", n, err)
	}
	if got := dbPathForTest(t); got != dbPath {
		t.Fatalf("ResolveDBPath=%q want %q", got, dbPath)
	}
	emptyRoot := t.TempDir()
	conn2, err := db.Open(emptyRoot)
	if err != nil {
		t.Fatalf("db.Open with root but no adjacent data must use config: %v", err)
	}
	_ = conn2.Close()
}

func dbPathForTest(t *testing.T) string {
	t.Helper()
	return repo.ResolveDBPath("")
}

func TestDoctorReportsCorruptAliasesWithLine(t *testing.T) {
	dbPath := fixtureDB(t)
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.json")
	aliasesPath := filepath.Join(tmp, "user_aliases.json")
	raw := "{\n  \"Carrack\": [\"卡拉克\"],\n  \"Polaris\":\n}\n"
	if err := os.WriteFile(aliasesPath, []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := repo.WriteUserConfig(configPath, repo.UserConfig{
		BinPath: os.Args[0], DBPath: dbPath, UserAliasesPath: aliasesPath,
	}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SC_SEARCH_CONFIG", configPath)
	t.Setenv("SC_SEARCH_DB", "")
	t.Setenv("SC_SEARCH_TIPS", "")

	report := Run(context.Background(), Options{
		Root: "", DBPath: dbPath, ConfigPath: configPath,
		HomeDir: tmp, WorkDir: tmp,
	})
	if len(report.Checks) != 5 {
		t.Fatalf("checks=%d want 5", len(report.Checks))
	}
	memory := findCheck(t, report, "Private Memory")
	if memory.Status != StatusFail {
		t.Fatalf("private memory status=%s detail=%s", memory.Status, memory.Detail)
	}
	if !strings.Contains(memory.Detail, "user_aliases.json") || !strings.Contains(memory.Detail, "第 4 行") {
		t.Fatalf("expected JSON line 4 in detail: %s", memory.Detail)
	}
	binary := findCheck(t, report, "Binary & Config")
	if binary.Status != StatusOK {
		t.Fatalf("binary/config status=%s detail=%s", binary.Status, binary.Detail)
	}
}

func TestDoctorDetectsZombieMCPEntry(t *testing.T) {
	dbPath := fixtureDB(t)
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.json")
	if err := repo.WriteUserConfig(configPath, repo.UserConfig{BinPath: os.Args[0], DBPath: dbPath}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SC_SEARCH_CONFIG", configPath)
	t.Setenv("SC_SEARCH_DB", "")
	t.Setenv("SC_SEARCH_TIPS", "")
	t.Setenv("SC_SEARCH_USER_ALIASES", "")
	hostConfig := filepath.Join(tmp, ".mcp.json")
	writeJSONFile(t, hostConfig, map[string]any{
		"mcpServers": map[string]any{
			"sc-search": map[string]any{
				"command": "/definitely/deleted/sc-search",
				"env":     map[string]any{"SC_SEARCH_DB": "/definitely/deleted/sc_knowledge.sqlite"},
			},
		},
	})
	report := Run(context.Background(), Options{
		Root: "", DBPath: dbPath, ConfigPath: configPath,
		HomeDir: tmp, WorkDir: tmp,
	})
	host := findCheck(t, report, "Host Conflict Check")
	if host.Status != StatusFail {
		t.Fatalf("host status=%s detail=%s", host.Status, host.Detail)
	}
	if !strings.Contains(host.Detail, "已删除路径") {
		t.Fatalf("expected zombie path detail: %s", host.Detail)
	}
	if report.OK {
		t.Fatal("report.OK must be false with a FAIL check")
	}
}

func TestInstallWritesConfigAndSymlink(t *testing.T) {
	dbPath := fixtureDB(t)
	tmp := t.TempDir()
	t.Setenv("PATH", "")
	report, err := Install(InstallOptions{
		Root: "", BinPath: os.Args[0], DBPath: dbPath,
		ConfigPath: filepath.Join(tmp, "config", "config.json"), HomeDir: tmp,
	})
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	cfg, err := repo.LoadUserConfigAt(report.ConfigPath)
	if err != nil {
		t.Fatalf("load written config: %v", err)
	}
	if cfg.BinPath != os.Args[0] || cfg.DBPath != dbPath {
		t.Fatalf("config=%+v", cfg)
	}
	if cfg.UpdatedAt == "" {
		t.Fatal("updated_at was not stamped")
	}
	if runtime.GOOS == "windows" {
		if report.PathHint == "" {
			t.Fatal("windows install must print a PATH hint")
		}
		return
	}
	if report.SymlinkPath == "" || !report.SymlinkCreated {
		t.Fatalf("symlink report=%+v", report)
	}
	if target, err := os.Readlink(report.SymlinkPath); err != nil || target != os.Args[0] {
		t.Fatalf("symlink target=%q err=%v", target, err)
	}
	if report.PathHint == "" {
		t.Fatal("expected PATH hint when ~/.local/bin is absent from PATH")
	}
}

func TestDoctorWarnsOnMalformedHostConfig(t *testing.T) {
	dbPath := fixtureDB(t)
	tmp := t.TempDir()
	configPath := filepath.Join(tmp, "config.json")
	if err := repo.WriteUserConfig(configPath, repo.UserConfig{BinPath: os.Args[0], DBPath: dbPath}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SC_SEARCH_CONFIG", configPath)
	t.Setenv("SC_SEARCH_DB", "")
	t.Setenv("SC_SEARCH_TIPS", "")
	t.Setenv("SC_SEARCH_USER_ALIASES", "")
	if err := os.WriteFile(filepath.Join(tmp, ".mcp.json"), []byte(`{"mcpServers": {`), 0o644); err != nil {
		t.Fatal(err)
	}
	report := Run(context.Background(), Options{
		Root: "", DBPath: dbPath, ConfigPath: configPath, HomeDir: tmp, WorkDir: tmp,
	})
	host := findCheck(t, report, "Host Conflict Check")
	if host.Status != StatusWarn || !strings.Contains(host.Detail, "JSON 无法解析") {
		t.Fatalf("host status=%s detail=%s", host.Status, host.Detail)
	}
	raw, err := json.Marshal(host.Data)
	if err != nil {
		t.Fatalf("marshal host data: %v", err)
	}
	if strings.Contains(string(raw), "{}") || !strings.Contains(string(raw), ".mcp.json") {
		t.Fatalf("host data files must serialize exported path/label fields: %s", string(raw))
	}
}

func findCheck(t *testing.T, report Report, name string) Check {
	t.Helper()
	for _, check := range report.Checks {
		if check.Name == name {
			return check
		}
	}
	t.Fatalf("check %q not found", name)
	return Check{}
}
