package memory_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/frankxiong/sc-search/internal/memory"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	t.Setenv("SC_SEARCH_OVERLAY", filepath.Join(t.TempDir(), "no-overlay.json.gz"))
	return testfixture.New(t)
}

func writeAliases(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUserAliasesHotReloadAndHighestPriority(t *testing.T) {
	conn := testDB(t)
	path := filepath.Join(t.TempDir(), "user_aliases.json")
	t.Setenv("SC_SEARCH_USER_ALIASES", path)
	memory.ResetUserAliasesCache()
	t.Cleanup(memory.ResetUserAliasesCache)
	writeAliases(t, path, `[{"alias":"大北极星","target":"Anvil Carrack","kind":"ship","lang":"zh"}]`)

	rows, err := query.ResolveNameByKinds(conn, "大北极星", []string{"ship"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0]["canonical_name"] != "Anvil Carrack" {
		t.Fatalf("user alias rows=%#v", rows)
	}
	if rows[0]["match_source"] != "user_alias" {
		t.Fatalf("match_source=%v want user_alias", rows[0]["match_source"])
	}

	// Rewrite without restarting: the mtime-triggered cache must pick it up.
	writeAliases(t, path, `[{"alias":"大北极星","target":"Aegis Gladius","kind":"ship","lang":"zh"}]`)
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	rows, err = query.ResolveNameByKinds(conn, "大北极星", []string{"ship"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0]["canonical_name"] != "Aegis Gladius" {
		t.Fatalf("hot reload rows=%#v want Aegis Gladius", rows)
	}
}

func TestRememberAliasRejectsUnknownTarget(t *testing.T) {
	conn := testDB(t)
	path := filepath.Join(t.TempDir(), "user_aliases.json")
	t.Setenv("SC_SEARCH_USER_ALIASES", path)
	memory.ResetUserAliasesCache()
	t.Cleanup(memory.ResetUserAliasesCache)

	_, err := memory.RememberAlias(memory.DBValidator(conn), "幽灵船", "No Such Ship", "ship", "zh")
	if err == nil {
		t.Fatal("unknown target must be rejected")
	}
	if !errors.Is(err, memory.ErrTargetNotFound) {
		t.Fatalf("error=%v want ErrTargetNotFound", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		raw, _ := os.ReadFile(path)
		t.Fatalf("dirty alias written: %s", raw)
	}
}

func TestConcurrentAliasWritesKeepJSONValid(t *testing.T) {
	_ = testDB(t)
	path := filepath.Join(t.TempDir(), "user_aliases.json")
	t.Setenv("SC_SEARCH_USER_ALIASES", path)
	memory.ResetUserAliasesCache()
	t.Cleanup(memory.ResetUserAliasesCache)

	const writers = 20
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := 0; i < writers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := memory.AppendAlias(fmt.Sprintf("俗称%02d", i), "Anvil Carrack", "ship", "zh"); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent append: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries []memory.UserAlias
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("corrupt JSON after concurrent writes: %v\n%s", err, raw)
	}
	if len(entries) != writers {
		t.Fatalf("entries=%d want %d", len(entries), writers)
	}
	if got := memory.MatchUserAliases("俗称07", []string{"ship"}); len(got) == 0 {
		t.Fatalf("hot cache lost a concurrent write: %s", raw)
	}
}

func TestAppendTipSanitizesAndAppendsSection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "TIPS.md")
	t.Setenv("SC_SEARCH_TIPS", path)
	got, err := memory.AppendTip("标题\n# 注入", "内容\t带控制\x00字符")
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("path=%q want %q", got, path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "### 标题 # 注入 (") {
		t.Fatalf("title formatting: %s", text)
	}
	if !strings.Contains(text, "- 内容 带控制字符") {
		t.Fatalf("body sanitization: %s", text)
	}
	if strings.Contains(text, "\n# 注入") {
		t.Fatalf("heading injection was not neutralised: %s", text)
	}
}
