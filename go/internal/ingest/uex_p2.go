package ingest

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

func loadUexTerminalMap(conn DBTX, gameVersion string, terminals []map[string]any) map[int]int64 {
	out := map[int]int64{}
	for _, t := range terminals {
		uexID, ok := asIntID(t["id"])
		name := anyx.First(anyx.String(t["name"]), anyx.String(t["displayname"]), anyx.String(t["nickname"]))
		if !ok || name == "" {
			continue
		}
		if id, err := UpsertEntity(conn, "terminal", name, gameVersion, anyx.String(t["code"]), fmt.Sprintf("uex-terminal-%d", uexID)); err == nil {
			out[uexID] = id
		}
	}
	return out
}

func resolveUexTerminal(conn DBTX, termMap map[int]int64, uexID int, name, gv string) (int64, bool) {
	if id, ok := termMap[uexID]; ok {
		return id, true
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, false
	}
	id, err := UpsertEntity(conn, "terminal", name, gv, "", fmt.Sprintf("uex-terminal-%d", uexID))
	if err != nil {
		return 0, false
	}
	termMap[uexID] = id
	_ = UpsertAlias(conn, id, name, "en", uexSource)
	return id, true
}

func applyUexVehicleRentals(conn DBTX, runID int64, gv string, terminals, vehicles, rentals []map[string]any) (int, error) {
	if len(rentals) == 0 {
		return 0, nil
	}
	termMap := loadUexTerminalMap(conn, gv, terminals)
	shipMap := map[int]int64{}
	for _, v := range vehicles {
		uexID, ok := asIntID(v["id"])
		name := anyx.String(v["name"])
		nameFull := anyx.First(anyx.String(v["name_full"]), name)
		if !ok || name == "" {
			continue
		}
		if shipID, found := findExistingShipID(conn, nameFull, name); found {
			shipMap[uexID] = shipID
		}
	}
	count := 0
	for _, r := range rentals {
		vUEX, okV := asIntID(r["id_vehicle"])
		tUEX, okT := asIntID(r["id_terminal"])
		rent := maybeFloat(r["price_rent"])
		if !okV || !okT || rent == nil || *rent <= 0 {
			continue
		}
		shipID, hasS := shipMap[vUEX]
		if !hasS {
			if vname := anyx.String(r["vehicle_name"]); vname != "" {
				if id, found := findExistingShipID(conn, vname); found {
					shipMap[vUEX] = id
					shipID = id
					hasS = true
				}
			}
		}
		termID, hasT := resolveUexTerminal(conn, termMap, tUEX, anyx.String(r["terminal_name"]), gv)
		if !hasS || !hasT {
			continue
		}
		reported := anyx.First(anyx.String(r["date_modified"]), anyx.String(r["date_added"]))
		if err := ReplacePrice(conn, shipID, termID, "rent", *rent, uexSource, gv, runID, nil, reported); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func loadExistingItemIndex(conn DBTX) (map[string]int64, map[string]int64) {
	byUUID := map[string]int64{}
	byName := map[string]int64{}
	rows, err := conn.Query(`SELECT id, canonical_name, COALESCE(uuid, '') FROM entities WHERE kind = 'item'`)
	if err != nil {
		return byUUID, byName
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name, uid string
		if err := rows.Scan(&id, &name, &uid); err != nil {
			continue
		}
		if k := strings.ToLower(strings.TrimSpace(name)); k != "" {
			byName[k] = id
		}
		if u := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(uid), "scw-item-")); u != "" {
			byUUID[u] = id
		}
	}
	return byUUID, byName
}

// applyUexItemPrices attaches UEX shop buy prices ONLY to items already present
// in entities (kind='item'), avoiding clothing/food clutter while populating
// item_profiles.min_buy_price and min_buy_terminal.
func applyUexItemPrices(conn DBTX, runID int64, gv string, terminals, itemPrices []map[string]any) (int, error) {
	if len(itemPrices) == 0 {
		return 0, nil
	}
	byUUID, byName := loadExistingItemIndex(conn)
	if len(byUUID) == 0 && len(byName) == 0 {
		return 0, nil
	}
	termMap := loadUexTerminalMap(conn, gv, terminals)
	count := 0
	for _, p := range itemPrices {
		buy := maybeFloat(p["price_buy"])
		if buy == nil || *buy <= 0 {
			continue
		}
		tUEX, okT := asIntID(p["id_terminal"])
		if !okT {
			continue
		}
		var itemID int64
		var okI bool
		if u := strings.ToLower(strings.TrimSpace(anyx.String(p["item_uuid"]))); u != "" {
			itemID, okI = byUUID[u]
		}
		if !okI {
			if n := strings.ToLower(strings.TrimSpace(anyx.String(p["item_name"]))); n != "" {
				itemID, okI = byName[n]
			}
		}
		if !okI {
			continue
		}
		termID, okTerm := resolveUexTerminal(conn, termMap, tUEX, anyx.String(p["terminal_name"]), gv)
		if !okTerm {
			continue
		}
		reported := anyx.First(anyx.String(p["date_modified"]), anyx.String(p["date_added"]))
		if err := ReplacePrice(conn, itemID, termID, "buy", *buy, uexSource, gv, runID, nil, reported); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

type refineryBonusEntry struct {
	label string
	val   float64
}

func formatRefineryBonuses(entries []refineryBonusEntry, limit int) string {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].val != entries[j].val {
			return entries[i].val > entries[j].val
		}
		return entries[i].label < entries[j].label
	})
	if len(entries) > limit {
		entries = entries[:limit]
	}
	parts := make([]string, 0, len(entries))
	for _, e := range entries {
		sign := ""
		if e.val > 0 {
			sign = "+"
		}
		parts = append(parts, fmt.Sprintf("%s (%s%.0f%%)", e.label, sign, e.val))
	}
	return strings.Join(parts, ", ")
}

func findCommodityByName(conn DBTX, name string) (int64, bool) {
	candidates := []string{strings.TrimSpace(name)}
	trimmed := strings.TrimSpace(strings.TrimSuffix(candidates[0], "(Ore)"))
	if trimmed != "" && trimmed != candidates[0] {
		candidates = append(candidates, trimmed)
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		var id int64
		err := conn.QueryRow(`
			SELECT id FROM entities
			WHERE kind = 'commodity' AND canonical_name = ? COLLATE NOCASE
			LIMIT 1
		`, c).Scan(&id)
		if err == nil {
			return id, true
		}
	}
	return 0, false
}

func applyUexRefineries(conn DBTX, runID int64, gv string, terminals, yields, methods []map[string]any) (int, error) {
	if len(yields) == 0 && len(methods) == 0 {
		return 0, nil
	}
	_, _ = conn.Exec(`DELETE FROM relations WHERE source = ? AND rel_type = 'refinery_yield_bonus'`, uexSource)
	_, _ = conn.Exec(`DELETE FROM facts WHERE source = ? AND key IN ('refinery_top_stations', 'refinery_bonuses')`, uexSource)
	termMap := loadUexTerminalMap(conn, gv, terminals)
	byCommodity := map[int64][]refineryBonusEntry{}
	byTerminal := map[int64][]refineryBonusEntry{}
	count := 0
	for _, y := range yields {
		val := maybeFloat(y["value"])
		tUEX, okT := asIntID(y["id_terminal"])
		cname := strings.TrimSpace(anyx.String(y["commodity_name"]))
		if val == nil || !okT || cname == "" {
			continue
		}
		termID, okTerm := resolveUexTerminal(conn, termMap, tUEX, anyx.String(y["terminal_name"]), gv)
		commID, okComm := findCommodityByName(conn, cname)
		if !okTerm || !okComm {
			continue
		}
		station := anyx.First(anyx.String(y["space_station_name"]), anyx.String(y["terminal_name"]))
		sys := anyx.String(y["star_system_name"])
		meta, _ := json.Marshal(map[string]any{"station": station, "system": sys, "unit": "%"})
		_ = InsertRelation(conn, termID, commID, "refinery_yield_bonus", uexSource, gv, val, string(meta))
		if *val > 0 {
			byCommodity[commID] = append(byCommodity[commID], refineryBonusEntry{label: station, val: *val})
		}
		byTerminal[termID] = append(byTerminal[termID], refineryBonusEntry{label: cname, val: *val})
		count++
	}
	run := runID
	for commID, entries := range byCommodity {
		_ = UpsertFact(conn, commID, "refinery_top_stations", uexSource, gv, &run, formatRefineryBonuses(entries, 6), nil, "")
	}
	for termID, entries := range byTerminal {
		_ = UpsertFact(conn, termID, "refinery_bonuses", uexSource, gv, &run, formatRefineryBonuses(entries, 8), nil, "")
	}
	if len(methods) > 0 {
		if err := upsertRefineryMethodsDoc(conn, runID, gv, methods); err != nil {
			return count, err
		}
		count += len(methods)
	}
	return count, nil
}

func upsertRefineryMethodsDoc(conn DBTX, runID int64, gv string, methods []map[string]any) error {
	const title = "Refinery Methods (精炼方式对比)"
	const refURL = "https://uexcorp.space/refining"
	var b strings.Builder
	b.WriteString("星际公民精炼方式（UEX 评分：1=低，2=中，3=高）：\n")
	for _, m := range methods {
		name := anyx.String(m["name"])
		code := anyx.String(m["code"])
		if name == "" {
			continue
		}
		fmt.Fprintf(&b, "- %s (%s): 产率=%v/3, 费用=%v/3, 速度=%v/3\n",
			name, code, m["rating_yield"], m["rating_cost"], m["rating_speed"])
	}
	_, _ = conn.Exec(`DELETE FROM documents WHERE source = ? AND title = ?`, uexSource, title)
	if _, err := conn.Exec(`
		INSERT INTO documents (entity_id, title, url, body, source, game_version, ingest_run_id)
		VALUES (NULL, ?, ?, ?, ?, ?, ?)
	`, title, refURL, b.String(), uexSource, gv, runID); err != nil {
		return err
	}
	return stageDocumentRow(conn, uexSource, nil, title, b.String(), refURL, gv)
}
