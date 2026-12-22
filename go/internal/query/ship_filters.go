package query

import (
	"database/sql"
	"strings"
)

func filterShipsFromProfiles(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	snap := overlayActive(db)
	overlayShips := snap != nil && snap.HasShipPurchases()
	where, args := shipProfileWhere(p, overlayShips)
	order := " ORDER BY sp.canonical_name"
	if p.SortBy == "cargo_scu" {
		order = " ORDER BY sp.cargo_scu DESC NULLS LAST, sp.canonical_name"
	}
	if !overlayShips && p.SortBy == "min_buy_price" {
		order = " ORDER BY sp.min_buy_price ASC NULLS LAST, sp.canonical_name"
	}
	limit := p.Limit
	if overlayShips {
		limit = p.Limit * 5
		if limit < 200 {
			limit = 200
		}
		if limit > 500 {
			limit = 500
		}
	}
	args = append(args, limit)
	rows, err := db.Query(`
		SELECT sp.entity_id AS id, 'ship' AS kind, sp.canonical_name,
		       COALESCE(sp.zh_name, '') AS display_zh, sp.manufacturer,
		       sp.cargo_scu, sp.size, sp.career, sp.foci,
		       sp.min_buy_price, sp.min_buy_terminal, sp.buy_shop_count,
		       (SELECT MIN(p.price) FROM prices p WHERE p.commodity_entity_id = sp.entity_id AND p.side = 'rent') AS min_rent_price,
		       (SELECT t.canonical_name FROM prices p JOIN entities t ON t.id = p.terminal_entity_id
		         WHERE p.commodity_entity_id = sp.entity_id AND p.side = 'rent'
		         ORDER BY p.price ASC, t.canonical_name LIMIT 1) AS min_rent_terminal,
		       sp.wiki_url
		FROM ship_profiles sp`+where+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items, err := scanMaps(rows)
	if err != nil {
		return nil, err
	}
	if overlayShips {
		applyShipPriceOverlay(items, snap)
		return finalizeShipOverlayRows(items, p), nil
	}
	return items, nil
}

// shipProfileWhere builds the profile predicate. When the overlay owns ship
// prices, max_price/buyable_only are applied in Go after overlay replacement.
func shipProfileWhere(p FilterEntitiesParams, overlayShips bool) (string, []any) {
	where := " WHERE 1 = 1"
	args := []any{}
	if q := strings.TrimSpace(p.Query); q != "" {
		like := "%" + q + "%"
		where += " AND (sp.canonical_name LIKE ? COLLATE NOCASE OR COALESCE(sp.zh_name, '') LIKE ? COLLATE NOCASE OR COALESCE(sp.manufacturer, '') LIKE ? COLLATE NOCASE)"
		args = append(args, like, like, like)
	}
	if p.Manufacturer != "" {
		where += " AND sp.manufacturer LIKE ? COLLATE NOCASE"
		args = append(args, "%"+p.Manufacturer+"%")
	}
	if p.ExcludeManufacturer != "" {
		where += " AND COALESCE(sp.manufacturer, '') NOT LIKE ? COLLATE NOCASE"
		args = append(args, "%"+p.ExcludeManufacturer+"%")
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
	if !overlayShips && p.MaxPrice != nil {
		where += " AND sp.min_buy_price IS NOT NULL AND sp.min_buy_price <= ?"
		args = append(args, *p.MaxPrice)
	}
	if !overlayShips && p.BuyableOnly {
		where += " AND sp.min_buy_price IS NOT NULL"
	}
	if p.System != "" {
		where += ` AND EXISTS (
		  SELECT 1 FROM prices pr JOIN location_directory ld ON ld.entity_id = pr.terminal_entity_id
		  WHERE pr.commodity_entity_id = sp.entity_id AND ld.system LIKE ? COLLATE NOCASE
		)`
		args = append(args, "%"+p.System+"%")
	}
	return where, args
}

func filterShipsFromFacts(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, error) {
	where := " WHERE e.kind = 'ship'"
	args := []any{}
	if q := strings.TrimSpace(p.Query); q != "" {
		like := "%" + q + "%"
		where += " AND (e.canonical_name LIKE ? COLLATE NOCASE OR COALESCE(e.display_zh, '') LIKE ? COLLATE NOCASE)"
		args = append(args, like, like)
	}
	if p.Manufacturer != "" {
		where += " AND EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'manufacturer' AND f.value_text LIKE ? COLLATE NOCASE)"
		args = append(args, "%"+p.Manufacturer+"%")
	}
	if p.ExcludeManufacturer != "" {
		where += " AND NOT EXISTS (SELECT 1 FROM facts f WHERE f.entity_id = e.id AND f.key = 'manufacturer' AND f.value_text LIKE ? COLLATE NOCASE)"
		args = append(args, "%"+p.ExcludeManufacturer+"%")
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
		       (SELECT MIN(p.price) FROM prices p WHERE p.commodity_entity_id = e.id AND p.side = 'buy') AS min_buy_price,
		       (SELECT MIN(p.price) FROM prices p WHERE p.commodity_entity_id = e.id AND p.side = 'rent') AS min_rent_price
		FROM entities e`+where+order+" LIMIT ?", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items, err := scanMaps(rows)
	if err != nil {
		return nil, err
	}
	if snap := overlayActive(db); snap != nil {
		applyShipPriceOverlay(items, snap)
	}
	return items, nil
}
