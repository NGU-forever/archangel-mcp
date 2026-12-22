package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/mechanics"
	"github.com/frankxiong/sc-search/internal/memory"
	"github.com/frankxiong/sc-search/internal/query"
	scversion "github.com/frankxiong/sc-search/internal/version"
)

const (
	uriMetaStatus       = "sc://meta/status"
	uriMechanicsIndex   = "sc://mechanics/index"
	uriMechanicsTmpl    = "sc://mechanics/{topic}"
	uriPatchNotesLatest = "sc://patch-notes/latest"
	uriPatchNotesTmpl   = "sc://patch-notes/{version}"
	uriMemoryTips       = "sc://memory/tips"
	uriMemorySources    = "sc://memory/sources"
)

func textResourceResult(uri, mime, text string) *mcp.ReadResourceResult {
	return &mcp.ReadResourceResult{
		Contents: []*mcp.ResourceContents{
			{URI: uri, MIMEType: mime, Text: text},
		},
	}
}

func registerResources(server *mcp.Server, d serverDeps) {
	server.AddResource(&mcp.Resource{
		URI:         uriMetaStatus,
		Name:        "SC Knowledge DB Status",
		Description: "Live game version, source sync timestamps, and table row counts for the local Star Citizen knowledge DB.",
		MIMEType:    "application/json",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return d.readMetaStatus(req.Params.URI)
	})

	server.AddResource(&mcp.Resource{
		URI:         uriMechanicsIndex,
		Name:        "Mechanics Cards Index",
		Description: "Directory of all Star Citizen game-mechanics causal cards (topics, titles, keywords, and local coverage).",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return readMechanicsIndex(req.Params.URI)
	})

	server.AddResource(&mcp.Resource{
		URI:         uriPatchNotesLatest,
		Name:        "Latest Alpha Patch Notes",
		Description: "Summaries of the latest 3 Star Citizen Alpha patch notes stored in the local knowledge DB.",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return d.readPatchNotes(req.Params.URI, "")
	})

	server.AddResource(&mcp.Resource{
		URI:         uriMemoryTips,
		Name:        "User Private TIPS.md",
		Description: "User-curated private Star Citizen notes and tips from ~/.config/sc-search/TIPS.md.",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return readPrivateMarkdown(req.Params.URI, memory.ResolveTipsPath(), "尚未创建私有 TIPS.md；可使用 `sc-search remember tip` 或启用 `sc_remember` 添加个人笔记。")
	})

	server.AddResource(&mcp.Resource{
		URI:         uriMemorySources,
		Name:        "User Private SOURCES.md",
		Description: "User-curated private Star Citizen external reference websites from ~/.config/sc-search/SOURCES.md.",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return readPrivateMarkdown(req.Params.URI, memory.ResolveUserSourcesPath(), "尚未配置私有 SOURCES.md；可使用 `sc-search remember source` 添加你最信任的星际公民外部网站。")
	})

	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: uriMechanicsTmpl,
		Name:        "Mechanics Causal Card",
		Description: "Read a specific Star Citizen game-mechanics causal card by topic (e.g. sc://mechanics/mining_and_crafting).",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		return readMechanicsCard(req.Params.URI)
	})

	server.AddResourceTemplate(&mcp.ResourceTemplate{
		URITemplate: uriPatchNotesTmpl,
		Name:        "Patch Notes by Version",
		Description: "Read Star Citizen Alpha patch notes summary for a specific version (e.g. sc://patch-notes/4.10.3 or sc://patch-notes/5.0.0).",
		MIMEType:    "text/markdown",
	}, func(ctx context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
		ver := extractURISuffix(req.Params.URI, "sc://patch-notes/")
		return d.readPatchNotes(req.Params.URI, ver)
	})
}

func extractURISuffix(rawURI, prefix string) string {
	s := strings.TrimPrefix(strings.TrimSpace(rawURI), prefix)
	if dec, err := url.PathUnescape(s); err == nil {
		s = dec
	}
	s = strings.TrimSpace(s)
	if strings.Contains(s, "..") || strings.Contains(s, "/") || strings.Contains(s, "\\") {
		return ""
	}
	return s
}

func (d serverDeps) readMetaStatus(uri string) (*mcp.ReadResourceResult, error) {
	sqlDB, release := d.acquireDB()
	defer release()
	status := map[string]any{
		"server":  "sc-search",
		"version": scversion.Version,
		"db_open": sqlDB != nil,
	}
	if sqlDB != nil {
		live, _ := query.LiveGameVersion(sqlDB)
		status["live_game_version"] = live
		counts := map[string]int{}
		for _, tbl := range []string{"entities", "ship_profiles", "item_profiles", "prices", "relations", "documents"} {
			var n int
			if err := sqlDB.QueryRow("SELECT COUNT(*) FROM " + tbl).Scan(&n); err == nil {
				counts[tbl] = n
			}
		}
		status["counts"] = counts
		sources := map[string]map[string]string{}
		rows, err := sqlDB.Query(`
			SELECT source, COALESCE(game_version, ''), COALESCE(finished_at, '')
			FROM ingest_runs
			WHERE status = 'ok'
			GROUP BY source
			HAVING id = MAX(id)
			ORDER BY source
		`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var src, gv, fin string
				if rows.Scan(&src, &gv, &fin) == nil {
					sources[src] = map[string]string{"game_version": gv, "finished_at": fin}
				}
			}
		}
		status["sources"] = sources
	}
	raw, _ := json.MarshalIndent(status, "", "  ")
	return textResourceResult(uri, "application/json", string(raw)), nil
}

func readMechanicsIndex(uri string) (*mcp.ReadResourceResult, error) {
	cards := mechanics.ListAll()
	var b strings.Builder
	b.WriteString("# Star Citizen 游戏机制因果图卡片索引\n\n")
	b.WriteString("| Topic | URI | 标题 | 本地覆盖度 |\n| :--- | :--- | :--- | :--- |\n")
	for _, c := range cards {
		fmt.Fprintf(&b, "| `%s` | `sc://mechanics/%s` | %s | %s |\n", c.Topic, c.Topic, c.Title, c.LocalCoverage)
	}
	return textResourceResult(uri, "text/markdown", b.String()), nil
}

func readMechanicsCard(uri string) (*mcp.ReadResourceResult, error) {
	topic := extractURISuffix(uri, "sc://mechanics/")
	if topic == "" {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	var found *mechanics.Card
	for _, c := range mechanics.ListAll() {
		if strings.EqualFold(c.Topic, topic) {
			card := c
			found = &card
			break
		}
	}
	if found == nil {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	c := *found
	var b strings.Builder
	fmt.Fprintf(&b, "# %s (`%s`)\n\n", c.Title, c.Topic)
	if c.Version != "" {
		fmt.Fprintf(&b, "- 适用版本参考：%s · 本地覆盖度：%s\n\n", c.Version, c.LocalCoverage)
	}
	b.WriteString(c.Body)
	return textResourceResult(uri, "text/markdown", b.String()), nil
}

func (d serverDeps) readPatchNotes(uri, version string) (*mcp.ReadResourceResult, error) {
	sqlDB, release := d.acquireDB()
	defer release()
	if sqlDB == nil {
		return textResourceResult(uri, "text/markdown", "本地知识库未连接，无法读取 Patch Notes。"), nil
	}
	var b strings.Builder
	if version != "" {
		rows, err := sqlDB.Query(`
			SELECT title, COALESCE(url, ''), body
			FROM documents
			WHERE source = 'patch_notes' AND title LIKE ? COLLATE NOCASE
			ORDER BY title DESC LIMIT 3
		`, "%"+version+"%")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		found := 0
		for rows.Next() {
			var title, u, body string
			if rows.Scan(&title, &u, &body) == nil {
				fmt.Fprintf(&b, "## %s\n", title)
				if u != "" {
					fmt.Fprintf(&b, "来源：%s\n\n", u)
				}
				b.WriteString(body + "\n\n")
				found++
			}
		}
		if found == 0 {
			return nil, mcp.ResourceNotFoundError(uri)
		}
		return textResourceResult(uri, "text/markdown", b.String()), nil
	}
	rows, err := sqlDB.Query(`
		SELECT title, COALESCE(url, ''), body
		FROM documents
		WHERE source = 'patch_notes'
		ORDER BY id ASC LIMIT 3
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	b.WriteString("# 最新 Star Citizen Alpha Patch Notes 摘要\n\n")
	count := 0
	for rows.Next() {
		var title, u, body string
		if rows.Scan(&title, &u, &body) == nil {
			fmt.Fprintf(&b, "## %s\n", title)
			if u != "" {
				fmt.Fprintf(&b, "来源：%s\n\n", u)
			}
			b.WriteString(body + "\n\n")
			count++
		}
	}
	if count == 0 {
		b.WriteString("本地尚未同步 Patch Notes，可运行 `sc-search ingest sync patch-notes` 或 `sc-search update --db` 更新。\n")
	}
	return textResourceResult(uri, "text/markdown", b.String()), nil
}

func readPrivateMarkdown(uri, path, emptyHint string) (*mcp.ReadResourceResult, error) {
	if strings.TrimSpace(path) == "" {
		return textResourceResult(uri, "text/markdown", emptyHint), nil
	}
	raw, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(raw)) == "" {
		return textResourceResult(uri, "text/markdown", emptyHint), nil
	}
	const maxBytes = 64 * 1024
	if len(raw) > maxBytes {
		raw = raw[:maxBytes]
	}
	return textResourceResult(uri, "text/markdown", string(raw)), nil
}
