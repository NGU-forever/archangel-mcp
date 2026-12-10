package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleSources = `# Sources

## 1. User shared

| 网站名称 | 域名 / URL | 主要用途 / 领域 | 记录时间 | 备注 |
| :--- | :--- | :--- | :--- | :--- |
| **Erkul Browse（社区改装）** | ` + "`https://erkul.games/browse`" + ` | 玩家发布的飞船改装方案列表；loadout 主源 | 2026-11-26 | 改装优先 |
| **Regolith** | ` + "`https://regolith.rocks`" + ` | 采矿综合数据平台、破矿计算 | 2026-11-17 | 矿工核心站 |
| **SCMDB** | ` + "`https://scmdb.net`" + ` | 制造/蓝图数据库、配方材料明细 | 2026-11-17 | 蓝图核心站 |

## 2. Default references

| 网站名称 | 域名 / 链接 | 适用场景 |
| :--- | :--- | :--- |
| **UEX Corp** | ` + "`uexcorp.space`" + ` | 跑商贸易路线、货物价格 |
| **SC Trade Tools** | ` + "`https://sc-trade.tools`" + ` | 贸易最优路线规划 |
| **Subliminal.gg** | ` + "`subliminal.gg/missions/<debug_name>`" + ` | 合约库（费用/冷却） | 2026-11-23 实测 |
| **Star Citizen Wiki** | ` + "`https://starcitizen.tools`" + ` | 官方背景设定、飞船历史参数 |
| **RSI** | ` + "`robertsspaceindustries.com`" + ` | 官方新闻、Patch Notes |
| **Wiki Link** | [Wiki](https://example.com/wiki-page) | 维基中文词条 |
| **Erkul Games** | ` + "`erkul.games`" + ` · [Browse 社区方案](https://erkul.games/browse) | Browse=社区改装列表 |
`

func writeSourcesFile(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "SOURCES.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func findSource(refs []SourceRef, url string) *SourceRef {
	for i := range refs {
		if refs[i].URL == url {
			return &refs[i]
		}
	}
	return nil
}

func TestParseSourcesMarkdownDomainsAndURLs(t *testing.T) {
	refs := ParseSourcesMarkdown(sampleSources)
	if len(refs) < 8 {
		t.Fatalf("parsed %d refs, want >= 8: %#v", len(refs), refs)
	}
	cases := []struct {
		url           string
		domain        string
		live          bool
		noteSubstring string
	}{
		{"https://erkul.games/browse", "loadout", true, "改装"},
		{"https://regolith.rocks", "mining", true, "采矿"},
		{"https://scmdb.net", "blueprint", true, "蓝图"},
		{"https://uexcorp.space", "trade", true, "跑商"},
		{"https://sc-trade.tools", "trade", true, "贸易"},
		{"https://subliminal.gg/missions/<debug_name>", "mission", true, "合约"},
		{"https://starcitizen.tools", "wiki", false, "官方"},
		{"https://robertsspaceindustries.com", "general", false, "官方"},
		{"https://example.com/wiki-page", "wiki", false, ""},
	}
	for _, tc := range cases {
		ref := findSource(refs, tc.url)
		if ref == nil {
			t.Fatalf("missing parsed url %s", tc.url)
		}
		if ref.Domain != tc.domain {
			t.Fatalf("%s domain=%q want %q", tc.url, ref.Domain, tc.domain)
		}
		if ref.RequiresLiveCheck != tc.live {
			t.Fatalf("%s requires_live_check=%v want %v", tc.url, ref.RequiresLiveCheck, tc.live)
		}
		if tc.noteSubstring != "" && !strings.Contains(ref.UsageNote, tc.noteSubstring) {
			t.Fatalf("%s usage_note=%q missing %q", tc.url, ref.UsageNote, tc.noteSubstring)
		}
	}
	// The duplicate Erkul browse row from the second table must be deduped.
	n := 0
	for _, ref := range refs {
		if ref.URL == "https://erkul.games/browse" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("erkul browse rows=%d want 1", n)
	}
}

func TestSyncSourcesIdempotentAndPriority(t *testing.T) {
	dir := t.TempDir()
	writeSourcesFile(t, dir, sampleSources)
	conn := openTestDB(t)

	first, err := SyncSources(conn, dir)
	if err != nil {
		t.Fatal(err)
	}
	if first == 0 {
		t.Fatal("expected rows from SOURCES.md")
	}
	second, err := SyncSources(conn, dir)
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Fatalf("rerun rows=%d want %d", second, first)
	}
	var count int
	if err := conn.QueryRow("SELECT COUNT(*) FROM verify_sources").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != first {
		t.Fatalf("table rows=%d want %d (idempotent rebuild)", count, first)
	}
	rows, err := conn.Query(`
		SELECT url FROM verify_sources WHERE domain = 'trade'
		ORDER BY priority ASC, id ASC
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	urls := []string{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			t.Fatal(err)
		}
		urls = append(urls, u)
	}
	if len(urls) != 2 || urls[0] != "https://uexcorp.space" || urls[1] != "https://sc-trade.tools" {
		t.Fatalf("trade priority order=%v", urls)
	}
}

func TestSyncSourcesMissingFileIsSilent(t *testing.T) {
	conn := openTestDB(t)
	dir := t.TempDir()
	n, err := SyncSources(conn, dir)
	if err != nil {
		t.Fatalf("missing SOURCES.md must not error: %v", err)
	}
	if n != 0 {
		t.Fatalf("rows=%d want 0", n)
	}
}

func TestConsolidateRefreshesVerifySources(t *testing.T) {
	dir := t.TempDir()
	writeSourcesFile(t, dir, sampleSources)
	conn := openTestDB(t)
	res, err := Consolidate(conn, ConsolidateOptions{
		RepoRoot:   dir,
		ReportPath: filepath.Join(t.TempDir(), "report.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = res
	var count int
	if err := conn.QueryRow("SELECT COUNT(*) FROM verify_sources").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("Consolidate did not refresh verify_sources")
	}
}

func TestConsolidateWithoutSourcesFileIsSilent(t *testing.T) {
	conn := openTestDB(t)
	_, err := Consolidate(conn, ConsolidateOptions{
		RepoRoot:   t.TempDir(),
		ReportPath: filepath.Join(t.TempDir(), "report.json"),
	})
	if err != nil {
		t.Fatalf("Consolidate without SOURCES.md: %v", err)
	}
}
