package query

import (
	"sort"
	"strings"
	"unicode"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/memory"
)

var kindRank = map[string]int{
	"ship":            0,
	"location":        1,
	"commodity":       2,
	"terminal":        3,
	"item":            4,
	"faction":         5,
	"blueprint":       6,
	"blueprint_pool":  7,
	"mission":         8,
	"dictionary_term": 9,
}

// ResolveName resolves a name/alias to canonical entities. When nothing matches
// the canonical tables it falls back to loc_dictionary, so pruning thousands of
// localization pseudo-entities does not regress Chinese/English term lookup.
func ResolveName(db Queryer, text string) ([]map[string]any, error) {
	return ResolveNameByKinds(db, text, nil)
}

// ResolveNameByKinds is ResolveName restricted to the given entity kinds
// (empty = all kinds). Callers that know the target type (prices -> commodity,
// loadout -> ship) avoid unrelated matches.
func ResolveNameByKinds(db Queryer, text string, kinds []string) ([]map[string]any, error) {
	q := strings.TrimSpace(text)
	if q == "" {
		return []map[string]any{}, nil
	}
	// 0) user-private aliases have the highest priority; a hit binds directly
	// to the canonical target and is tagged match_source=user_alias.
	if rows, err := resolveUserAliasRows(db, q, kinds); err != nil {
		return nil, err
	} else if len(rows) > 0 {
		return rows, nil
	}
	kindSQL, kindArgs := kindFilter("e.kind", kinds)
	base := `
		SELECT DISTINCT e.id, e.kind, e.canonical_name,
		       COALESCE(e.display_zh, '') AS display_zh,
		       e.slug, e.uuid, e.game_version,
		       COALESCE(e.primary_source, '') AS primary_source,
		       (SELECT group_concat(DISTINCT es.source) FROM entity_sources es
		         WHERE es.entity_id = e.id) AS sources
	`

	// 1) exact alias
	rows, err := db.Query(base+`, a.alias AS matched_alias, a.lang AS matched_lang,
		       a.is_ambiguous AS is_ambiguous, 0 AS match_rank
		FROM aliases a JOIN entities e ON e.id = a.entity_id
		WHERE a.alias = ? COLLATE NOCASE`+kindSQL, append([]any{q}, kindArgs...)...)
	if err != nil {
		return nil, err
	}
	items, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		return rankResolveRows(items, 50), nil
	}

	// 2) exact canonical name
	rows, err = db.Query(base+`, e.canonical_name AS matched_alias, 'en' AS matched_lang,
		       0 AS is_ambiguous, 1 AS match_rank
		FROM entities e
		WHERE e.canonical_name = ? COLLATE NOCASE`+kindSQL, append([]any{q}, kindArgs...)...)
	if err != nil {
		return nil, err
	}
	items, err = scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		return rankResolveRows(items, 50), nil
	}

	like := "%" + q + "%"
	kindArgs2 := append([]any{like}, kindArgs...)

	// 3) fuzzy alias
	rows, err = db.Query(base+`, a.alias AS matched_alias, a.lang AS matched_lang,
		       a.is_ambiguous AS is_ambiguous, 2 AS match_rank
		FROM aliases a JOIN entities e ON e.id = a.entity_id
		WHERE a.alias LIKE ? COLLATE NOCASE`+kindSQL+`
		LIMIT 50`, kindArgs2...)
	if err != nil {
		return nil, err
	}
	items, err = scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		return rankResolveRows(items, 25), nil
	}

	// 4) fuzzy canonical name
	rows, err = db.Query(base+`, e.canonical_name AS matched_alias, 'en' AS matched_lang,
		       0 AS is_ambiguous, 3 AS match_rank
		FROM entities e
		WHERE e.canonical_name LIKE ? COLLATE NOCASE`+kindSQL+`
		LIMIT 50`, kindArgs2...)
	if err != nil {
		return nil, err
	}
	items, err = scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	if len(items) > 0 {
		return rankResolveRows(items, 25), nil
	}

	// 4b) space/punctuation-insensitive canonical_key match (e.g. "Area18" -> "TDD - ... - Area 18").
	if normItems, err := resolveCanonicalKeyMatch(db, base, q, kindSQL, kindArgs); err != nil {
		return nil, err
	} else if len(normItems) > 0 {
		return rankResolveRows(normItems, 25), nil
	}

	// 4c) v0.2 hybrid waterfall (Tier 2 dictionary/token, Tier 3
	// pinyin/edit-distance, Tier 4 int8 vector). Runs after the legacy exact
	// and LIKE paths so old behavior is preserved, and before the dictionary
	// fallback so a real canonical fuzzy hit wins over a pseudo-entity.
	if fuzzy, ok := resolveViaSearchIndex(db, q, kinds); ok {
		return fuzzy, nil
	}

	// 5) bilingual dictionary fallback (equipment not in the canonical graph).
	return dictionaryOrEmpty(db, q)
}

// dictionaryOrEmpty keeps the legacy "dictionary miss is an empty list, not an
// error" behavior in one place.
func dictionaryOrEmpty(db Queryer, q string) ([]map[string]any, error) {
	if dict, err := resolveDictionary(db, q); err == nil && len(dict) > 0 {
		return dict, nil
	}
	return []map[string]any{}, nil
}

<<<<<<< HEAD
// resolveUserAliasRows turns private alias hits into canonical entity rows.
// Targets are canonical names validated at write time, so this only needs an
// exact canonical lookup instead of the full fallback cascade.
func resolveUserAliasRows(db Queryer, q string, kinds []string) ([]map[string]any, error) {
	matches := memory.MatchUserAliases(q, kinds)
	if len(matches) == 0 {
		// Natural-language questions embed the alias inside other words.
		matches = memory.MatchUserAliasesContained(q, kinds)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	out := []map[string]any{}
	seen := map[int64]bool{}
	for _, ua := range matches {
		targetKinds := kinds
		if len(targetKinds) == 0 && ua.Kind != "" {
			targetKinds = []string{ua.Kind}
		}
		kindSQL, kindArgs := kindFilter("e.kind", targetKinds)
		args := append([]any{ua.Target}, kindArgs...)
		rows, err := db.Query(`
			SELECT DISTINCT e.id, e.kind, e.canonical_name,
			       COALESCE(e.display_zh, '') AS display_zh,
			       e.slug, e.uuid, e.game_version,
			       COALESCE(e.primary_source, '') AS primary_source,
			       'user_alias' AS sources
			FROM entities e
			WHERE e.canonical_name = ? COLLATE NOCASE`+kindSQL+`
			LIMIT 25`, args...)
		if err != nil {
			return nil, err
		}
		items, err := scanMaps(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		for _, row := range items {
			id := asInt64(row["id"])
			if id == 0 || seen[id] {
				continue
			}
			seen[id] = true
			row["matched_alias"] = ua.Alias
			row["matched_lang"] = anyx.First(ua.Lang, "zh")
			row["match_rank"] = 0
			row["is_ambiguous"] = 0
			row["match_source"] = "user_alias"
			row["user_alias"] = true
			out = append(out, row)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return rankResolveRows(out, 50), nil
}

func resolveCanonicalKeyMatch(db Queryer, base, q, kindSQL string, kindArgs []any) ([]map[string]any, error) {
	nk := normalizeQueryKey(q)
	if len([]rune(nk)) < 3 {
		return nil, nil
	}
	normArgs := append([]any{"%" + nk + "%"}, kindArgs...)
	rows, err := db.Query(base+`, e.canonical_name AS matched_alias, 'en' AS matched_lang,
		       0 AS is_ambiguous, 3 AS match_rank
		FROM entities e
		WHERE e.canonical_key != '' AND e.canonical_key LIKE ?`+kindSQL+`
		LIMIT 50`, normArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func normalizeQueryKey(raw string) string {
	tokens := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(raw)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return strings.Join(tokens, "")
}

func kindFilter(column string, kinds []string) (string, []any) {
	clean := []string{}
	for _, k := range kinds {
		k = strings.TrimSpace(k)
		if k != "" {
			clean = append(clean, k)
		}
	}
	if len(clean) == 0 {
		return "", nil
	}
	placeholders := make([]string, len(clean))
	args := make([]any, len(clean))
	for i, k := range clean {
		placeholders[i] = "?"
		args[i] = k
	}
	return " AND " + column + " IN (" + strings.Join(placeholders, ", ") + ")", args
}

func resolveDictionary(db Queryer, q string) ([]map[string]any, error) {
	lookup := func(where string) ([]map[string]any, error) {
		rows, err := db.Query(`
			SELECT en_name, zh_name, kind_hint FROM loc_dictionary
			WHERE `+where+` COLLATE NOCASE
			ORDER BY length(en_name) ASC, en_name ASC
			LIMIT 25
		`, q)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanMaps(rows)
	}
	rows, err := lookup("en_name = ?")
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		rows, err = lookup("zh_name = ?")
		if err != nil {
			return nil, err
		}
	}
	if len(rows) == 0 {
		like := "%" + q + "%"
		rs, err := db.Query(`
			SELECT en_name, zh_name, kind_hint FROM loc_dictionary
			WHERE en_name LIKE ? COLLATE NOCASE OR zh_name LIKE ? COLLATE NOCASE
			ORDER BY length(en_name) ASC, en_name ASC
			LIMIT 25
		`, like, like)
		if err != nil {
			return nil, err
		}
		defer rs.Close()
		rows, err = scanMaps(rs)
		if err != nil {
			return nil, err
		}
	}
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		en := anyx.String(r["en_name"])
		zh := anyx.String(r["zh_name"])
		matched := en
		lang := "en"
		if strings.EqualFold(zh, q) {
			matched = zh
			lang = "zh"
		}
		out = append(out, map[string]any{
			"id":             nil,
			"kind":           "dictionary_term",
			"kind_hint":      r["kind_hint"],
			"canonical_name": en,
			"display_zh":     zh,
			"matched_alias":  matched,
			"matched_lang":   lang,
			"match_rank":     4,
			"is_ambiguous":   0,
			"dictionary":     true,
			"game_version":   "localization",
			"sources":        "localization",
		})
	}
	return out, nil
}

// rankRows keeps the legacy ordering helper used by entity_context.go.
func rankRows(items []map[string]any) []map[string]any {
	return rankResolveRows(items, 0)
}

func rankResolveRows(items []map[string]any, limit int) []map[string]any {
	kindOf := func(kind string) int {
		if r, ok := kindRank[kind]; ok {
			return r
		}
		return 99
	}
	sort.SliceStable(items, func(i, j int) bool {
		ri := anyx.Int64(items[i]["match_rank"])
		rj := anyx.Int64(items[j]["match_rank"])
		if ri != rj {
			return ri < rj
		}
		ai := anyx.Int64(items[i]["is_ambiguous"])
		aj := anyx.Int64(items[j]["is_ambiguous"])
		if ai != aj {
			return ai < aj
		}
		ki := kindOf(anyx.String(items[i]["kind"]))
		kj := kindOf(anyx.String(items[j]["kind"]))
		if ki != kj {
			return ki < kj
		}
		return anyx.String(items[i]["canonical_name"]) < anyx.String(items[j]["canonical_name"])
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	return items
}
