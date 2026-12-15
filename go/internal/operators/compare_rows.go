package operators

import (
	"database/sql"
	"fmt"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// compareShipRows prefers the materialized ship_profiles row and falls back to
// per-key facts so unconsolidated fixture/live DBs still align.
func compareShipRows(db *sql.DB, ids []int64, res *CompareResult) []map[string]any {
	profiles := loadShipProfileRows(db, ids)
	out := []map[string]any{}
	for _, id := range ids {
		row := profiles[id]
		if row == nil {
			row = shipFactsRow(db, id)
		}
		if row == nil {
			continue
		}
		cargo := anyx.Float(row["cargo_scu"])
		price := anyx.Float(row["min_buy_price"])
		perMillion := anyx.Float(nil)
		if cargo > 0 && price > 0 {
			perMillion = round2(cargo * 1e6 / price)
		} else {
			res.Missing = append(res.Missing, "min_buy_price:"+anyx.String(row["canonical_name"]))
			res.Warnings = append(res.Warnings, anyx.String(row["canonical_name"])+" 无游戏内买价（可能仅点券/未收录），性价比未计")
		}
		values := map[string]any{
			"厂商":             nilIfEmpty(row["manufacturer"]),
			"尺寸":             nilIfEmpty(row["size"]),
			"定位":             nilIfEmpty(row["career"]),
			"货舱(SCU)":        nilIfZero(cargo),
			"质量(kg)":         nilIfZero(anyx.Float(row["mass"])),
			"最低买价(aUEC)":     nilIfZero(price),
			"买点":             nilIfEmpty(row["min_buy_terminal"]),
			"每百万aUEC货舱(SCU)": nilIfZero(perMillion),
		}
		out = append(out, compareRow(row, values))
	}
	return out
}

func loadShipProfileRows(db *sql.DB, ids []int64) map[int64]map[string]any {
	out := map[int64]map[string]any{}
	if db == nil || len(ids) == 0 || !hasRows(db, "ship_profiles") {
		return out
	}
	placeholders, args := int64Placeholders(ids)
	rows, err := db.Query(`
		SELECT sp.entity_id, sp.canonical_name, sp.zh_name, sp.manufacturer,
		       sp.size, sp.career, sp.cargo_scu, sp.mass,
		       sp.min_buy_price, sp.min_buy_terminal, sp.buy_shop_count
		FROM ship_profiles sp WHERE sp.entity_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return out
	}
	items, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return out
	}
	for _, item := range items {
		out[anyx.Int64(item["entity_id"])] = item
	}
	if snap := overlayActive(db); snap != nil && snap.HasShipPurchases() {
		applyShipPriceOverlay(items, snap)
	}
	return out
}

func shipFactsRow(db *sql.DB, id int64) map[string]any {
	row := map[string]any{"entity_id": id}
	var canonical, zh string
	if err := db.QueryRow(`
		SELECT e.canonical_name, COALESCE(e.display_zh, '') AS zh_name
		FROM entities e WHERE e.id = ?`, id).Scan(&canonical, &zh); err != nil {
		return nil
	}
	row["canonical_name"] = canonical
	row["zh_name"] = zh
	rows, err := db.Query(`
		SELECT key, COALESCE(value_num, 0) AS value_num, COALESCE(value_text, '') AS value_text
		FROM facts WHERE entity_id = ?
		  AND key IN ('manufacturer','size','career','cargo_scu','cargo_capacity','mass')`, id)
	if err != nil {
		return row
	}
	items, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return row
	}
	for _, f := range items {
		key := anyx.String(f["key"])
		switch key {
		case "manufacturer", "size", "career":
			row[key] = anyx.String(f["value_text"])
		case "cargo_capacity":
			if anyx.Float(f["value_num"]) > 0 && anyx.Float(row["cargo_scu"]) == 0 {
				row["cargo_scu"] = f["value_num"]
			}
		default:
			row[key] = f["value_num"]
		}
	}
	var minPrice sql.NullFloat64
	_ = db.QueryRow(`
		SELECT MIN(p.price) FROM prices p
		WHERE p.commodity_entity_id = ? AND p.side = 'buy'`, id).Scan(&minPrice)
	if minPrice.Valid {
		row["min_buy_price"] = minPrice.Float64
	}
	var minTerminal sql.NullString
	_ = db.QueryRow(`
		SELECT t.canonical_name FROM prices p JOIN entities t ON t.id = p.terminal_entity_id
		WHERE p.commodity_entity_id = ? AND p.side = 'buy'
		ORDER BY p.price ASC, t.canonical_name LIMIT 1`, id).Scan(&minTerminal)
	if minTerminal.Valid {
		row["min_buy_terminal"] = minTerminal.String
	}
	return row
}

func compareBlueprintRows(db *sql.DB, ids []int64, res *CompareResult) []map[string]any {
	placeholders, args := int64Placeholders(ids)
	rows, err := db.Query(`
		SELECT bp.entity_id, bp.canonical_name, bp.zh_name, bp.output_name,
		       bp.craft_time_seconds, bp.craft_time_label, bp.ingredient_count,
		       bp.pool_name, bp.mission_count
		FROM blueprint_profiles bp WHERE bp.entity_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return []map[string]any{}
	}
	items, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return []map[string]any{}
	}
	byID := map[int64]map[string]any{}
	for _, item := range items {
		byID[anyx.Int64(item["entity_id"])] = item
	}
	out := []map[string]any{}
	for _, id := range ids {
		row := byID[id]
		if row == nil {
			res.Missing = append(res.Missing, "blueprint_profile:"+fmt.Sprint(id))
			continue
		}
		values := map[string]any{
			"产出":   nilIfEmpty(row["output_name"]),
			"制造时间": compareCraftTimeText(row),
			"材料数":  nilIfZero(anyx.Float(row["ingredient_count"])),
			"获取池":  nilIfEmpty(row["pool_name"]),
			"掉落任务": nilIfZero(anyx.Float(row["mission_count"])),
		}
		out = append(out, compareRow(row, values))
	}
	return out
}

func compareCommodityRows(db *sql.DB, ids []int64, res *CompareResult) []map[string]any {
	buy, _ := loadCommodityQuote(db, ids, "buy", true)
	sell, _ := loadCommodityQuote(db, ids, "sell", false)
	out := []map[string]any{}
	for _, id := range ids {
		b := buy[id]
		s := sell[id]
		if b == nil && s == nil {
			res.Missing = append(res.Missing, "price:"+fmt.Sprint(id))
			continue
		}
		row := map[string]any{"canonical_name": "", "zh_name": ""}
		if b != nil {
			row["canonical_name"] = b["canonical_name"]
			row["zh_name"] = b["zh_name"]
		} else {
			row["canonical_name"] = s["canonical_name"]
			row["zh_name"] = s["zh_name"]
		}
		buyPrice := quoteFloat(b, "price")
		sellPrice := quoteFloat(s, "price")
		margin := 0.0
		if buyPrice > 0 && sellPrice > 0 {
			margin = round2(sellPrice - buyPrice)
		}
		values := map[string]any{
			"最低买价(aUEC)":   nilIfZero(buyPrice),
			"最低买点":         nilIfEmpty(quoteAny(b, "terminal")),
			"最高卖价(aUEC)":   nilIfZero(sellPrice),
			"最高卖点":         nilIfEmpty(quoteAny(s, "terminal")),
			"每SCU毛利(aUEC)": nilIfZero(margin),
		}
		out = append(out, compareRow(row, values))
	}
	return out
}

func loadCommodityQuote(db *sql.DB, ids []int64, side string, asc bool) (map[int64]map[string]any, error) {
	out := map[int64]map[string]any{}
	placeholders, args := int64Placeholders(ids)
	order := "DESC"
	if asc {
		order = "ASC"
	}
	args = append(args, side)
	rows, err := db.Query(`
		SELECT p.commodity_entity_id, c.canonical_name, COALESCE(c.display_zh, '') AS zh_name,
		       t.canonical_name AS terminal, p.price, p.game_version
		FROM prices p
		JOIN entities c ON c.id = p.commodity_entity_id
		JOIN entities t ON t.id = p.terminal_entity_id
		WHERE p.price > 0 AND p.side = ?
		  AND p.commodity_entity_id IN (`+placeholders+`)
		ORDER BY p.price `+order+`, t.canonical_name`, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	items, err := scanMaps(rows)
	if err != nil {
		return out, err
	}
	for _, item := range items {
		id := anyx.Int64(item["commodity_entity_id"])
		if _, exists := out[id]; exists {
			continue
		}
		out[id] = item
	}
	return out, nil
}

func compareCraftTimeText(row map[string]any) any {
	if label := anyx.String(row["craft_time_label"]); label != "" {
		return label
	}
	seconds := anyx.Float(row["craft_time_seconds"])
	if seconds <= 0 {
		return nil
	}
	if seconds >= 60 {
		return trimFloat(seconds/60) + " 分钟"
	}
	return trimFloat(seconds) + " 秒"
}

func compareGenericRows(db *sql.DB, resolved []map[string]any) []map[string]any {
	out := []map[string]any{}
	for _, entity := range resolved {
		id := anyx.Int64(entity["id"])
		name := anyx.String(entity["canonical_name"])
		values := map[string]any{"类型": nilIfEmpty(entity["kind"]), "说明": nil}
		if bundle, err := entityFacts(db, fmt.Sprint(id), "compact"); err == nil && bundle != nil {
			for _, f := range anyx.Maps(bundle["facts"]) {
				if anyx.String(f["key"]) == "description_zh" {
					values["说明"] = truncateText(factValueOr(f), 240)
				}
			}
		}
		out = append(out, compareRow(map[string]any{"canonical_name": name, "zh_name": entity["display_zh"]}, values))
	}
	return out
}

func compareRow(row map[string]any, values map[string]any) map[string]any {
	name := anyx.First(asStringValue(row["canonical_name"]), asStringValue(row["name"]))
	zh := asStringValue(row["zh_name"])
	out := map[string]any{"canonical_name": name, "zh_name": zh}
	for col, val := range values {
		out[col] = val
	}
	return out
}
