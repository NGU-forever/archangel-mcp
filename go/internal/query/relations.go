package query

import (
	"database/sql"
	"encoding/json"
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
		return nil, nil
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
	return out, nil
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

// FilterEntitiesParams is the multi-criteria entity filter.
type FilterEntitiesParams struct {
	Kind         string
	Manufacturer string
	System       string
	Career       string
	MinCargoSCU  *float64
	MaxPrice     *float64
	BuyableOnly  bool
	SortBy       string
	Limit        int
}

// FilterEntities answers attribute questions ("cargo > 100 SCU and buyable")
// through the serving tables, falling back to fact lookups on unconsolidated DBs.
func FilterEntities(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	if p.Limit <= 0 {
		p.Limit = 20
	}
	if p.Limit > 100 {
		p.Limit = 100
	}
	switch p.Kind {
	case "ship":
		if hasRows(db, "ship_profiles") {
			return filterShipsFromProfiles(db, p)
		}
		return filterShipsFromFacts(db, p)
	case "mission":
		if hasRows(db, "mission_profiles") {
			return filterMissionsFromProfiles(db, p)
		}
		return filterMissionsFromFacts(db, p)
	case "blueprint":
		if hasRows(db, "blueprint_profiles") {
			return filterBlueprintsFromProfiles(db, p)
		}
		return filterBlueprintsFromFacts(db, p)
	case "location":
		return filterLocations(db, p)
	default:
		return []map[string]any{}, nil
	}
}

// careerFilterTerms expands a normalized career family into every label the
// profile writers may store. The live DB records cargo ships as "Transporter"
// while the extractor normalizes 运输/货船 to "Cargo", so a naive LIKE misses
// the whole family.
func careerFilterTerms(career string) []string {
	switch strings.ToLower(strings.TrimSpace(career)) {
	case "cargo":
		return []string{"Cargo", "Transporter", "Transport", "Freight", "Hauling"}
	default:
		return []string{career}
	}
}

// careerWhere builds the OR-ed career/foci predicate for ship filters.
func careerWhere(args []any, terms []string, careerCol, fociCol string) (string, []any) {
	ors := make([]string, 0, len(terms))
	for _, term := range terms {
		ors = append(ors, "COALESCE("+careerCol+", '') LIKE ? COLLATE NOCASE OR COALESCE("+fociCol+", '') LIKE ? COLLATE NOCASE")
		args = append(args, "%"+term+"%", "%"+term+"%")
	}
	return " AND (" + strings.Join(ors, " OR ") + ")", args
}

func filterShipsFromProfiles(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	where := " WHERE 1 = 1"
	args := []any{}
	if p.Manufacturer != "" {
		where += " AND sp.manufacturer LIKE ? COLLATE NOCASE"
		args = append(args, "%"+p.Manufacturer+"%")
	}
	if p.Career != "" {
		var careerSQL string
		careerSQL, args = careerWhere(args, careerFilterTerms(p.Career), "sp.career", "sp.foci")
		where += careerSQL
	}
	if p.MinCargoSCU != nil {
		where += " AND sp.cargo_scu >= ?"
		args = append(args, *p.MinCargoSCU)
	}
	if p.MaxPrice != nil {
		where += " AND sp.min_buy_price IS NOT NULL AND sp.min_buy_price <= ?"
		args = append(args, *p.MaxPrice)
	}
	if p.BuyableOnly {
		where += " AND sp.min_buy_price IS NOT NULL"
	}
	if p.System != "" {
		where += ` AND EXISTS (
		  SELECT 1 FROM prices pr JOIN location_directory ld ON ld.entity_id = pr.terminal_entity_id
		  WHERE pr.commodity_entity_id = sp.entity_id AND ld.system LIKE ? COLLATE NOCASE
		)`
		args = append(args, "%"+p.System+"%")
	}
	order := " ORDER BY sp.canonical_name"
	switch p.SortBy {
	case "cargo_scu":
		order = " ORDER BY sp.cargo_scu DESC NULLS LAST, sp.canonical_name"
	case "min_buy_price":
		order = " ORDER BY sp.min_buy_price ASC NULLS LAST, sp.canonical_name"
	}
	args = append(args, p.Limit)
	rows, err := db.Query(`
		SELECT sp.entity_id AS id, 'ship' AS kind, sp.canonical_name,
		       COALESCE(sp.zh_name, '') AS display_zh, sp.manufacturer,
		       sp.cargo_scu, sp.size, sp.career, sp.foci,
		       sp.min_buy_price, sp.min_buy_terminal, sp.buy_shop_count, sp.wiki_url
		FROM ship_profiles sp`+where+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func filterShipsFromFacts(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	where := " WHERE e.kind = 'ship'"
	args := []any{}
	if p.Manufacturer != "" {
		where += " AND EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'manufacturer' AND f.value_text LIKE ? COLLATE NOCASE)"
		args = append(args, "%"+p.Manufacturer+"%")
	}
	if p.Career != "" {
		terms := careerFilterTerms(p.Career)
		ors := make([]string, 0, len(terms))
		for _, term := range terms {
			ors = append(ors, `EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'career' AND f.value_text LIKE ? COLLATE NOCASE)
			           OR EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'foci' AND f.value_text LIKE ? COLLATE NOCASE)`)
			args = append(args, "%"+term+"%", "%"+term+"%")
		}
		where += " AND (" + strings.Join(ors, " OR ") + ")"
	}
	if p.MinCargoSCU != nil {
		where += " AND EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'cargo_scu' AND f.value_num >= ?)"
		args = append(args, *p.MinCargoSCU)
	}
	order := " ORDER BY e.canonical_name"
	if p.SortBy == "cargo_scu" {
		order = " ORDER BY (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'cargo_scu') DESC NULLS LAST, e.canonical_name"
	}
	args = append(args, p.Limit)
	rows, err := db.Query(`
		SELECT e.id, 'ship' AS kind, e.canonical_name, COALESCE(e.display_zh, '') AS display_zh,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'manufacturer'), '') AS manufacturer,
		       (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'cargo_scu') AS cargo_scu,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'size'), '') AS size,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'career'), '') AS career,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'foci'), '') AS foci,
		       (SELECT MIN(p.price) FROM prices p WHERE p.commodity_entity_id = e.id AND p.side = 'buy') AS min_buy_price
		FROM entities e`+where+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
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

func filterLocations(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	if hasRows(db, "location_directory") {
		return listLocationsFromDirectory(db, "", p.System, "", p.Limit)
	}
	return listLocationsLegacy(db, "", p.System, "", p.Limit)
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

	type material struct {
		Name           string
		Qty            *float64
		Unit           string
		IngredientKind string
		EntityID       int64
	}
	var materials []material
	rows, err := db.Query(`
		SELECT te.id, te.canonical_name, rel.qty, COALESCE(rel.meta_json, '') AS meta_json
		FROM relations rel JOIN entities te ON te.id = rel.to_id
		WHERE rel.from_id = ? AND rel.rel_type = 'blueprint_requires'
		ORDER BY te.canonical_name
	`, bpID)
	if err != nil {
		return nil, err
	}
	raw, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, err
	}
	for _, r := range raw {
		m := material{Name: anyx.String(r["canonical_name"]), EntityID: asInt64(r["id"]), Unit: "SCU", IngredientKind: "resource"}
		if r["qty"] != nil {
			q := anyx.Float(r["qty"])
			m.Qty = &q
		}
		if meta := anyx.String(r["meta_json"]); meta != "" {
			var parsed map[string]any
			if json.Unmarshal([]byte(meta), &parsed) == nil {
				if u := anyx.String(parsed["unit"]); u != "" {
					m.Unit = u
				}
				if k := anyx.String(parsed["ingredient_kind"]); k != "" {
					m.IngredientKind = k
				}
			}
		}
		materials = append(materials, m)
	}
	live, _ := LiveGameVersion(db)
	mats := make([]map[string]any, 0, len(materials))
	missing := []string{}
	for _, m := range materials {
		var qty any
		if m.Qty != nil {
			qty = *m.Qty
		}
		entry := map[string]any{
			"name": m.Name, "qty": qty, "unit": m.Unit, "ingredient_kind": m.IngredientKind,
			"entity_id": m.EntityID,
		}
		var price float64
		var terminal, gv, reported string
		err := db.QueryRow(`
			SELECT p.price, t.canonical_name, p.game_version, COALESCE(p.reported_at, '')
			FROM prices p JOIN entities t ON t.id = p.terminal_entity_id
			WHERE p.commodity_entity_id = ? AND p.side = 'buy'
			ORDER BY p.price ASC LIMIT 1
		`, m.EntityID).Scan(&price, &terminal, &gv, &reported)
		if err == nil {
			entry["best_buy_price"] = price
			entry["best_buy_terminal"] = terminal
			entry["price_source"] = "uex"
			entry["price_game_version"] = gv
			entry["price_stale"] = IsStaleVsLive(live, gv)
			entry["price_reported_at"] = reported
		} else {
			entry["missing_price"] = true
			missing = append(missing, m.Name)
		}
		mats = append(mats, entry)
	}
	missions, err := missionsForBlueprintPool(db, bpID, poolName)
	if err != nil {
		return nil, err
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
	return map[string]any{
		"blueprint": map[string]any{
			"entity_id":          bpID,
			"name":               bpName,
			"display_zh":         bpZh,
			"output_entity_id":   outputEntity,
			"output_name":        outName,
			"output_zh":          outZh,
			"craft_time_seconds": craftTime,
			"craft_time_label":   craftLabel,
			"pool_name":          poolName,
		},
		"obtain": map[string]any{
			"pool_name": poolName,
			"missions":  missions,
		},
		"materials": mats,
		"missing":   missing,
	}, nil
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
