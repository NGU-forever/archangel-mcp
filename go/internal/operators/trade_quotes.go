package operators

import (
	"database/sql"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/overlay"
)

type tradeQuote struct {
	CommodityID int64
	Commodity   string
	TerminalID  int64
	Terminal    string
	System      string
	Price       float64
	Stock       float64
	GameVersion string
	Source      string
}

// ShipCargoSCU resolves a ship and returns its cargo capacity. Profiles are the
// fast path; a facts fallback keeps unconsolidated DBs working.
func ShipCargoSCU(db *sql.DB, ship string) (string, float64, error) {
	matches, err := resolveNameByKinds(db, ship, []string{"ship"})
	if err != nil {
		return "", 0, err
	}
	var entity map[string]any
	for _, m := range matches {
		if anyx.String(m["kind"]) == "ship" {
			entity = m
			break
		}
	}
	if entity == nil {
		return strings.TrimSpace(ship), 0, nil
	}
	name := anyx.String(entity["canonical_name"])
	id := anyx.Int64(entity["id"])
	var cargo sql.NullFloat64
	if hasRows(db, "ship_profiles") {
		_ = db.QueryRow(`SELECT cargo_scu FROM ship_profiles WHERE entity_id = ?`, id).Scan(&cargo)
	}
	if !cargo.Valid || cargo.Float64 <= 0 {
		_ = db.QueryRow(`
			SELECT COALESCE(value_num, 0) FROM facts
			WHERE entity_id = ? AND key IN ('cargo_scu', 'cargo_capacity')
			ORDER BY CASE key WHEN 'cargo_scu' THEN 0 ELSE 1 END LIMIT 1`, id).Scan(&cargo)
	}
	if cargo.Valid {
		return name, cargo.Float64, nil
	}
	return name, 0, nil
}

func loadTradeQuotes(db *sql.DB) (buys, sells []tradeQuote, err error) {
	for _, side := range []string{"buy", "sell"} {
		quotes, err := loadTradeQuotesSide(db, side)
		if err != nil {
			return nil, nil, err
		}
		if side == "buy" {
			buys = quotes
		} else {
			sells = quotes
		}
	}
	return buys, sells, nil
}

func loadTradeQuotesSide(db *sql.DB, side string) ([]tradeQuote, error) {
	rows, err := db.Query(`
		SELECT p.commodity_entity_id, c.canonical_name AS commodity,
		       p.terminal_entity_id, t.canonical_name AS terminal,
		       COALESCE(NULLIF(ld.system, ''),
		                (SELECT f.value_text FROM facts f
		                  WHERE f.entity_id = p.terminal_entity_id AND f.key = 'system'
		                  ORDER BY length(f.value_text) LIMIT 1), '') AS system,
		       p.price, COALESCE(p.scu_available, 0) AS stock, p.game_version, p.source
		FROM prices p
		JOIN entities c ON c.id = p.commodity_entity_id
		JOIN entities t ON t.id = p.terminal_entity_id
		LEFT JOIN location_directory ld ON ld.entity_id = p.terminal_entity_id
		WHERE p.side = ? AND p.price > 0
		ORDER BY c.canonical_name, p.price`, side)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items, err := scanMaps(rows)
	if err != nil {
		return nil, err
	}
	out := make([]tradeQuote, 0, len(items))
	for _, item := range items {
		out = append(out, tradeQuote{
			CommodityID: anyx.Int64(item["commodity_entity_id"]),
			Commodity:   anyx.String(item["commodity"]),
			TerminalID:  anyx.Int64(item["terminal_entity_id"]),
			Terminal:    anyx.String(item["terminal"]),
			System:      anyx.String(item["system"]),
			Price:       anyx.Float(item["price"]),
			Stock:       anyx.Float(item["stock"]),
			GameVersion: anyx.String(item["game_version"]),
			Source:      anyx.String(item["source"]),
		})
	}
	return mergeTradeQuotesOverlay(db, side, out), nil
}

func tradeVersionState(db *sql.DB, buys []tradeQuote) (string, bool) {
	live, _ := liveGameVersion(db)
	stale := false
	for _, q := range buys {
		if q.GameVersion != "" && isStaleVsLive(live, q.GameVersion) {
			stale = true
			break
		}
	}
	return live, stale
}

// mergeTradeQuotesOverlay overlays commodity quotes onto planner inputs so
// PlanTradeRoutes automatically reflects fresh market_overlay prices.
func mergeTradeQuotesOverlay(db *sql.DB, side string, base []tradeQuote) []tradeQuote {
	snap := overlayActive(db)
	if snap == nil {
		return base
	}
	over := snap.CommoditySideQuotes(side)
	if len(over) == 0 {
		return base
	}
	type pair struct{ cid, tid int64 }
	byPair := map[pair]overlay.Quote{}
	covered := map[int64]bool{}
	for _, q := range over {
		if q.Price <= 0 {
			continue
		}
		byPair[pair{q.CommodityID, q.TerminalID}] = q
		covered[q.CommodityID] = true
	}
	out := make([]tradeQuote, 0, len(base)+len(over))
	used := map[pair]bool{}
	for _, row := range base {
		k := pair{row.CommodityID, row.TerminalID}
		if q, ok := byPair[k]; ok {
			out = append(out, toTradeQuote(q))
			used[k] = true
			continue
		}
		if covered[row.CommodityID] && strings.EqualFold(row.Source, "uex") {
			continue
		}
		out = append(out, row)
	}
	for k, q := range byPair {
		if !used[k] {
			out = append(out, toTradeQuote(q))
		}
	}
	return out
}

func toTradeQuote(q overlay.Quote) tradeQuote {
	return tradeQuote{
		CommodityID: q.CommodityID, Commodity: q.Commodity,
		TerminalID: q.TerminalID, Terminal: q.Terminal,
		System: q.TerminalSystem, Price: q.Price,
		Stock: q.SCU, GameVersion: q.GameVersion, Source: "uex",
	}
}

// illegalCommoditySet flags known contraband by name plus any commodity carrying
// an `illegal=1` fact. The static list keeps a token-free default safe even on
// snapshots that never ingested the fact.
func illegalCommoditySet(db *sql.DB, buys []tradeQuote) map[int64]bool {
	out := map[int64]bool{}
	for _, q := range buys {
		if isIllegalCommodityName(q.Commodity) {
			out[q.CommodityID] = true
		}
	}
	if db == nil {
		return out
	}
	rows, err := db.Query(`
		SELECT entity_id FROM facts
		WHERE key = 'illegal' AND (value_text IN ('1','true','yes') OR value_num > 0)`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out
}

var illegalCommodityNames = map[string]bool{
	"widow": true, "slam": true, "neon": true, "altruciatoxin": true,
	"etam": true, "e'tam": true, "maze": true, "revenant tree pollen": true,
	"stims": true,
}

func isIllegalCommodityName(name string) bool {
	norm := strings.ToLower(strings.TrimSpace(name))
	norm = strings.NewReplacer("’", "'", "‘", "'").Replace(norm)
	return illegalCommodityNames[norm]
}
