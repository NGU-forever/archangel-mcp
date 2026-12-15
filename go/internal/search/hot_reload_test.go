package search

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/frankxiong/sc-search/internal/memory"
)

// TestMain isolates the test binary from the developer's personal
// user_aliases.json so private aliases never change deterministic expectations.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "sc-search-test-aliases")
	if err == nil {
		_ = os.Setenv("SC_SEARCH_USER_ALIASES", filepath.Join(dir, "user_aliases.json"))
		memory.ResetUserAliasesCache()
		code := m.Run()
		memory.ResetUserAliasesCache()
		_ = os.RemoveAll(dir)
		os.Exit(code)
	}
	os.Exit(m.Run())
}

const minimalSchema = `
CREATE TABLE entities (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL,
  canonical_key TEXT NOT NULL DEFAULT '',
  canonical_name TEXT NOT NULL,
  display_zh TEXT,
  game_version TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT ''
);
CREATE TABLE aliases (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  entity_id INTEGER NOT NULL,
  alias TEXT NOT NULL,
  lang TEXT NOT NULL,
  source TEXT NOT NULL DEFAULT '',
  is_ambiguous INTEGER NOT NULL DEFAULT 0
);
`

func openTestDB(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		Invalidate(db)
		_ = db.Close()
	})
	if _, err := db.Exec(minimalSchema); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Anvil Carrack", "Aegis Gladius"} {
		if _, err := db.Exec(`
			INSERT INTO entities (kind, canonical_key, canonical_name, display_zh, game_version, updated_at)
			VALUES ('ship', ?, ?, '', 'test', '2026-01-01')
		`, NormalizeName(name), name); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func openFileDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fixture.sqlite")
	return openTestDB(t, path), path
}

func instantReload(t *testing.T) {
	t.Helper()
	old := reloadCheckInterval
	reloadCheckInterval = 0
	t.Cleanup(func() { reloadCheckInterval = old })
}

func bumpMtime(t *testing.T, path string, when time.Time) {
	t.Helper()
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func writeUserAliasesFile(path, body string, stamp time.Time) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	return os.Chtimes(path, stamp, stamp)
}

func writeUserAliases(t *testing.T, path, body string, stamp time.Time) {
	t.Helper()
	if err := writeUserAliasesFile(path, body, stamp); err != nil {
		t.Fatal(err)
	}
}

func setupPrivateAliasFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "user_aliases.json")
	t.Setenv("SC_SEARCH_USER_ALIASES", path)
	memory.ResetUserAliasesCache()
	t.Cleanup(memory.ResetUserAliasesCache)
	return path
}

func TestForDBHotReloadsFileBackedDB(t *testing.T) {
	db, dbPath := openFileDB(t)
	instantReload(t)
	setupPrivateAliasFile(t)

	idx := ForDB(db)
	if hits := idx.ResolveExact("热加载别名", []string{"ship"}); len(hits) != 0 {
		t.Fatalf("unexpected pre-existing alias hits: %+v", hits)
	}

	res, err := db.Exec(`
		INSERT INTO entities (kind, canonical_key, canonical_name, display_zh, game_version, updated_at)
		VALUES ('ship', 'hotreloadedship', 'Hot Reloaded Ship', '热加载船', 'test', '2026-01-01')
	`)
	if err != nil {
		t.Fatal(err)
	}
	newID, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(
		`INSERT INTO aliases (entity_id, alias, lang, source) VALUES (?, '热加载别名', 'zh', 'test')`, newID,
	); err != nil {
		t.Fatal(err)
	}
	bumpMtime(t, dbPath, time.Now().Add(2*time.Second))

	reloaded := ForDB(db)
	if reloaded == idx {
		t.Fatal("expected ForDB to rebuild after db file changed")
	}
	hits := reloaded.ResolveExact("热加载别名", []string{"ship"})
	if len(hits) == 0 || hits[0].EntityID != newID || hits[0].CanonicalName != "Hot Reloaded Ship" {
		t.Fatalf("hot reload hits=%+v want entity %d Hot Reloaded Ship", hits, newID)
	}
}

func TestForDBHotReloadsUserAliasesFile(t *testing.T) {
	db, _ := openFileDB(t)
	instantReload(t)
	path := setupPrivateAliasFile(t)

	idx := ForDB(db)
	if hits := idx.ResolveExact("大北极星", []string{"ship"}); len(hits) != 0 {
		t.Fatalf("unexpected alias before file existed: %+v", hits)
	}

	writeUserAliases(t, path,
		`[{"alias":"大北极星","target":"Anvil Carrack","kind":"ship","lang":"zh"}]`,
		time.Now().Add(2*time.Second))
	reloaded := ForDB(db)
	if reloaded == idx {
		t.Fatal("expected ForDB to rebuild after user_aliases.json appeared")
	}
	hits := reloaded.ResolveExact("大北极星", []string{"ship"})
	if len(hits) == 0 || hits[0].CanonicalName != "Anvil Carrack" ||
		hits[0].MatchedAlias != "大北极星" || hits[0].MatchedLang != "zh" {
		t.Fatalf("private alias hits=%+v want Anvil Carrack", hits)
	}

	writeUserAliases(t, path,
		`[{"alias":"大北极星","target":"Aegis Gladius","kind":"ship","lang":"zh"}]`,
		time.Now().Add(4*time.Second))
	retargeted := ForDB(db)
	hits = retargeted.ResolveExact("大北极星", []string{"ship"})
	if len(hits) == 0 || hits[0].CanonicalName != "Aegis Gladius" {
		t.Fatalf("retargeted private alias hits=%+v want Aegis Gladius", hits)
	}
}

func TestForDBMemoryDBReturnsStablePointer(t *testing.T) {
	db := openTestDB(t, ":memory:")
	instantReload(t)
	path := setupPrivateAliasFile(t)

	idx1 := ForDB(db)
	if mainDBPath(db) != "" {
		t.Fatal("expected empty main file path for :memory: db")
	}
	idx2 := ForDB(db)
	writeUserAliases(t, path,
		`[{"alias":"大北极星","target":"Anvil Carrack","kind":"ship","lang":"zh"}]`,
		time.Now().Add(2*time.Second))
	idx3 := ForDB(db)
	if idx1 != idx2 || idx2 != idx3 {
		t.Fatal("memory db must keep returning the same *Index pointer")
	}
}

func TestForDBConcurrentReadsDuringUserAliasUpdates(t *testing.T) {
	db, _ := openFileDB(t)
	instantReload(t)
	path := setupPrivateAliasFile(t)

	base := time.Now().Add(2 * time.Second)
	body := func(target string) string {
		return fmt.Sprintf(`[{"alias":"大北极星","target":%q,"kind":"ship","lang":"zh"}]`, target)
	}
	writeUserAliases(t, path, body("Anvil Carrack"), base)
	if ForDB(db) == nil {
		t.Fatal("initial ForDB returned nil")
	}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	errCh := make(chan error, 1)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				idx := ForDB(db)
				_ = idx.Resolve("大北极星", []string{"ship"})
				_ = idx.ResolveExact("Anvil Carrack", []string{"ship"})
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(stop)
		targets := []string{"Anvil Carrack", "Aegis Gladius"}
		for i := 0; i < 30; i++ {
			stamp := base.Add(time.Duration(i+1) * time.Millisecond)
			if err := writeUserAliasesFile(path, body(targets[i%2]), stamp); err != nil {
				select {
				case errCh <- err:
				default:
				}
				return
			}
		}
	}()
	wg.Wait()
	select {
	case err := <-errCh:
		t.Fatal(err)
	default:
	}
}
