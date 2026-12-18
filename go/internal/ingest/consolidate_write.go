package ingest

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

type rebuildStats struct {
	Entities  int
	Aliases   int
	Facts     int
	Relations int
	Prices    int
	Documents int
}

// clearCanonical removes every canonical/serving row so consolidate can rebuild
// from staging. Source staging and merge memory are preserved.
func clearCanonical(tx *sql.Tx) error {
	for _, table := range []string{
		"aliases", "facts", "relations", "prices", "documents",
		"entity_sources",
		"ship_profiles", "item_profiles", "mission_profiles", "blueprint_profiles", "location_directory",
	} {
		if _, err := tx.Exec("DELETE FROM " + table); err != nil {
			return err
		}
	}
	_, err := tx.Exec("DELETE FROM entities")
	return err
}

func rebuildCanonical(tx *sql.Tx, data stagedData, align *alignResult, activeVer string) (rebuildStats, error) {
	var stats rebuildStats
	var err error
	if stats.Aliases, err = rebuildAliases(tx, data.Aliases, align); err != nil {
		return stats, err
	}
	if stats.Facts, err = rebuildFacts(tx, data.Facts, align, activeVer); err != nil {
		return stats, err
	}
	if stats.Relations, err = rebuildRelations(tx, data.Relations, align, activeVer); err != nil {
		return stats, err
	}
	if stats.Prices, err = rebuildPrices(tx, data.Prices, align, activeVer); err != nil {
		return stats, err
	}
	if stats.Documents, err = rebuildDocuments(tx, data.Docs, align); err != nil {
		return stats, err
	}
	if err = rebuildEntitySources(tx, align.Groups); err != nil {
		return stats, err
	}
	// Alias collision flag for ResolveName ordering.
	if _, err := tx.Exec(`
		UPDATE aliases SET is_ambiguous = 1
		WHERE lower(alias) IN (
		  SELECT lower(alias) FROM aliases
		  GROUP BY lower(alias) HAVING COUNT(DISTINCT entity_id) > 1
		)
	`); err != nil {
		return stats, err
	}
	stats.Entities = len(align.Groups)
	return stats, nil
}

func canonicalFactKey(key string) string {
	key = strings.TrimSpace(key)
	switch key {
	case "cargo_capacity", "cargo":
		return "cargo_scu"
	case "craft_time":
		return "craft_time_seconds"
	}
	return key
}

func resolveDocTarget(align *alignResult, d stagedDoc) (int64, bool) {
	kinds := []string{d.TargetKind, "ship", "commodity", "item", "blueprint", "location"}
	for _, kind := range kinds {
		if kind == "" {
			continue
		}
		key := NormalizeCanonicalKey(kind, d.Title)
		if id, ok := align.ByKey[kind+"/"+key]; ok {
			return id, true
		}
	}
	return 0, false
}

func buildLocDictionary(tx *sql.Tx, data stagedData, align *alignResult) (int, error) {
	// Aggregate all candidate Chinese names per ini_key first so multiple
	// global.ini keys sharing the same English name never overwrite each other
	// within a single consolidate run or emit spurious localization_legacy rows.
	type dictEntry struct {
		kind       string
		en         string
		candidates map[string]struct{}
		entityIDs  map[int64]struct{}
	}
	entries := map[string]*dictEntry{}
	for _, a := range data.Aliases {
		if a.Lang != "zh" || a.Source != "localization" {
			continue
		}
		en := strings.TrimSpace(a.EnName)
		zh := strings.TrimSpace(a.Alias)
		if en == "" || zh == "" || en == zh {
			continue
		}
		if len(en) > 80 || len(zh) > 80 || strings.Contains(zh, "\n") {
			continue
		}
		kind := a.Kind
		switch kind {
		case "ship", "commodity":
		default:
			kind = "item"
		}
		iniKey := "loc:" + strings.ToLower(en) + "|" + kind
		e := entries[iniKey]
		if e == nil {
			e = &dictEntry{
				kind:       kind,
				en:         en,
				candidates: map[string]struct{}{},
				entityIDs:  map[int64]struct{}{},
			}
			entries[iniKey] = e
		}
		e.candidates[zh] = struct{}{}
		if align != nil {
			if g := align.BySrc[srcKey{a.Source, a.Kind, a.SourceUID}]; g != nil {
				e.entityIDs[g.ID] = struct{}{}
			}
		}
	}

	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	lookupOld, err := tx.Prepare(`SELECT zh_name FROM loc_dictionary WHERE ini_key = ?`)
	if err != nil {
		return 0, err
	}
	defer lookupOld.Close()
	stmt, err := tx.Prepare(`
		INSERT INTO loc_dictionary (ini_key, kind_hint, en_name, zh_name)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(ini_key) DO UPDATE SET
			en_name = excluded.en_name,
			zh_name = excluded.zh_name
		WHERE loc_dictionary.zh_name != excluded.zh_name
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	legacyStmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO aliases (entity_id, alias, lang, source)
		VALUES (?, ?, 'zh', 'localization_legacy')
	`)
	if err != nil {
		return 0, err
	}
	defer legacyStmt.Close()

	count := 0
	for _, iniKey := range keys {
		e := entries[iniKey]
		cands := make([]string, 0, len(e.candidates))
		for c := range e.candidates {
			cands = append(cands, c)
		}
		sort.Slice(cands, func(i, j int) bool {
			ri := utf8.RuneCountInString(cands[i])
			rj := utf8.RuneCountInString(cands[j])
			if ri != rj {
				return ri < rj
			}
			return cands[i] < cands[j]
		})
		bestZH := cands[0]

		var prevZH string
		_ = lookupOld.QueryRow(iniKey).Scan(&prevZH)
		res, err := stmt.Exec(iniKey, e.kind, e.en, bestZH)
		if err != nil {
			return count, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			count++
			if _, stillCurrent := e.candidates[prevZH]; prevZH != "" && prevZH != bestZH && !stillCurrent {
				for eid := range e.entityIDs {
					_, _ = legacyStmt.Exec(eid, prevZH)
				}
			}
		}
	}
	return count, nil
}

func writeConsolidateReport(tx *sql.Tx, opts ConsolidateOptions, res *ConsolidateResult, align *alignResult, data stagedData) (map[string]any, error) {
	counts := map[string]any{
		"src_entities":  res.SourceEntities,
		"src_aliases":   len(data.Aliases),
		"src_facts":     len(data.Facts),
		"src_relations": len(data.Relations),
		"src_prices":    len(data.Prices),
		"src_documents": len(data.Docs),
		"entities":      res.Entities,
		"aliases":       res.Aliases,
		"facts":         res.Facts,
		"relations":     res.Relations,
		"prices":        res.Prices,
		"documents":     res.Documents,
		"dictionary":    res.Dictionary,
	}
	report := map[string]any{
		"generated_at":          utcNow(),
		"counts":                counts,
		"dropped_entities":      align.Dropped,
		"merge_decisions":       len(align.Merges),
		"ambiguous_short_names": align.Ambiguous,
	}

	var unmatchedShips []map[string]any
	srcStmt := "SELECT entity_id, group_concat(DISTINCT source) FROM entity_sources WHERE source != '' GROUP BY entity_id"
	byIDSources := map[int64]string{}
	rows, err := tx.Query(srcStmt)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var sources string
		if err := rows.Scan(&id, &sources); err == nil {
			byIDSources[id] = sources
		}
	}
	rows.Close()
	var moduleExemptions []map[string]any
	var orphanBlueprints []string
	var missingCommodityPrices []string
	for _, g := range align.Groups {
		sources := byIDSources[g.ID]
		switch g.Kind {
		case "ship":
			for _, m := range g.Members {
				if ShipModuleName(m.RawName) {
					moduleExemptions = append(moduleExemptions, map[string]any{
						"name": m.RawName, "source": m.Source, "entity_id": g.ID,
					})
					break
				}
			}
			if !strings.Contains(sources, "scw_api") {
				unmatchedShips = append(unmatchedShips, map[string]any{
					"name": g.Name, "sources": sources, "entity_id": g.ID,
				})
			}
		case "blueprint":
			var n int
			_ = tx.QueryRow("SELECT COUNT(*) FROM relations WHERE rel_type IN ('blueprint_requires') AND from_id = ?", g.ID).Scan(&n)
			var pool int
			_ = tx.QueryRow("SELECT COUNT(*) FROM relations WHERE rel_type = 'pool_contains_blueprint' AND to_id = ?", g.ID).Scan(&pool)
			if n == 0 && pool == 0 {
				orphanBlueprints = append(orphanBlueprints, g.Name)
			}
		case "commodity":
			var n int
			_ = tx.QueryRow("SELECT COUNT(*) FROM prices WHERE commodity_entity_id = ?", g.ID).Scan(&n)
			if n == 0 {
				missingCommodityPrices = append(missingCommodityPrices, g.Name)
			}
		}
	}
	if len(unmatchedShips) > 60 {
		unmatchedShips = unmatchedShips[:60]
	}
	if len(orphanBlueprints) > 100 {
		orphanBlueprints = orphanBlueprints[:100]
	}
	if len(missingCommodityPrices) > 100 {
		missingCommodityPrices = missingCommodityPrices[:100]
	}
	report["unmatched_ships"] = unmatchedShips
	report["module_exemptions"] = moduleExemptions
	report["orphan_blueprints"] = orphanBlueprints
	report["commodities_without_prices"] = missingCommodityPrices

	var ambiguous []map[string]any
	rows, err = tx.Query(`
		SELECT alias, COUNT(DISTINCT entity_id) AS n FROM aliases
		WHERE is_ambiguous = 1 GROUP BY lower(alias) ORDER BY n DESC LIMIT 50
	`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var alias string
		var n int
		if err := rows.Scan(&alias, &n); err == nil {
			ambiguous = append(ambiguous, map[string]any{"alias": alias, "entities": n})
		}
	}
	rows.Close()
	report["ambiguous_aliases"] = ambiguous

	path := reportPath(opts)
	if err := writeJSONFile(path, report); err != nil {
		return nil, err
	}
	return report, nil
}

func writeJSONFile(path string, v any) error {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o644)
}
