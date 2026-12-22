package query

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// QueryRelations returns relation graph edges around an entity, so dormant
// relations (mission_location, blueprint_requires, mission_spawns_ship, …) can
// be queried in both directions.
func QueryRelations(db *sql.DB, entity, relType, direction, system string, limit int) ([]map[string]any, error) {
	return QueryRelationsByKind(db, entity, "", relType, direction, system, limit)
}

// QueryRelationsByKind anchors the traversal on a specific entity kind. The
// live DB has cross-kind alias collisions (alias Checkmate -> a terminal while
// mission_location edges target the location entity), so relation cues must be
// able to say which bucket they came from.
func QueryRelationsByKind(db *sql.DB, entity, kind, relType, direction, system string, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 25
	}
	if limit > 200 {
		limit = 200
	}
	dir := strings.ToLower(strings.TrimSpace(direction))
	switch dir {
	case "", "both":
		dir = "both"
	case "inbound", "outbound":
	default:
		return nil, fmt.Errorf("invalid direction %q: must be outbound, inbound, or both", direction)
	}
	var matches []map[string]any
	var err error
	if strings.TrimSpace(kind) != "" {
		matches, err = ResolveNameByKinds(db, entity, []string{strings.TrimSpace(kind)})
	} else {
		matches, err = ResolveName(db, entity)
	}
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	seen := map[int64]bool{}
	for _, m := range matches {
		id := asInt64(m["id"])
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		rows, err := queryRelationsForID(db, id, relType, dir, limit)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(out) >= limit {
			break
		}
	}
	if sys := strings.TrimSpace(system); sys != "" {
		filtered := make([]map[string]any, 0, len(out))
		for _, row := range out {
			otherSystem := anyx.String(row["other_system"])
			otherName := anyx.String(row["to_name"])
			if anyx.String(row["direction"]) == "inbound" {
				otherName = anyx.String(row["from_name"])
			}
			if strings.Contains(strings.ToLower(otherSystem), strings.ToLower(sys)) ||
				TerminalMatchesSystem(otherName, sys) {
				filtered = append(filtered, row)
			}
		}
		out = filtered
	}
	if len(out) > limit {
		out = out[:limit]
	}
	for _, row := range out {
		delete(row, "other_system")
		if meta := anyx.String(row["meta_json"]); meta != "" {
			var parsed any
			if json.Unmarshal([]byte(meta), &parsed) == nil {
				row["meta"] = parsed
			}
		}
		delete(row, "meta_json")
	}
	enrichMissionRelationDisplays(db, out)
	return out, nil
}

func enrichMissionRelationDisplays(db *sql.DB, rows []map[string]any) {
	if db == nil || len(rows) == 0 || !hasRows(db, "mission_profiles") {
		return
	}
	ids := map[int64]bool{}
	for _, row := range rows {
		if anyx.String(row["from_kind"]) == "mission" {
			if id := asInt64(row["from_id"]); id != 0 {
				ids[id] = true
			}
		}
		if anyx.String(row["to_kind"]) == "mission" {
			if id := asInt64(row["to_id"]); id != 0 {
				ids[id] = true
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	placeholders := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids))
	for id := range ids {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	rs, err := db.Query(`
		SELECT entity_id, debug_name, COALESCE(title, '') AS title, COALESCE(title_zh, '') AS title_zh
		FROM mission_profiles WHERE entity_id IN (`+strings.Join(placeholders, ", ")+`)`, args...)
	if err != nil {
		return
	}
	defer rs.Close()
	titles := map[int64]string{}
	for rs.Next() {
		var id int64
		var debugName, title, titleZh string
		if rs.Scan(&id, &debugName, &title, &titleZh) == nil {
			titles[id] = MissionDisplayTitle(map[string]any{
				"debug_name": debugName, "title": title, "title_zh": titleZh,
			})
		}
	}
	for _, row := range rows {
		if anyx.String(row["from_kind"]) == "mission" {
			if d := titles[asInt64(row["from_id"])]; d != "" {
				row["from_display"] = d
			}
		}
		if anyx.String(row["to_kind"]) == "mission" {
			if d := titles[asInt64(row["to_id"])]; d != "" {
				row["to_display"] = d
			}
		}
	}
}

func queryRelationsForID(db *sql.DB, entityID int64, relType, direction string, limit int) ([]map[string]any, error) {
	where := ""
	whereArgs := []any{}
	switch direction {
	case "inbound":
		where = "WHERE r.to_id = ?"
		whereArgs = append(whereArgs, entityID)
	case "outbound":
		where = "WHERE r.from_id = ?"
		whereArgs = append(whereArgs, entityID)
	default:
		where = "WHERE (r.from_id = ? OR r.to_id = ?)"
		whereArgs = append(whereArgs, entityID, entityID)
	}
	if rt := strings.TrimSpace(relType); rt != "" {
		where += " AND r.rel_type = ?"
		whereArgs = append(whereArgs, rt)
	}
	// Placeholder order: CASE direction, JOIN CASE, WHERE…, LIMIT.
	args := []any{entityID, entityID}
	args = append(args, whereArgs...)
	args = append(args, limit)
	rows, err := db.Query(`
		SELECT r.id, r.rel_type, r.qty, COALESCE(r.meta_json, '') AS meta_json,
		       r.source, r.game_version,
		       fe.id AS from_id, fe.canonical_name AS from_name, fe.kind AS from_kind,
		       te.id AS to_id, te.canonical_name AS to_name, te.kind AS to_kind,
		       COALESCE(ld.system, '') AS other_system,
		       CASE WHEN r.from_id = ? THEN 'outbound' ELSE 'inbound' END AS direction
		FROM relations r
		JOIN entities fe ON fe.id = r.from_id
		JOIN entities te ON te.id = r.to_id
		LEFT JOIN location_directory ld
		  ON ld.entity_id = CASE WHEN r.from_id = ? THEN r.to_id ELSE r.from_id END
		`+where+`
		ORDER BY r.rel_type, te.canonical_name, fe.canonical_name
		LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

// FilterEntities answers attribute questions ("cargo > 100 SCU and buyable")
// through the serving tables, falling back to fact lookups on unconsolidated DBs.
func FilterEntities(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	rows, _, err := FilterEntitiesWithMeta(db, p)
	return rows, err
}

func filterMissionsFromProfiles(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	where := " WHERE 1 = 1"
	args := []any{}
	if p.System != "" {
		where += " AND COALESCE(mp.systems, '') LIKE ? COLLATE NOCASE"
		args = append(args, "%"+p.System+"%")
	}
	if p.MaxPrice != nil {
		where += " AND mp.cost_uec IS NOT NULL AND mp.cost_uec <= ?"
		args = append(args, *p.MaxPrice)
	}
	order := " ORDER BY mp.reward_uec DESC NULLS LAST"
	if p.SortBy == "reward_uec" {
		order = " ORDER BY mp.reward_uec DESC NULLS LAST"
	}
	args = append(args, p.Limit)
	rows, err := db.Query(`
		SELECT mp.entity_id AS id, 'mission' AS kind, mp.debug_name AS canonical_name,
		       mp.title, mp.title_zh, mp.contractor, mp.mission_type, mp.systems,
		       mp.reward_uec, mp.cost_uec, mp.reputation_rank, mp.reputation_min,
		       mp.can_be_shared, mp.once_only, mp.has_blueprint_reward
		FROM mission_profiles mp`+where+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func filterMissionsFromFacts(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	where := " WHERE e.kind = 'mission'"
	args := []any{}
	if p.System != "" {
		where += " AND EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'systems' AND f.value_text LIKE ? COLLATE NOCASE)"
		args = append(args, "%"+p.System+"%")
	}
	args = append(args, p.Limit)
	rows, err := db.Query(`
		SELECT e.id, 'mission' AS kind, e.canonical_name,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'contractor'), '') AS contractor,
		       (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'reward_uec') AS reward_uec,
		       (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'cost_uec') AS cost_uec
		FROM entities e`+where+" ORDER BY reward_uec DESC NULLS LAST LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func filterBlueprintsFromProfiles(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	args := []any{}
	where := " WHERE 1 = 1"
	if p.MaxPrice != nil {
		where += " AND bp.craft_time_seconds <= ?"
		args = append(args, *p.MaxPrice)
	}
	order := " ORDER BY bp.craft_time_seconds ASC NULLS LAST, bp.canonical_name"
	if p.SortBy == "craft_time" {
		order = " ORDER BY bp.craft_time_seconds ASC NULLS LAST, bp.canonical_name"
	}
	args = append(args, p.Limit)
	rows, err := db.Query(`
		SELECT bp.entity_id AS id, 'blueprint' AS kind, bp.canonical_name,
		       bp.zh_name, bp.output_name, bp.craft_time_seconds, bp.craft_time_label,
		       bp.ingredient_count, bp.pool_name, bp.mission_count, bp.sources
		FROM blueprint_profiles bp`+where+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func filterBlueprintsFromFacts(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	args := []any{}
	where := " WHERE e.kind = 'blueprint'"
	if p.MaxPrice != nil {
		where += " AND EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'craft_time_seconds' AND f.value_num <= ?)"
		args = append(args, *p.MaxPrice)
	}
	args = append(args, p.Limit)
	rows, err := db.Query(`
		SELECT e.id, 'blueprint' AS kind, e.canonical_name,
		       (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'craft_time_seconds') AS craft_time_seconds,
		       (SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'craft_time_label') AS craft_time_label
		FROM entities e`+where+" ORDER BY craft_time_seconds ASC NULLS LAST LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

// filterLocations delegates to ListLocations so sc_filter_entities(kind=location)
// is lossless with the former sc_locations tool.
func filterLocations(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	return ListLocations(db, p.Query, p.System, p.LocationType, p.Limit)
}

// BlueprintChain resolves a blueprint name then delegates to BlueprintChainByID.
func BlueprintChain(db *sql.DB, name string) (map[string]any, error) {
	matches, err := ResolveNameByKinds(db, name, []string{"blueprint"})
	if err != nil {
		return nil, err
	}
	for _, m := range matches {
		if anyx.String(m["kind"]) == "blueprint" {
			return BlueprintChainByID(db, asInt64(m["id"]))
		}
	}
	return nil, nil
}

// BlueprintChainByID returns blueprint -> materials (with market prices) ->
// obtainable pools/missions in one call. Resolving by ID avoids picking a ship
// or item when a crafted object shares the blueprint's display name.
func BlueprintChainByID(db *sql.DB, bpID int64) (map[string]any, error) {
	if bpID == 0 {
		return nil, nil
	}
	bundle, err := EntityFacts(db, strconv.FormatInt(bpID, 10), "full")
	if err != nil {
		return nil, err
	}
	if bundle == nil {
		return nil, nil
	}
	entityRow, _ := bundle["entity"].(map[string]any)
	bpName := ""
	bpZh := ""
	if entityRow != nil {
		bpName = anyx.String(entityRow["canonical_name"])
		bpZh = anyx.String(entityRow["display_zh"])
	}
	facts := anyx.Maps(bundle["facts"])
	craftTime := anyx.Float(lookupFactValue(facts, "craft_time_seconds"))
	craftLabel := anyx.String(lookupFactValue(facts, "craft_time_label"))
	poolName := anyx.String(lookupFactValue(facts, "pool_name"))

	mats, missing, err := LoadBlueprintMaterials(db, bpID)
	if err != nil {
		return nil, err
	}
	missions, err := missionsForBlueprintPool(db, bpID, poolName)
	if err != nil {
		return nil, err
	}
	obtainSource := "scmdb"
	if len(missions) == 0 {
		if fallback := parseDropMissionsFact(lookupFactValue(facts, "drop_missions_json")); len(fallback) > 0 {
			missions = fallback
			obtainSource = "sccraft"
		} else {
			obtainSource = ""
		}
	}
	var outID sql.NullInt64
	var outName, outZh string
	_ = db.QueryRow(`
		SELECT output_entity_id, COALESCE(output_name, ''), COALESCE(output_zh, '')
		FROM blueprint_profiles WHERE entity_id = ?
	`, bpID).Scan(&outID, &outName, &outZh)
	if outName == "" {
		outName = bpName
	}
	if outZh == "" {
		outZh = bpZh
	}
	var outputEntity any
	if outID.Valid {
		outputEntity = outID.Int64
	}
	bpSummary := map[string]any{
		"entity_id":          bpID,
		"name":               bpName,
		"display_zh":         bpZh,
		"output_entity_id":   outputEntity,
		"output_name":        outName,
		"output_zh":          outZh,
		"craft_time_seconds": craftTime,
		"craft_time_label":   craftLabel,
		"pool_name":          poolName,
	}
	if entityRow != nil {
		if gv := ShortLiveLabel(anyx.String(entityRow["game_version"])); gv != "" {
			bpSummary["game_version"] = gv
		}
		if ps := anyx.String(entityRow["primary_source"]); ps != "" {
			bpSummary["source"] = ps
		}
	}
	if cat := anyx.String(lookupFactValue(facts, "category")); cat != "" {
		bpSummary["category"] = cat
	}
	if tiers := lookupFactValue(facts, "tiers"); tiers != nil {
		bpSummary["tiers"] = tiers
	}
	if defOwned := anyx.String(lookupFactValue(facts, "default_owned")); defOwned != "" {
		bpSummary["default_owned"] = defOwned == "1" || strings.EqualFold(defOwned, "true")
	}
	obtain := map[string]any{
		"pool_name": poolName,
		"missions":  missions,
	}
	if obtainSource != "" {
		obtain["source"] = obtainSource
		if gv := LatestSourceGameVersion(db, obtainSource); gv != "" {
			obtain["game_version"] = gv
		}
	}
	return map[string]any{
		"blueprint":    bpSummary,
		"obtain":       obtain,
		"materials":    mats,
		"missing":      missing,
		"cost_summary": ComputeBlueprintCostSummary(mats),
	}, nil
}

func parseDropMissionsFact(raw any) []map[string]any {
	text := strings.TrimSpace(anyx.String(raw))
	if text == "" {
		return nil
	}
	var decoded []map[string]any
	if err := json.Unmarshal([]byte(text), &decoded); err != nil {
		return nil
	}
	if len(decoded) > 40 {
		decoded = decoded[:40]
	}
	return decoded
}

func missionsForBlueprintPool(db *sql.DB, bpID int64, poolName string) ([]map[string]any, error) {
	rows, err := db.Query(`
		SELECT DISTINCT e.id, e.canonical_name,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'contractor'), '') AS contractor,
		       (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'reward_uec') AS reward_uec
		FROM relations pool
		JOIN relations mission ON mission.to_id = pool.from_id
		  AND mission.rel_type = 'mission_reward_blueprint_pool'
		JOIN entities e ON e.id = mission.from_id
		WHERE pool.rel_type = 'pool_contains_blueprint' AND pool.to_id = ?
		ORDER BY reward_uec DESC NULLS LAST
		LIMIT 40
	`, bpID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func lookupFactValue(facts []map[string]any, key string) any {
	for _, f := range facts {
		if anyx.String(f["key"]) == key {
			if num := f["value_num"]; num != nil {
				return num
			}
			return f["value_text"]
		}
	}
	return nil
}
