package orchestrate

import (
	"database/sql"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

// autoFollowup executes deterministic follow-ups the host would otherwise have
// to request in a second MCP round: dictionary entity facts + wiki docs, and a
// one-level parent/child location expansion when the direct scope is empty.
func autoFollowup(db *sql.DB, st *State) {
	if st == nil || st.Status == StatusNotFact || st.Status == StatusFailed {
		return
	}
	notes := []string{}
	if ensureDictionaryEvidence(db, st) {
		notes = append(notes, "dictionary_entity_facts", "dictionary_search_docs")
	}
	if expandLocationScope(db, st) {
		notes = append(notes, "location_scope_expanded")
	}
	if len(notes) == 0 {
		return
	}
	st.FollowupNotes = append(st.FollowupNotes, notes...)
	st.Meta["auto_followup"] = st.FollowupNotes
}

// ensureDictionaryEvidence inlines EntityFacts + SearchDocs for a dictionary
// term so audit never has to emit a redundant sc_entity_facts next_call.
func ensureDictionaryEvidence(db *sql.DB, st *State) bool {
	if db == nil {
		return false
	}
	name, kind := dictionaryTermFor(st)
	if name == "" {
		return false
	}
	if evidenceHasEntityFacts(st, name) {
		return false
	}
	added := false
	if bundle, err := query.EntityFacts(db, name, "compact"); err == nil && bundle != nil {
		st.Evidence = append(st.Evidence, map[string]any{
			"id": "auto-dictionary-facts", "tool": "sc_entity_facts",
			"ok": true, "data": bundle,
		})
		added = true
	}
	if docs, err := query.SearchDocs(db, name, 3); err == nil && len(docs) > 0 {
		st.Evidence = append(st.Evidence, map[string]any{
			"id": "auto-dictionary-docs", "tool": "sc_search_docs",
			"ok": true, "data": docs,
		})
		added = true
	}
	if st.Meta != nil {
		st.Meta["dictionary_kind_hint"] = kind
	}
	return added
}

func dictionaryTermFor(st *State) (name, kind string) {
	for _, binding := range st.ExtraBindings {
		if binding.Kind == "dictionary_term" && binding.CanonicalName != "" {
			return binding.CanonicalName, binding.Kind
		}
	}
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != "sc_resolve_name" {
			continue
		}
		for _, row := range anyx.Maps(ev["data"]) {
			if asString(row["kind"]) == "dictionary_term" {
				if name := asString(row["canonical_name"]); name != "" {
					return name, asString(row["kind_hint"])
				}
			}
		}
	}
	if st.Route != nil {
		for _, row := range st.Route.EntitiesByKind["dictionary_term"] {
			if name := asString(row["canonical_name"]); name != "" {
				return name, asString(row["kind_hint"])
			}
		}
	}
	return "", ""
}

func evidenceHasEntityFacts(st *State, canonical string) bool {
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != "sc_entity_facts" {
			continue
		}
		bundle, ok := ev["data"].(map[string]any)
		if !ok {
			continue
		}
		entity, _ := bundle["entity"].(map[string]any)
		if asString(entity["canonical_name"]) == canonical {
			return true
		}
	}
	return false
}

type locationAnchor struct {
	ID   int64
	Name string
	Kind string
}

// expandLocationScope walks one level down (children) or up (parent + its other
// children) when a location-scoped question produced no direct rows.
func expandLocationScope(db *sql.DB, st *State) bool {
	if db == nil || !tableHasRows(db, "location_directory") || !shouldExpandLocation(st) {
		return false
	}
	anchor, ok := resolveLocationAnchor(db, st)
	if !ok {
		return false
	}
	rows, scope, expandedAnchor := locationExpansionRows(db, anchor)
	if len(rows) == 0 {
		return false
	}
	st.Evidence = append(st.Evidence, map[string]any{
		"id": "auto-location-scope", "tool": "sc_locations", "ok": true,
		"data": rows,
		"meta": map[string]any{
			"scope_expanded": scope, "anchor": anchor.Name,
			"expanded_to": expandedAnchor.Name,
		},
	})
	appendExpandedMissionRelations(db, st, expandedAnchor)
	st.ScopeExpanded = true
	st.Meta["scope_expanded"] = scope
	st.Warnings = anyx.AppendUnique(st.Warnings,
		"地点 "+anchor.Name+" 无直属结果，已沿上下级扩展一次（"+scope+"）")
	return true
}

func hasLocationDirectory(db *sql.DB) bool {
	return tableHasRows(db, "location_directory")
}

func shouldExpandLocation(st *State) bool {
	if st == nil || st.Route == nil {
		return false
	}
	switch st.Primary {
	case "ship_stats", "ship_buy", "loadout", "mining", "blueprint", "crafting":
		return false
	}
	if locationAnchorName(st) == "" {
		return false
	}
	return locationScopedEvidenceEmpty(st)
}

func locationScopedEvidenceEmpty(st *State) bool {
	tools := []string{"sc_list_missions", "sc_query_relations", "sc_terminal_prices", "sc_best_prices", "sc_locations", "sc_filter_entities"}
	sawRelevant := false
	for _, ev := range st.Evidence {
		tool := asString(ev["tool"])
		if !containsStr(tools, tool) {
			continue
		}
		sawRelevant = true
		if len(anyx.Maps(ev["data"])) > 0 {
			return false
		}
	}
	return sawRelevant || st.Route.QueryShape == query.ShapeAttributeFilter
}

func locationAnchorName(st *State) string {
	for _, key := range []string{"location", "terminal"} {
		if v := asString(st.Slots[key]); v != "" {
			return v
		}
	}
	for _, kind := range []string{"location", "terminal"} {
		for _, row := range st.Route.EntitiesByKind[kind] {
			if name := asString(row["canonical_name"]); name != "" {
				return name
			}
		}
	}
	return ""
}

func resolveLocationAnchor(db *sql.DB, st *State) (locationAnchor, bool) {
	for _, kind := range []string{"location", "terminal"} {
		if name := asString(st.Slots[kind]); name != "" {
			if anchor, ok := lookupLocationAnchor(db, name, kind); ok {
				return anchor, true
			}
		}
	}
	if st.Route != nil {
		for _, kind := range []string{"location", "terminal"} {
			for _, row := range st.Route.EntitiesByKind[kind] {
				name := asString(row["canonical_name"])
				if name == "" {
					continue
				}
				if anchor, ok := lookupLocationAnchor(db, name, kind); ok {
					return anchor, true
				}
			}
		}
	}
	return locationAnchor{}, false
}

func lookupLocationAnchor(db *sql.DB, name, kind string) (locationAnchor, bool) {
	kinds := []string{kind}
	if kind == "terminal" {
		kinds = append(kinds, "location")
	} else if kind == "location" {
		kinds = append(kinds, "terminal")
	}
	var matches []map[string]any
	for _, candidate := range kinds {
		found, err := query.ResolveNameByKinds(db, name, []string{candidate})
		if err != nil {
			return locationAnchor{}, false
		}
		for _, m := range found {
			if anyx.String(m["kind"]) == candidate {
				matches = append(matches, m)
			}
		}
	}
	for _, m := range matches {
		id := int64(0)
		switch v := m["id"].(type) {
		case int64:
			id = v
		case float64:
			id = int64(v)
		case int:
			id = int64(v)
		}
		if id == 0 {
			continue
		}
		var exists int
		if db.QueryRow(`SELECT COUNT(*) FROM location_directory WHERE entity_id = ?`, id).Scan(&exists) != nil || exists == 0 {
			continue
		}
		return locationAnchor{ID: id, Name: asString(m["canonical_name"]), Kind: kind}, true
	}
	return locationAnchor{}, false
}

func locationExpansionRows(db *sql.DB, anchor locationAnchor) ([]map[string]any, string, locationAnchor) {
	children := locationChildren(db, anchor.ID)
	if len(children) > 0 {
		return children, "children", anchor
	}
	parent, ok := locationParent(db, anchor.ID)
	if !ok {
		return nil, "", anchor
	}
	rows := []map[string]any{parent}
	rows = append(rows, locationChildren(db, parentID(parent))...)
	return rows, "parent", locationAnchor{ID: parentID(parent), Name: asString(parent["canonical_name"]), Kind: "location"}
}

func locationChildren(db *sql.DB, parentID int64) []map[string]any {
	if parentID == 0 {
		return nil
	}
	rows, err := db.Query(`
		SELECT ld.entity_id AS id, ld.entity_kind AS kind, ld.canonical_name,
		       COALESCE(ld.zh_name, '') AS display_zh, COALESCE(ld.location_type, '') AS location_type,
		       COALESCE(ld.system, '') AS system, COALESCE(ld.planet, '') AS planet,
		       COALESCE(ld.moon, '') AS moon, ld.parent_location_id,
		       ld.has_trade_prices, ld.mission_count
		FROM location_directory ld
		WHERE ld.parent_location_id = ?
		ORDER BY ld.has_trade_prices DESC, ld.canonical_name
		LIMIT 20`, parentID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	items, _ := scanMapRows(rows)
	return items
}

func locationParent(db *sql.DB, childID int64) (map[string]any, bool) {
	rows, err := db.Query(`
		SELECT p.entity_id AS id, p.entity_kind AS kind, p.canonical_name,
		       COALESCE(p.zh_name, '') AS display_zh, COALESCE(p.location_type, '') AS location_type,
		       COALESCE(p.system, '') AS system, COALESCE(p.planet, '') AS planet,
		       COALESCE(p.moon, '') AS moon, p.parent_location_id,
		       p.has_trade_prices, p.mission_count
		FROM location_directory c
		JOIN location_directory p ON p.entity_id = c.parent_location_id
		WHERE c.entity_id = ? LIMIT 1`, childID)
	if err != nil {
		return nil, false
	}
	defer rows.Close()
	items, _ := scanMapRows(rows)
	if len(items) == 0 {
		return nil, false
	}
	return items[0], true
}

func parentID(row map[string]any) int64 {
	switch v := row["id"].(type) {
	case int64:
		return v
	case float64:
		return int64(v)
	case int:
		return int64(v)
	}
	return 0
}

// appendExpandedMissionRelations reruns the mission_location inbound traversal
// against the expanded location so the mission projector sees real rows.
func appendExpandedMissionRelations(db *sql.DB, st *State, anchor locationAnchor) {
	if st.Primary != "mission_money" && st.Primary != "mission_rep" && st.Primary != "other" {
		return
	}
	if anchor.Name == "" {
		return
	}
	rows, err := query.QueryRelationsByKind(db, anchor.Name, anchor.Kind, "mission_location", "inbound", "", 25)
	if err != nil || len(rows) == 0 {
		return
	}
	st.Evidence = append(st.Evidence, map[string]any{
		"id": "auto-location-missions", "tool": "sc_query_relations", "ok": true,
		"data": rows, "meta": map[string]any{"scope_expanded": true, "anchor": anchor.Name},
	})
}
