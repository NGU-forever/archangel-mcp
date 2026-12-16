package query

import (
	"database/sql"
	"strings"
	"unicode"

	"github.com/frankxiong/sc-search/internal/search"
)

var cjkSingleAllow = map[rune]struct{}{
	'铝': {}, '铁': {}, '钨': {}, '金': {}, '铜': {}, '钛': {}, '钢': {}, '锡': {},
	'铅': {}, '锌': {}, '钴': {}, '镍': {}, '镁': {}, '锂': {}, '铍': {}, '银': {},
}

func aliasLenOK(alias string) bool {
	a := strings.TrimSpace(alias)
	if a == "" {
		return false
	}
	if isASCII(a) {
		return len(a) >= 3
	}
	runes := []rune(a)
	if len(runes) == 1 {
		_, ok := cjkSingleAllow[runes[0]]
		return ok
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > unicode.MaxASCII {
			return false
		}
	}
	return true
}

// resolveViaSearchIndex is the Tier 2/3/4 fallback inserted after the legacy
// exact + LIKE SQL paths. It only runs for *sql.DB (not *sql.Tx), and an empty
// or missing offline index simply returns ok=false so callers keep the old
// dictionary/SQL behavior.
func resolveViaSearchIndex(db Queryer, text string, kinds []string) ([]map[string]any, bool) {
	sqlDB, ok := db.(*sql.DB)
	if !ok {
		return nil, false
	}
	idx := search.ForDB(sqlDB)
	// Preserve the pre-v0.2 resolution order: when the question already
	// contains an exact alias/canonical name, the legacy embedded-entity path
	// owns the binding. Fuzzy tiers only run when nothing exact was mentioned,
	// which is exactly the typo/colloquial case they exist for.
	if idx.HasEmbeddedExact(text, aliasLenOK) {
		return nil, false
	}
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
