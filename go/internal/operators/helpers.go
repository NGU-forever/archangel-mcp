package operators

import (
	"database/sql"
	"fmt"
	"math"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/overlay"
)

// scanMaps reads all rows into map[string]any keyed by column name. It mirrors
// query's internal helper so operators does not need query's private API.
func scanMaps(rows *sql.Rows) ([]map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0)
	for rows.Next() {
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, c := range cols {
			m[c] = normalizeSQL(raw[i])
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func normalizeSQL(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(t)
	case int64:
		return t
	case float64:
		return t
	case string:
		return t
	case bool:
		return t
	default:
		return fmt.Sprint(t)
	}
}

func hasRows(db *sql.DB, table string) bool {
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table + " LIMIT 1").Scan(&n); err != nil {
		return false
	}
	return n > 0
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func floor2(v float64) float64 {
	return math.Floor(v*100+1e-9) / 100
}

// tradeUnits mirrors query's whole-SCU unit cap: budget can never buy a
// partial SCU and cargo/budget limits are reported back for presentation.
func tradeUnits(cargoSCU, maxBudget, buyPrice float64) (units float64, budgetLimited, cargoLimited bool) {
	if cargoSCU <= 0 && maxBudget <= 0 {
		return 1, false, false
	}
	capUnits := math.Inf(1)
	if cargoSCU > 0 {
		capUnits = cargoSCU
	}
	affordable := math.Inf(1)
	if maxBudget > 0 {
		affordable = math.Floor(maxBudget / buyPrice)
	}
	units = floor2(math.Min(capUnits, affordable))
	if units < 0 {
		units = 0
	}
	return units, maxBudget > 0 && affordable <= capUnits, cargoSCU > 0 && capUnits <= affordable
}

// overlayActive returns the mounted overlay only when it supersedes the base
// UEX snapshot. Missing/corrupt/older packages degrade to the base DB.
func overlayActive(db *sql.DB) *overlay.Snapshot {
	snap := overlay.Current(db)
	if snap == nil || !snap.Active {
		return nil
	}
	return snap
}

// applyShipPriceOverlay overwrites ship_profiles min_buy_* with overlay prices.
func applyShipPriceOverlay(rows []map[string]any, snap *overlay.Snapshot) {
	for _, row := range rows {
		quotes := snap.ShipQuotes(anyx.Int64(row["id"]))
		if len(quotes) == 0 {
			continue
		}
		row["min_buy_price"] = quotes[0].Price
		row["min_buy_terminal"] = quotes[0].Terminal
		row["buy_shop_count"] = len(quotes)
		row["price_source"] = "uex"
		row["price_game_version"] = snap.GameVersion
		row["price_overlay"] = true
	}
}
