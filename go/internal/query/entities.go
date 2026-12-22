package query

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

var compactFactKeys = map[string]struct{}{
	"reward_uec": {}, "cost_uec": {}, "cooldown": {}, "abandoned_cooldown": {},
	"lifetime": {}, "reputation_min": {}, "reputation_rank": {}, "reputation_max": {},
	"reputation_rank_max": {}, "pyro_regions": {}, "site_pool": {}, "site_pool_by_region": {},
	"enemy_min": {}, "enemy_max": {}, "mission_type": {}, "category": {}, "contractor": {}, "systems": {},
	"illegal": {}, "can_be_shared": {}, "once_only": {}, "can_reaccept_after_abandoning": {},
	"can_reaccept_after_failing": {}, "hauling_orders_json": {}, "prerequisites_json": {},
	"cargo_scu": {}, "cargo_capacity": {}, "manufacturer": {}, "manufacturer_code": {},
	"size": {}, "size_zh": {}, "type": {}, "type_zh": {}, "career": {}, "career_zh": {}, "foci": {}, "foci_zh": {},
	"production_status": {}, "production_status_zh": {}, "mass": {}, "mass_total": {}, "weight": {},
	"hardpoints_json": {}, "item_type": {}, "sub_type": {}, "grade": {}, "class": {},
	"key_stats_json": {}, "is_craftable": {}, "is_lootable": {}, "refinery_top_stations": {},
	"craft_time_seconds": {}, "craft_time_label": {}, "entity_class": {},
	"description": {}, "description_zh": {},
	"location_type": {}, "system": {}, "planet": {}, "moon": {},
	"cooldown_unit": {}, "lifetime_unit": {}, "region_tag": {}, "difficulty_band": {}, "debug_name": {},
	"pool_name": {}, "race": {},
}

var relationPriority = map[string]int{
	"blueprint_requires": 0, "crafts": 0, "mission_reward_blueprint_pool": 1,
	"pool_contains_blueprint": 2, "blueprint_used_in": 3,
	"mission_spawns_ship": 4, "mission_cargo": 5, "mission_rep_reward": 6,
	"mission_faction": 7, "mission_requires_mission": 8,
	"mission_reward_item": 9, "located_in": 10, "terminal_located_at": 11,
	"mission_location": 20,
}

var entityPriority = map[string]int{
	"ship": 0, "mission": 1, "blueprint": 2, "blueprint_pool": 3,
	"commodity": 4, "item": 5, "faction": 6,
}

// EntityFacts returns a canonical entity with facts, aliases, relations,
// per-source lineage, linked wiki docs and a price summary.
func EntityFacts(db *sql.DB, nameOrID string, detail string) (map[string]any, error) {
	text := strings.TrimSpace(nameOrID)
	if text == "" {
		return nil, nil
	}
	mode := strings.ToLower(strings.TrimSpace(detail))
	if mode != "compact" && mode != "full" {
		mode = "compact"
	}

	entity, err := resolveEntityForFacts(db, text)
	if err != nil || entity == nil {
		return nil, err
	}
	entityID := asInt64(entity["id"])
	if entityID == 0 {
		return nil, nil
	}

	facts, err := loadEntityFacts(db, entityID)
	if err != nil {
		return nil, err
	}
	aliases, err := loadEntityAliases(db, entityID)
	if err != nil {
		return nil, err
	}
	relations, err := loadEntityRelations(db, entityID)
	if err != nil {
		return nil, err
	}
	sources, err := loadEntitySources(db, entityID)
	if err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		if primary := anyx.String(entity["primary_source"]); primary != "" {
			sources = []map[string]any{{"source": primary, "match_rule": "primary_source"}}
		} else {
			sources, err = loadDerivedSources(db, entityID)
			if err != nil {
				return nil, err
			}
		}
	}
	docs, err := loadEntityDocs(db, entityID, mode)
	if err != nil {
		return nil, err
	}
	pricesSummary, err := loadPriceSummary(db, entityID, anyx.String(entity["kind"]))
	if err != nil {
		return nil, err
	}

	if mode == "compact" {
		facts, aliases, relations = compactEntityPayload(facts, aliases, relations)
	}

	out := map[string]any{
		"entity":    entity,
		"aliases":   aliases,
		"facts":     facts,
		"relations": relations,
		"sources":   sources,
		"docs":      docs,
		"detail":    mode,
	}
	if pricesSummary != nil {
		out["prices_summary"] = pricesSummary
	}
	return out, nil
}

func resolveEntityForFacts(db *sql.DB, text string) (map[string]any, error) {
	if _, err := strconv.Atoi(text); err == nil {
		rows, err := db.Query(`
			SELECT id, kind, canonical_name, COALESCE(display_zh, '') AS display_zh,
			       slug, uuid, game_version, COALESCE(primary_source, '') AS primary_source
			FROM entities WHERE id = ?
		`, text)
		if err != nil {
			return nil, err
		}
		items, err := scanMaps(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		if len(items) > 0 {
			return items[0], nil
		}
	}
	matches, err := ResolveName(db, text)
	if err != nil || len(matches) == 0 {
		return nil, err
	}
	sort.SliceStable(matches, func(i, j int) bool {
		pi, okI := entityPriority[anyx.String(matches[i]["kind"])]
		if !okI {
			pi = 99
		}
		pj, okJ := entityPriority[anyx.String(matches[j]["kind"])]
		if !okJ {
			pj = 99
		}
		return pi < pj
	})
	m0 := matches[0]
	if anyx.String(m0["kind"]) == "dictionary_term" {
		return nil, nil
	}
	return map[string]any{
		"id":             m0["id"],
		"kind":           m0["kind"],
		"canonical_name": m0["canonical_name"],
		"display_zh":     m0["display_zh"],
		"slug":           m0["slug"],
		"uuid":           m0["uuid"],
		"game_version":   m0["game_version"],
		"primary_source": m0["primary_source"],
	}, nil
}

func loadEntityFacts(db *sql.DB, entityID int64) ([]map[string]any, error) {
	rows, err := db.Query(`
		SELECT key, value_text, value_num, unit, source, game_version
		FROM facts WHERE entity_id = ?
		ORDER BY key
	`, entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func loadEntityAliases(db *sql.DB, entityID int64) ([]map[string]any, error) {
	rows, err := db.Query(`
		SELECT alias, lang, source FROM aliases WHERE entity_id = ?
		ORDER BY is_ambiguous, alias
	`, entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func loadEntityRelations(db *sql.DB, entityID int64) ([]map[string]any, error) {
	rows, err := db.Query(`
		SELECT rel.id, rel.rel_type, rel.qty, rel.meta_json, rel.source, rel.game_version,
		       rel.from_id, rel.to_id,
		       fe.canonical_name AS from_name, fe.kind AS from_kind,
		       te.canonical_name AS to_name, te.kind AS to_kind
		FROM relations rel
		JOIN entities fe ON fe.id = rel.from_id
		JOIN entities te ON te.id = rel.to_id
		WHERE rel.from_id = ? OR rel.to_id = ?
		ORDER BY rel.rel_type, te.canonical_name
	`, entityID, entityID)
	if err != nil {
		return nil, err
	}
	relMaps, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	relations := make([]map[string]any, 0, len(relMaps))
	for _, item := range relMaps {
		meta := item["meta_json"]
		delete(item, "meta_json")
		if meta != nil && anyx.String(meta) != "" {
			var parsed any
			if err := json.Unmarshal([]byte(anyx.String(meta)), &parsed); err == nil {
				item["meta"] = parsed
			} else {
				item["meta"] = meta
			}
		}
		relations = append(relations, item)
	}
	return relations, nil
}

func loadEntitySources(db *sql.DB, entityID int64) ([]map[string]any, error) {
	rows, err := db.Query(`
		SELECT source, source_uid, raw_name, game_version, match_rule
		FROM entity_sources WHERE entity_id = ?
		ORDER BY source, source_uid
	`, entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

// loadDerivedSources infers provenance on databases that were never
// consolidated (tests, freshly synced installs).
func loadDerivedSources(db *sql.DB, entityID int64) ([]map[string]any, error) {
	rows, err := db.Query(`
		SELECT DISTINCT source FROM (
		  SELECT source FROM facts WHERE entity_id = ?
		  UNION SELECT source FROM aliases WHERE entity_id = ?
		  UNION SELECT source FROM relations WHERE from_id = ? OR to_id = ?
		  UNION SELECT source FROM documents WHERE entity_id = ?
		) WHERE source != ''
		ORDER BY source
	`, entityID, entityID, entityID, entityID, entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items, err := scanMaps(rows)
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		item["match_rule"] = "legacy_projection"
	}
	return items, nil
}

func loadEntityDocs(db *sql.DB, entityID int64, mode string) ([]map[string]any, error) {
	limit := 1
	if mode == "full" {
		limit = 10
	}
	rows, err := db.Query(`
		SELECT id, title, COALESCE(url, '') AS url, source, game_version,
		       substr(body, 1, 300) AS summary
		FROM documents WHERE entity_id = ?
		ORDER BY id LIMIT ?
	`, entityID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

// loadPriceSummary keeps price freshness independent from the entity's primary
// source: a UEX 3.24.2 quote must stay stale even when the ship row is scw-live.
func loadPriceSummary(db *sql.DB, entityID int64, kind string) (map[string]any, error) {
	if kind != "ship" && kind != "commodity" && kind != "item" {
		return nil, nil
	}
	rows, err := db.Query(`
		SELECT p.side, p.price, p.scu_available, COALESCE(p.reported_at, '') AS reported_at,
		       p.source, p.game_version, t.canonical_name AS terminal
		FROM prices p
		JOIN entities t ON t.id = p.terminal_entity_id
		WHERE p.commodity_entity_id = ?
		ORDER BY p.side ASC, p.price ASC
	`, entityID)
	if err != nil {
		return nil, err
	}
	items, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	if snap := overlayActive(db); snap != nil {
		if ovRows := overlayEntityPriceRows(snap, entityID); len(ovRows) > 0 {
			items = ovRows
		}
	}
	if len(items) == 0 {
		return nil, nil
	}
	live, _ := LiveGameVersion(db)
	out := map[string]any{"as_of": live}
	for _, row := range items {
		side := anyx.String(row["side"])
		cur, exists := out[side].(map[string]any)
		if side == "buy" || side == "rent" {
			if exists && anyx.Float(cur["price"]) <= anyx.Float(row["price"]) {
				continue
			}
		} else {
			if exists && anyx.Float(cur["price"]) >= anyx.Float(row["price"]) {
				continue
			}
		}
		gv := anyx.String(row["game_version"])
		out[side] = map[string]any{
			"price":              row["price"],
			"scu_available":      row["scu_available"],
			"terminal":           row["terminal"],
			"reported_at":        row["reported_at"],
			"source":             row["source"],
			"game_version":       gv,
			"as_of":              live,
			"stale":              IsStaleVsLive(live, gv),
			"version_comparable": IsComparableGameVersion(gv),
		}
	}
	return out, nil
}

func compactEntityPayload(facts, aliases, relations []map[string]any) ([]map[string]any, []map[string]any, []map[string]any) {
	filtered := make([]map[string]any, 0)
	for _, f := range facts {
		if _, ok := compactFactKeys[anyx.String(f["key"])]; ok {
			filtered = append(filtered, f)
		}
	}
	if len(filtered) == 0 {
		if len(facts) > 20 {
			facts = facts[:20]
		}
	} else {
		facts = filtered
	}
	// Compact context keeps descriptions as a short excerpt.
	for _, f := range facts {
		key := anyx.String(f["key"])
		if key != "description" && key != "description_zh" {
			continue
		}
		if text := anyx.String(f["value_text"]); len(text) > 300 {
			f["value_text"] = text[:300] + "…"
		}
	}
	if len(aliases) > 8 {
		aliases = aliases[:8]
	}
	return facts, aliases, compactRelations(relations)
}

// compactRelations keeps a quota per relation type so a mission's 40+
// mission_location edges cannot push blueprint rewards out of the context.
func compactRelations(relations []map[string]any) []map[string]any {
	if len(relations) == 0 {
		return relations
	}
	prio := func(relType string) int {
		if p, ok := relationPriority[relType]; ok {
			return p
		}
		return 15
	}
	sorted := append([]map[string]any{}, relations...)
	sort.SliceStable(sorted, func(i, j int) bool {
		pi := prio(anyx.String(sorted[i]["rel_type"]))
		pj := prio(anyx.String(sorted[j]["rel_type"]))
		if pi != pj {
			return pi < pj
		}
		ti := anyx.String(sorted[i]["rel_type"])
		tj := anyx.String(sorted[j]["rel_type"])
		if ti != tj {
			return ti < tj
		}
		return anyx.String(sorted[i]["to_name"]) < anyx.String(sorted[j]["to_name"])
	})
	types := map[string]struct{}{}
	for _, rel := range sorted {
		types[anyx.String(rel["rel_type"])] = struct{}{}
	}
	// Narrow graphs keep the legacy 20-row context; mixed graphs (a mission with
	// 40+ locations plus one reward pool) get a per-type quota so high-signal
	// edges are never pushed out.
	perType := 20
	budget := 20
	if len(types) > 2 {
		perType = 4
		budget = 36
	}
	counts := map[string]int{}
	out := make([]map[string]any, 0, budget)
	for _, rel := range sorted {
		if len(out) >= budget {
			break
		}
		t := anyx.String(rel["rel_type"])
		if counts[t] >= perType {
			continue
		}
		counts[t]++
		out = append(out, rel)
	}
	return out
}
