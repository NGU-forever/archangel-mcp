package query

import (
	"database/sql"
	"strconv"
	"strings"
)

// VerifySourcesFor returns the public verification sites for a domain, ordered
// by priority. The verify_sources table (parsed from SOURCES.md) is the primary
// source; when it has no match the bundled community_guides.json is merged as a
// fallback so older databases still return something useful.
func VerifySourcesFor(db *sql.DB, domain string, limit int) ([]map[string]string, error) {
	if limit <= 0 {
		limit = 3
	}
	dom := normalizeVerifyDomain(domain)
	rows, err := queryVerifySources(db, dom, limit)
	if err != nil {
		if !isMissingTableErr(err) {
			return nil, err
		}
		rows = nil
	}
	if len(rows) == 0 {
		rows = guideVerifyFallback(dom, limit)
	}
	return rows, nil
}

func queryVerifySources(db *sql.DB, domain string, limit int) ([]map[string]string, error) {
	rs, err := db.Query(`
		SELECT domain, site_name, url, usage_note, requires_live_check, priority
		FROM verify_sources
		WHERE domain = ? OR domain = 'general'
		ORDER BY CASE WHEN domain = ? THEN 0 ELSE 1 END, priority ASC, id ASC
		LIMIT ?
	`, domain, domain, limit)
	if err != nil {
		return nil, err
	}
	defer rs.Close()
	out := []map[string]string{}
	for rs.Next() {
		var (
			rowDomain, site, url, note string
			live, priority             int
		)
		if err := rs.Scan(&rowDomain, &site, &url, &note, &live, &priority); err != nil {
			return nil, err
		}
		out = append(out, map[string]string{
			"domain":              rowDomain,
			"site_name":           site,
			"url":                 url,
			"usage_note":          note,
			"requires_live_check": strconv.FormatBool(live != 0),
			"priority":            strconv.Itoa(priority),
			"source":              "verify_sources",
		})
	}
	return out, rs.Err()
}

// guideVerifyFallback adapts GuidesFor rows to the verify_sources shape.
func guideVerifyFallback(domain string, limit int) []map[string]string {
	guides := GuidesFor(domain, limit)
	if len(guides) == 0 {
		return nil
	}
	out := make([]map[string]string, 0, len(guides))
	seen := map[string]struct{}{}
	for i, g := range guides {
		url := g["url"]
		if url == "" {
			continue
		}
		if _, dup := seen[url]; dup {
			continue
		}
		seen[url] = struct{}{}
		out = append(out, map[string]string{
			"domain":              domain,
			"site_name":           g["title"],
			"url":                 url,
			"usage_note":          "",
			"requires_live_check": "false",
			"priority":            strconv.Itoa(1000 + i),
			"kind":                g["kind"],
			"source":              "community_guides",
		})
	}
	return out
}

// normalizeVerifyDomain maps orchestration primaries and intent names onto the
// canonical verify_sources.domain vocabulary.
func normalizeVerifyDomain(domain string) string {
	switch strings.ToLower(strings.TrimSpace(domain)) {
	case "trade", "trade_route", "prices", "price", "commodity":
		return "trade"
	case "mission", "missions", "event_guide":
		return "mission"
	case "blueprint", "blueprints", "crafting", "blueprint_chain":
		return "blueprint"
	case "loadout", "loadout_calc", "ship_loadout":
		return "loadout"
	case "mining", "mining_calc":
		return "mining"
	case "ship", "ship_buy", "ship_shop":
		return "ship"
	case "wiki", "dictionary_term", "dictionary":
		return "wiki"
	default:
		return "general"
	}
}

func isMissingTableErr(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}
