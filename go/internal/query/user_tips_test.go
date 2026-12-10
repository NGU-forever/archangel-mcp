package query_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/frankxiong/sc-search/internal/query"
)

const sampleTips = `# 星际公民实战技巧

## 卡拉克（Carrack）改装
优先升级护盾与量子引擎，保证远航生存。

### 导弹顺序
先换导弹架并装填导弹，再改主武器与护盾，最后统一保存。

## Bit Zero 33k 偷船
目标飞船停在机库内部，不要直接开出机库，避免 Despawn。
`

func writeTips(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveUserTipsPathPrecedence(t *testing.T) {
	query.ResetTipsCache()
	dir := t.TempDir()
	explicit := filepath.Join(dir, "custom-tips.md")
	t.Setenv("SC_SEARCH_TIPS", explicit)
	t.Setenv("SC_SEARCH_DB", filepath.Join(dir, "data", "sc_knowledge.sqlite"))
	if got := query.ResolveUserTipsPath(); got != explicit {
		t.Fatalf("SC_SEARCH_TIPS path=%q want %q", got, explicit)
	}
}

func TestResolveUserTipsPathReleaseLayout(t *testing.T) {
	query.ResetTipsCache()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	tips := writeTips(t, root, "TIPS.md", sampleTips)
	dbPath := filepath.Join(root, "data", "sc_knowledge.sqlite")
	t.Setenv("SC_SEARCH_TIPS", "")
	t.Setenv("SC_SEARCH_DB", dbPath)
	if got := query.ResolveUserTipsPath(); got != tips {
		t.Fatalf("SC_SEARCH_DB layout path=%q want %q", got, tips)
	}
}

func TestLoadUserTipsAndHotReload(t *testing.T) {
	query.ResetTipsCache()
	t.Cleanup(query.ResetTipsCache)
	dir := t.TempDir()
	path := writeTips(t, dir, "TIPS.md", sampleTips)
	t.Setenv("SC_SEARCH_TIPS", path)
	t.Setenv("SC_SEARCH_DB", "")

	tips := query.LoadUserTips()
	if len(tips) != 3 {
		t.Fatalf("sections=%d want 3: %#v", len(tips), tips)
	}
	hits := query.MatchUserTips("Carrack loadout", nil, 3)
	if len(hits) == 0 || hits[0].Title != "卡拉克（Carrack）改装" {
		t.Fatalf("english match=%#v", hits)
	}
	if hits[0].Source != "local_tips" {
		t.Fatalf("source=%q", hits[0].Source)
	}

	updated := `# tips

## 卡拉克护盾新版
新版本优先双 S3 护盾。
`
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	hits = query.MatchUserTips("Carrack 护盾", nil, 3)
	if len(hits) == 0 || hits[0].Title != "卡拉克护盾新版" {
		t.Fatalf("hot reload did not pick up new mtime: %#v", hits)
	}
}

func TestMatchUserTipsChineseAndTerms(t *testing.T) {
	query.ResetTipsCache()
	t.Cleanup(query.ResetTipsCache)
	dir := t.TempDir()
	path := writeTips(t, dir, "TIPS.md", sampleTips)
	t.Setenv("SC_SEARCH_TIPS", path)

	hits := query.MatchUserTips("卡拉克怎么配装", nil, 3)
	if len(hits) == 0 || hits[0].Title != "卡拉克（Carrack）改装" {
		t.Fatalf("chinese bigram match=%#v", hits)
	}
	hits = query.MatchUserTips("这船怎么配", []string{"Carrack"}, 3)
	if len(hits) == 0 || hits[0].Title != "卡拉克（Carrack）改装" {
		t.Fatalf("explicit term match=%#v", hits)
	}
	hits = query.MatchUserTips("这船怎么配护盾", []string{"护盾"}, 3)
	if len(hits) == 0 || hits[0].Title != "卡拉克（Carrack）改装" {
		t.Fatalf("two-character chinese term match=%#v", hits)
	}
	hits = query.MatchUserTips("Bit Zero 33k 怎么刷", nil, 3)
	if len(hits) == 0 || hits[0].Title != "Bit Zero 33k 偷船" {
		t.Fatalf("mixed english/chinese match=%#v", hits)
	}
	if snippet := hits[0].Snippet; snippet == "" {
		t.Fatal("expected non-empty snippet")
	}
	// Generic ship/cargo/number queries must not false-match unrelated mission tips.
	if falseHits := query.MatchUserTips("货舱 100 SCU 以上且游戏内能买到的运输船", []string{"Argo RAFT"}, 3); len(falseHits) != 0 {
		t.Fatalf("unexpected false-positive tip match: %#v", falseHits)
	}
}

func TestLoadUserTipsMissingFileIsSafe(t *testing.T) {
	query.ResetTipsCache()
	t.Cleanup(query.ResetTipsCache)
	t.Setenv("SC_SEARCH_TIPS", filepath.Join(t.TempDir(), "absent.md"))
	t.Setenv("SC_SEARCH_DB", "")
	if tips := query.LoadUserTips(); len(tips) != 0 {
		t.Fatalf("missing file tips=%#v", tips)
	}
	if hits := query.MatchUserTips("Carrack 怎么配", nil, 3); len(hits) != 0 {
		t.Fatalf("missing file matches=%#v", hits)
	}
}

func TestMatchUserTipsConcurrentReads(t *testing.T) {
	query.ResetTipsCache()
	t.Cleanup(query.ResetTipsCache)
	dir := t.TempDir()
	path := writeTips(t, dir, "TIPS.md", sampleTips)
	t.Setenv("SC_SEARCH_TIPS", path)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if hits := query.MatchUserTips("Carrack 改装", nil, 3); len(hits) == 0 {
					t.Errorf("concurrent match returned no hits")
					return
				}
			}
		}()
	}
	wg.Wait()
}
