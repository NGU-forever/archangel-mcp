package ingest

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SourceRef is one public verification site parsed from SOURCES.md.
type SourceRef struct {
	Domain            string
	SiteName          string
	URL               string
	UsageNote         string
	RequiresLiveCheck bool
	Priority          int
}

// sqlExecer is satisfied by both *sql.DB and *sql.Tx so the same rebuild runs
// standalone (ingest sync sources) and inside the consolidate transaction.
type sqlExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

var (
	sourceURLRe      = regexp.MustCompile("https?://[^\\s|)>\\]`]+")
	sourceBacktickRe = regexp.MustCompile("`([^`]+)`")
)

var sourceDomainRules = []struct {
	domain   string
	keywords []string
}{
	{"loadout", []string{"改装", "配装", "loadout", "erkul", "组件"}},
	{"mining", []string{"采矿", "矿工", "矿脉", "矿床", "矿物", "破矿", "mining"}},
	{"trade", []string{"跑商", "贸易", "商品", "买卖", "价格", "trade", "货运"}},
	{"mission", []string{"合约", "任务", "mission", "contract", "报酬", "声望"}},
	{"blueprint", []string{"蓝图", "制造", "配方", "blueprint"}},
	{"wiki", []string{"wiki", "维基", "汉化", "译名", "中文", "localization", "词条"}},
	{"ship", []string{"飞船", "机库", "ship", "fleetyards", "租借", "船队"}},
}

// SyncSources rebuilds verify_sources from <repoRoot>/SOURCES.md. The table is
// public and idempotent (delete + insert); a missing SOURCES.md is a no-op so
// test/release trees without the file stay valid.
func SyncSources(db *sql.DB, repoRoot string) (int, error) {
	refs, err := loadSources(repoRoot)
	if err != nil || len(refs) == 0 {
		return 0, err
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	n, err := replaceVerifySources(tx, refs)
	if err != nil {
		_ = tx.Rollback()
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return n, nil
}

// syncSourcesTx is the Consolidate hook: it refreshes verify_sources inside the
// consolidation transaction without opening a second write connection.
func syncSourcesTx(tx *sql.Tx, repoRoot string) (int, error) {
	refs, err := loadSources(repoRoot)
	if err != nil || len(refs) == 0 {
		return 0, err
	}
	return replaceVerifySources(tx, refs)
}

// loadSources resolves SOURCES.md and parses it. Empty or missing file -> nil.
func loadSources(repoRoot string) ([]SourceRef, error) {
	path := resolveSourcesPath(repoRoot)
	if path == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read SOURCES.md: %w", err)
	}
	return ParseSourcesMarkdown(string(raw)), nil
}

// resolveSourcesPath prefers the explicit repo root; with no root it probes the
// current checkout layout (cwd, then its parent for a go/ subdirectory run).
func resolveSourcesPath(repoRoot string) string {
	candidates := []string{}
	if root := strings.TrimSpace(repoRoot); root != "" {
		candidates = append(candidates, filepath.Join(root, "SOURCES.md"))
	} else if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "SOURCES.md"))
		candidates = append(candidates, filepath.Join(filepath.Dir(wd), "SOURCES.md"))
	}
	for _, path := range candidates {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			return path
		}
	}
	return ""
}

// ParseSourcesMarkdown extracts both SOURCES.md tables into SourceRef rows.
func ParseSourcesMarkdown(md string) []SourceRef {
	refs := []SourceRef{}
	seen := map[string]struct{}{}
	rowNo := 0
	for _, table := range parseSourceTables(md) {
		nameIdx, urlIdx, usageIdx, noteIdx := sourceTableColumns(table[0])
		for _, cells := range table[1:] {
			name := cleanSourceCell(cellAt(cells, nameIdx))
			url := extractSourceURL(cellAt(cells, urlIdx))
			if name == "" || url == "" {
				continue
			}
			usage := cleanSourceCell(cellAt(cells, usageIdx))
			note := ""
			if noteIdx >= 0 {
				note = cleanSourceCell(cellAt(cells, noteIdx))
			} else if usageIdx >= 0 && len(cells) > usageIdx+1 {
				note = cleanSourceCell(cells[len(cells)-1])
			}
			domain := domainForSource(name, url, usage)
			key := domain + "\x00" + url
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			priority := 10 + rowNo*5
			if domain == "general" {
				priority += 500
			}
			rowNo++
			refs = append(refs, SourceRef{
				Domain:            domain,
				SiteName:          name,
				URL:               url,
				UsageNote:         joinSourceNote(usage, note),
				RequiresLiveCheck: requiresLiveCheck(domain),
				Priority:          priority,
			})
		}
	}
	return refs
}

func joinSourceNote(usage, note string) string {
	switch {
	case usage == "":
		return note
	case note == "":
		return usage
	default:
		return usage + " | " + note
	}
}

func requiresLiveCheck(domain string) bool {
	switch domain {
	case "trade", "mission", "blueprint", "loadout", "mining", "ship":
		return true
	default:
		return false
	}
}

func domainForSource(parts ...string) string {
	text := strings.ToLower(strings.Join(parts, " "))
	for _, rule := range sourceDomainRules {
		for _, kw := range rule.keywords {
			if strings.Contains(text, kw) {
				return rule.domain
			}
		}
	}
	return "general"
}

// parseSourceTables returns every contiguous Markdown table (header first).
func parseSourceTables(md string) [][][]string {
	tables := [][][]string{}
	cur := [][]string{}
	flush := func() {
		if len(cur) > 1 {
			tables = append(tables, cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			flush()
			continue
		}
		cells := splitSourceRow(trimmed)
		if isSourceSeparator(cells) {
			continue
		}
		cur = append(cur, cells)
	}
	flush()
	return tables
}

func splitSourceRow(line string) []string {
	line = strings.TrimSpace(line)
	line = strings.TrimPrefix(line, "|")
	line = strings.TrimSuffix(line, "|")
	raw := strings.Split(line, "|")
	cells := make([]string, 0, len(raw))
	for _, c := range raw {
		cells = append(cells, strings.TrimSpace(c))
	}
	return cells
}

func isSourceSeparator(cells []string) bool {
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		if strings.Trim(c, ":- ") != "" {
			return false
		}
	}
	return true
}

func sourceTableColumns(header []string) (name, url, usage, note int) {
	name, url, usage, note = -1, -1, -1, -1
	for i, h := range header {
		h = strings.ToLower(h)
		switch {
		case name < 0 && (strings.Contains(h, "网站") || strings.Contains(h, "site") || strings.Contains(h, "名称")):
			name = i
		case url < 0 && (strings.Contains(h, "域名") || strings.Contains(h, "url") || strings.Contains(h, "链接") || strings.Contains(h, "地址")):
			url = i
		case usage < 0 && (strings.Contains(h, "用途") || strings.Contains(h, "场景") || strings.Contains(h, "领域") || strings.Contains(h, "说明") || strings.Contains(h, "usage")):
			usage = i
		case note < 0 && (strings.Contains(h, "备注") || strings.Contains(h, "note")):
			note = i
		}
	}
	if name < 0 {
		name = 0
	}
	if url < 0 {
		url = 1
	}
	if usage < 0 {
		usage = 2
	}
	return name, url, usage, note
}

func cellAt(cells []string, idx int) string {
	if idx < 0 || idx >= len(cells) {
		return ""
	}
	return cells[idx]
}

func cleanSourceCell(cell string) string {
	cell = strings.ReplaceAll(cell, "**", "")
	cell = strings.ReplaceAll(cell, "`", "")
	cell = strings.ReplaceAll(cell, "<br>", " ")
	return strings.Join(strings.Fields(cell), " ")
}

func extractSourceURL(cell string) string {
	cell = strings.ReplaceAll(cell, "**", "")
	if m := sourceURLRe.FindString(cell); m != "" {
		return trimSourceURL(m)
	}
	if m := sourceBacktickRe.FindStringSubmatch(cell); len(m) == 2 {
		if cand := normalizeSourceURL(m[1]); cand != "" {
			return cand
		}
	}
	plain := strings.Split(cell, "·")[0]
	return normalizeSourceURL(plain)
}

func normalizeSourceURL(raw string) string {
	raw = strings.TrimSpace(strings.Trim(raw, "`* "))
	if raw == "" || !strings.Contains(raw, ".") || strings.ContainsAny(raw, " \t") {
		return ""
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "https://" + raw
	}
	return trimSourceURL(raw)
}

func trimSourceURL(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimRight(raw, ".,;:，。；、`")
	raw = strings.TrimRight(raw, ")")
	return raw
}

func replaceVerifySources(ex sqlExecer, refs []SourceRef) (int, error) {
	if _, err := ex.Exec("DELETE FROM verify_sources"); err != nil {
		return 0, fmt.Errorf("clear verify_sources: %w", err)
	}
	for _, r := range refs {
		live := 0
		if r.RequiresLiveCheck {
			live = 1
		}
		if _, err := ex.Exec(`
			INSERT INTO verify_sources
			  (domain, site_name, url, usage_note, requires_live_check, priority)
			VALUES (?, ?, ?, ?, ?, ?)
		`, r.Domain, r.SiteName, r.URL, r.UsageNote, live, r.Priority); err != nil {
			return 0, fmt.Errorf("insert verify_sources %q: %w", r.SiteName, err)
		}
	}
	return len(refs), nil
}
