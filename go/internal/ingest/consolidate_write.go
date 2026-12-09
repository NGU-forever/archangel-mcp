package ingest

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
		"ship_profiles", "mission_profiles", "blueprint_profiles", "location_directory",
	} {
		if _, err := tx.Exec("DELETE FROM " + table); err != nil {
			return err
		}
	}
	_, err := tx.Exec("DELETE FROM entities")
	return err
}

func rebuildCanonical(tx *sql.Tx, data stagedData, align *alignResult) (rebuildStats, error) {
	var stats rebuildStats

	// Aliases: keep one row per (entity, alias, language), highest-priority source.
	type aliasKey struct {
		Entity int64
		Alias  string
		Lang   string
	}
	bestAlias := map[aliasKey]stagedAlias{}
	for _, a := range data.Aliases {
		group := align.BySrc[srcKey{a.Source, a.Kind, a.SourceUID}]
		if group == nil {
			continue
		}
		alias := strings.TrimSpace(a.Alias)
		en := strings.TrimSpace(a.EnName)
		if alias == "" || en == "" {
			continue
		}
		if alias == group.Name && a.Lang == "en" {
			continue
		}
		k := aliasKey{Entity: group.ID, Alias: alias, Lang: a.Lang}
		cur, ok := bestAlias[k]
		if !ok || kindSourceRank(group.Kind, a.Source) < kindSourceRank(group.Kind, cur.Source) {
			bestAlias[k] = a
		}
	}
	aliasStmt, err := tx.Prepare("INSERT OR IGNORE INTO aliases (entity_id, alias, lang, source) VALUES (?, ?, ?, ?)")
	if err != nil {
		return stats, err
	}
	aliasKeys := make([]aliasKey, 0, len(bestAlias))
	for k := range bestAlias {
		aliasKeys = append(aliasKeys, k)
	}
	sort.Slice(aliasKeys, func(i, j int) bool {
		if aliasKeys[i].Entity != aliasKeys[j].Entity {
			return aliasKeys[i].Entity < aliasKeys[j].Entity
		}
		return aliasKeys[i].Alias < aliasKeys[j].Alias
	})
	for _, k := range aliasKeys {
		a := bestAlias[k]
		if _, err := aliasStmt.Exec(k.Entity, k.Alias, k.Lang, a.Source); err != nil {
			aliasStmt.Close()
			return stats, err
		}
		stats.Aliases++
	}
	aliasStmt.Close()

	// Facts: canonicalize synonymous keys, then keep one value per (entity, key).
	type factKey struct {
		Entity int64
		Key    string
	}
	bestFact := map[factKey]stagedFact{}
	for _, f := range data.Facts {
		group := align.BySrc[srcKey{f.Source, f.Kind, f.UID}]
		if group == nil {
			continue
		}
		key := canonicalFactKey(f.Key)
		if key == "" {
			continue
		}
		if f.ValueText == "" && f.ValueNum == nil {
			continue
		}
		k := factKey{Entity: group.ID, Key: key}
		cur, ok := bestFact[k]
		if !ok {
			bestFact[k] = f
			continue
		}
		// Higher-priority source wins; on ties prefer a non-null numeric value.
		ri := kindSourceRank(group.Kind, f.Source)
		rj := kindSourceRank(group.Kind, cur.Source)
		if ri < rj || (ri == rj && cur.ValueNum == nil && f.ValueNum != nil) {
			bestFact[k] = f
		}
	}
	factStmt, err := tx.Prepare(`
		INSERT INTO facts (entity_id, key, value_text, value_num, unit, source, game_version)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return stats, err
	}
	factKeys := make([]factKey, 0, len(bestFact))
	for k := range bestFact {
		factKeys = append(factKeys, k)
	}
	sort.Slice(factKeys, func(i, j int) bool {
		if factKeys[i].Entity != factKeys[j].Entity {
			return factKeys[i].Entity < factKeys[j].Entity
		}
		return factKeys[i].Key < factKeys[j].Key
	})
	for _, k := range factKeys {
		f := bestFact[k]
		var num any
		if f.ValueNum != nil {
			num = *f.ValueNum
		}
		if _, err := factStmt.Exec(k.Entity, k.Key, nullStr(f.ValueText), num, nullStr(f.Unit), f.Source, f.GameVersion); err != nil {
			factStmt.Close()
			return stats, err
		}
		stats.Facts++
	}
	factStmt.Close()

	// Relations: remap both endpoints, dedupe by (from, to, type) preferring the
	// higher-priority source.
	type relKey struct {
		From int64
		To   int64
		Type string
	}
	bestRel := map[relKey]stagedRelation{}
	for _, r := range data.Relations {
		from := align.BySrc[srcKey{r.Source, r.FromKind, r.FromUID}]
		to := align.BySrc[srcKey{r.Source, r.ToKind, r.ToUID}]
		if from == nil || to == nil || from.ID == to.ID {
			continue
		}
		k := relKey{From: from.ID, To: to.ID, Type: r.RelType}
		cur, ok := bestRel[k]
		if !ok || kindSourceRank(from.Kind, r.Source) < kindSourceRank(from.Kind, cur.Source) {
			bestRel[k] = r
		}
	}
	relStmt, err := tx.Prepare(`
		INSERT INTO relations (from_id, to_id, rel_type, qty, meta_json, source, game_version)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return stats, err
	}
	relKeys := make([]relKey, 0, len(bestRel))
	for k := range bestRel {
		relKeys = append(relKeys, k)
	}
	sort.Slice(relKeys, func(i, j int) bool {
		if relKeys[i].From != relKeys[j].From {
			return relKeys[i].From < relKeys[j].From
		}
		if relKeys[i].To != relKeys[j].To {
			return relKeys[i].To < relKeys[j].To
		}
		return relKeys[i].Type < relKeys[j].Type
	})
	for _, k := range relKeys {
		r := bestRel[k]
		var qty any
		if r.Qty != nil {
			qty = *r.Qty
		}
		if _, err := relStmt.Exec(k.From, k.To, k.Type, qty, nullStr(r.Meta), r.Source, r.GameVersion); err != nil {
			relStmt.Close()
			return stats, err
		}
		stats.Relations++
	}
	relStmt.Close()

	// Prices: endpoints are canonical now, so commodities/ships share one id.
	priceStmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO prices (
		  commodity_entity_id, terminal_entity_id, side, price, scu_available,
		  reported_at, source, game_version
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return stats, err
	}
	for _, p := range data.Prices {
		item := align.BySrc[srcKey{p.Source, p.ItemKind, p.ItemUID}]
		terminal := align.BySrc[srcKey{p.Source, "terminal", p.TerminalUID}]
		if item == nil || terminal == nil {
			continue
		}
		var scu any
		if p.SCU != nil {
			scu = *p.SCU
		}
		res, err := priceStmt.Exec(item.ID, terminal.ID, p.Side, p.Price, scu, nullStr(p.ReportedAt), p.Source, p.GameVersion)
		if err != nil {
			priceStmt.Close()
			return stats, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			stats.Prices++
		}
	}
	priceStmt.Close()

	// Documents: attach to the canonical entity when a target can be resolved.
	docStmt, err := tx.Prepare(`
		INSERT INTO documents (entity_id, title, url, body, source, game_version)
		VALUES (?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return stats, err
	}
	for _, d := range data.Docs {
		var entityID any
		if d.TargetKind != "" {
			if g := align.BySrc[srcKey{d.Source, d.TargetKind, d.SourceUID}]; g != nil {
				entityID = g.ID
			}
		}
		if entityID == nil {
			if id, ok := resolveDocTarget(align, d); ok {
				entityID = id
			}
		}
		if _, err := docStmt.Exec(entityID, d.Title, nullStr(d.URL), d.Body, d.Source, d.GameVersion); err != nil {
			docStmt.Close()
			return stats, err
		}
		stats.Documents++
	}
	docStmt.Close()

	// Lineage.
	srcStmt, err := tx.Prepare(`
		INSERT OR REPLACE INTO entity_sources (entity_id, source, source_uid, raw_name, game_version, match_rule)
		VALUES (?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return stats, err
	}
	for _, g := range align.Groups {
		for _, m := range g.Members {
			rule := g.Rules[srcKey{m.Source, m.Kind, m.UID}]
			if rule == "" {
				rule = "exact_name"
			}
			if _, err := srcStmt.Exec(g.ID, m.Source, m.UID, m.RawName, m.GameVersion, rule); err != nil {
				srcStmt.Close()
				return stats, err
			}
		}
	}
	srcStmt.Close()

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
	// Append-only: terms captured while a localization pseudo-entity was being
	// pruned must survive later runs, when that entity no longer exists.
	stmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO loc_dictionary (ini_key, kind_hint, en_name, zh_name)
		VALUES (?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	count := 0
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
		res, err := stmt.Exec(iniKey, kind, en, zh)
		if err != nil {
			return count, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			count++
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
