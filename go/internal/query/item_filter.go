package query

import (
	"database/sql"
	"strings"
)

// itemTypeFilterTerms expands canonical and legacy item_type aliases so
// callers using historical names (ShipWeapon, MiningLaser, FPSWeapon) still
// hit the live catalog (WeaponGun, WeaponMining, WeaponPersonal).
func itemTypeFilterTerms(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	switch strings.ToLower(trimmed) {
	case "shipweapon", "ship_weapon", "ship weapon":
		return []string{"WeaponGun"}
	case "mininglaser", "mining_laser", "mining laser", "weaponmining":
		return []string{"WeaponMining", "MiningLaser"}
	case "fpsweapon", "fps_weapon", "fps weapon", "weaponpersonal":
		return []string{"WeaponPersonal", "FPSWeapon"}
	default:
		return []string{trimmed}
	}
}

// filterItemsFromProfiles serves sc_filter_entities(kind="item") from the
// offline-materialized item_profiles wide table.
func filterItemsFromProfiles(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	where := " WHERE 1 = 1"
	args := []any{}
	if q := strings.TrimSpace(p.Query); q != "" {
		like := "%" + q + "%"
		where += ` AND (ip.canonical_name LIKE ? COLLATE NOCASE
		  OR COALESCE(ip.zh_name, '') LIKE ? COLLATE NOCASE
		  OR EXISTS (SELECT 1 FROM aliases a WHERE a.entity_id = ip.entity_id AND a.alias LIKE ? COLLATE NOCASE))`
		args = append(args, like, like, like)
	}
	if types := itemTypeFilterTerms(p.ItemType); len(types) == 1 {
		where += " AND ip.item_type = ? COLLATE NOCASE"
		args = append(args, types[0])
	} else if len(types) > 1 {
		ors := make([]string, len(types))
		for i, t := range types {
			ors[i] = "ip.item_type = ? COLLATE NOCASE"
			args = append(args, t)
		}
		where += " AND (" + strings.Join(ors, " OR ") + ")"
	}
	if p.Size != nil {
		where += " AND ip.size = ?"
		args = append(args, *p.Size)
	}
	if p.Grade != "" {
		where += " AND ip.grade = ? COLLATE NOCASE"
		args = append(args, p.Grade)
	}
	if p.Class != "" {
		where += " AND ip.class = ? COLLATE NOCASE"
		args = append(args, p.Class)
	}
	if p.Manufacturer != "" {
		where += " AND COALESCE(ip.manufacturer, '') LIKE ? COLLATE NOCASE"
		args = append(args, "%"+p.Manufacturer+"%")
	}
	if p.MaxPrice != nil {
		where += " AND ip.min_buy_price IS NOT NULL AND ip.min_buy_price <= ?"
		args = append(args, *p.MaxPrice)
	}
	if p.BuyableOnly {
		where += " AND ip.min_buy_price IS NOT NULL"
	}
	if p.System != "" {
		where += ` AND EXISTS (
		  SELECT 1 FROM prices pr JOIN location_directory ld ON ld.entity_id = pr.terminal_entity_id
		  WHERE pr.commodity_entity_id = ip.entity_id AND ld.system LIKE ? COLLATE NOCASE
		)`
		args = append(args, "%"+p.System+"%")
	}
	order := " ORDER BY ip.canonical_name"
	switch p.SortBy {
	case "min_buy_price":
		order = " ORDER BY ip.min_buy_price ASC NULLS LAST, ip.canonical_name"
	case "size":
		order = " ORDER BY ip.size DESC NULLS LAST, ip.canonical_name"
	}
	args = append(args, p.Limit)
	rows, err := db.Query(`
		SELECT ip.entity_id AS id, 'item' AS kind, ip.canonical_name,
		       COALESCE(ip.zh_name, '') AS display_zh, ip.item_type, ip.sub_type,
		       ip.manufacturer, ip.size, ip.grade, ip.class,
		       COALESCE(ip.key_stats_json, '') AS key_stats_json,
		       ip.min_buy_price, ip.min_buy_terminal, ip.buy_shop_count
		FROM item_profiles ip`+where+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

// filterItemsFromFacts is the pre-offline fallback for databases that have item
// entities/facts but no materialized item_profiles (legacy fixtures).
func filterItemsFromFacts(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	where := " WHERE e.kind = 'item'"
	args := []any{}
	if q := strings.TrimSpace(p.Query); q != "" {
		like := "%" + q + "%"
		where += ` AND (e.canonical_name LIKE ? COLLATE NOCASE
		  OR COALESCE(e.display_zh, '') LIKE ? COLLATE NOCASE
		  OR EXISTS (SELECT 1 FROM aliases a WHERE a.entity_id = e.id AND a.alias LIKE ? COLLATE NOCASE))`
		args = append(args, like, like, like)
	}
	if types := itemTypeFilterTerms(p.ItemType); len(types) > 0 {
		ors := make([]string, len(types))
		for i, t := range types {
			ors[i] = "EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'item_type' AND f.value_text LIKE ? COLLATE NOCASE)"
			args = append(args, "%"+t+"%")
		}
		where += " AND (" + strings.Join(ors, " OR ") + ")"
	}
	factFilters := []struct {
		key   string
		value string
	}{
		{"grade", p.Grade},
		{"class", p.Class},
		{"manufacturer", p.Manufacturer},
	}
	for _, filter := range factFilters {
		if filter.value == "" {
			continue
		}
		where += " AND EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = ? AND f.value_text LIKE ? COLLATE NOCASE)"
		args = append(args, filter.key, "%"+filter.value+"%")
	}
	if p.Size != nil {
		where += " AND EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'size' AND f.value_num = ?)"
		args = append(args, *p.Size)
	}
	if p.MaxPrice != nil {
		where += " AND EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'min_buy_price' AND f.value_num <= ?)"
		args = append(args, *p.MaxPrice)
	}
	order := " ORDER BY e.canonical_name"
	if p.SortBy == "min_buy_price" {
		order = " ORDER BY (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'min_buy_price') ASC NULLS LAST, e.canonical_name"
	}
	args = append(args, p.Limit)
	rows, err := db.Query(`
		SELECT e.id, 'item' AS kind, e.canonical_name, COALESCE(e.display_zh, '') AS display_zh,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'item_type'), '') AS item_type,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'manufacturer'), '') AS manufacturer,
		       (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'size') AS size,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'grade'), '') AS grade,
		       COALESCE((SELECT f.value_text FROM facts f WHERE f.entity_id = e.id AND f.key = 'class'), '') AS class,
		       (SELECT f.value_num FROM facts f WHERE f.entity_id = e.id AND f.key = 'min_buy_price') AS min_buy_price
		FROM entities e`+where+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}
