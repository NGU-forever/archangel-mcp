package query

import (
	"database/sql"
	"strings"

	"github.com/frankxiong/sc-search/internal/search"
)

// resolveViaSearchIndex is the Tier 2/3/4 fallback inserted after the legacy
// exact + LIKE SQL paths. It only runs for *sql.DB (not *sql.Tx), and an empty
// or missing offline index simply returns ok=false so callers keep the old
// dictionary/SQL behavior.
func resolveViaSearchIndex(db Queryer, text string, kinds []string) ([]map[string]any, bool) {
	sqlDB, ok := db.(*sql.DB)
	if !ok {
		return nil, false
	}
	// Preserve the pre-v0.2 resolution order: when the question already
	// contains an exact alias/canonical name, the legacy embedded-entity path
	// owns the binding. Fuzzy tiers only run when nothing exact was mentioned,
	// which is exactly the typo/colloquial case they exist for.
	if embeddedExactEntityExists(sqlDB, text) {
		return nil, false
	}
	idx := search.ForDB(sqlDB)
	hits := idx.ResolveFuzzy(text, kinds)
	if len(hits) == 0 {
		return nil, false
	}
	rows, err := fetchSearchHits(db, hits)
	if err != nil || len(rows) == 0 {
		return nil, false
	}
	return rows, true
}

func embeddedExactEntityExists(db *sql.DB, text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	rows, err := db.Query(`
		SELECT alias FROM aliases
		WHERE ? LIKE '%' || alias || '%' COLLATE NOCASE
		LIMIT 50
	`, text)
	if err == nil {
		for rows.Next() {
			var alias string
			if rows.Scan(&alias) == nil && aliasLenOK(alias) {
				rows.Close()
				return true
			}
		}
		rows.Close()
	}
	rows, err = db.Query(`
		SELECT canonical_name FROM entities
		WHERE ? LIKE '%' || canonical_name || '%' COLLATE NOCASE
		LIMIT 50
	`, text)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil && aliasLenOK(name) {
			return true
		}
	}
	return false
}

func fetchSearchHits(db Queryer, hits []search.Hit) ([]map[string]any, error) {
	placeholders := make([]string, 0, len(hits))
	args := make([]any, 0, len(hits))
	for _, hit := range hits {
		if hit.EntityID == 0 {
			continue
		}
		placeholders = append(placeholders, "?")
		args = append(args, hit.EntityID)
	}
	if len(placeholders) == 0 {
		return nil, nil
	}
	rows, err := db.Query(`
		SELECT DISTINCT e.id, e.kind, e.canonical_name,
		       COALESCE(e.display_zh, '') AS display_zh,
		       e.slug, e.uuid, e.game_version,
		       COALESCE(e.primary_source, '') AS primary_source,
		       (SELECT group_concat(DISTINCT es.source) FROM entity_sources es
		         WHERE es.entity_id = e.id) AS sources
		FROM entities e
		WHERE e.id IN (`+strings.Join(placeholders, ", ")+`)`, args...)
	if err != nil {
		return nil, err
	}
	items, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	byID := map[int64]map[string]any{}
	for _, item := range items {
		byID[asInt64(item["id"])] = item
	}
	out := make([]map[string]any, 0, len(hits))
	for _, hit := range hits {
		item, ok := byID[hit.EntityID]
		if !ok {
			continue
		}
		item["matched_alias"] = hit.MatchedAlias
		item["matched_lang"] = hit.MatchedLang
		item["is_ambiguous"] = 0
		if hit.Ambiguous {
			item["is_ambiguous"] = 1
		}
		item["match_rank"] = int64(hit.Tier + 3)
		item["match_source"] = hit.Source()
		item["confidence"] = hit.Score
		out = append(out, item)
	}
	return rankResolveRows(out, 50), nil
}

// enrichConstraintsFromSearch uses the in-memory dimension automaton to replace
// the hard-coded manufacturer/faction/system regexes and to add item filters.
func enrichConstraintsFromSearch(db *sql.DB, q string, out map[string]any) {
	if db == nil || out == nil || strings.TrimSpace(q) == "" {
		return
	}
	idx := search.ForDB(db)
	matches := idx.Dict().MatchUnique(q)
	if len(matches) == 0 {
		return
	}
	locationSpans := make([][2]int, 0, 4)
	for _, match := range matches {
		if match.Kind == "location" {
			locationSpans = append(locationSpans, [2]int{match.Start, match.End})
		}
	}
	for _, match := range matches {
		switch match.Kind {
		case "system":
			if _, exists := out["system"]; !exists {
				if sys := NormalizeSystem(match.Value); sys != "" {
					out["system"] = sys
				}
			}
		case "manufacturer":
			if overlapAny(match.Start, match.End, locationSpans) || suffixLocationCue(q, match.End) {
				continue
			}
			if _, exists := out["manufacturer"]; !exists {
				out["manufacturer"] = match.Value
			}
		case "career":
			if _, exists := out["career"]; !exists {
				out["career"] = match.Value
			}
		case "item_type":
			if _, exists := out["item_type"]; !exists && itemFilterSignal(q) {
				out["item_type"] = match.Value
			}
		}
	}
	extractItemFilterConstraints(q, out)
}

func overlapAny(start, end int, spans [][2]int) bool {
	for _, span := range spans {
		if start < span[1] && end > span[0] {
			return true
		}
	}
	return false
}

func suffixLocationCue(q string, end int) bool {
	runes := []rune(q)
	if end < 0 || end >= len(runes) {
		return false
	}
	switch runes[end] {
	case '星', '系', '球', '区', '站':
		return true
	}
	return false
}
