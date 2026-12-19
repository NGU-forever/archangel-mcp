package query

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// ComputeBlueprintCostSummary turns the priced material rows of a blueprint
// chain into a deterministic minimum-cost summary. It never treats a missing
// quote or a missing quantity as zero: those materials are listed in
// unpriced_materials so the host can surface the gap instead of reporting a
// falsely complete cost.
func ComputeBlueprintCostSummary(materials []map[string]any) map[string]any {
	total := len(materials)
	priced := 0
	unpriced := []string{}
	var cost float64
	stale := false
	for _, m := range materials {
		name := anyx.FirstField(m, "name", "canonical_name")
		price := anyx.Float(m["best_buy_price"])
		qty := anyx.Float(m["qty"])
		if anyx.Bool(m["missing_price"]) || price <= 0 || qty <= 0 {
			if name == "" {
				name = "unknown material"
			}
			unpriced = append(unpriced, name)
			continue
		}
		priced++
		cost += qty * price
		if anyx.Bool(m["price_stale"]) {
			stale = true
		}
	}
	unpriced = anyx.Unique(unpriced)
	sort.Strings(unpriced)
	return map[string]any{
		"estimated_min_cost": round2(cost),
		"priced_materials":   priced,
		"total_materials":    total,
		"unpriced_materials": unpriced,
		"has_missing_price":  len(unpriced) > 0,
		"stale":              stale,
	}
}

// LoadBlueprintMaterials returns blueprint_requires rows enriched with each
// material's cheapest buy quote. Missing quotes carry missing_price=true and
// are also returned in missing so callers keep the legacy field populated.
func LoadBlueprintMaterials(db *sql.DB, bpID int64) (materials []map[string]any, missing []string, err error) {
	rows, err := db.Query(`
		SELECT te.id, te.canonical_name, rel.qty, COALESCE(rel.meta_json, '') AS meta_json
		FROM relations rel JOIN entities te ON te.id = rel.to_id
		WHERE rel.from_id = ? AND rel.rel_type = 'blueprint_requires'
		ORDER BY te.canonical_name
	`, bpID)
	if err != nil {
		return nil, nil, err
	}
	raw, err := scanMaps(rows)
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	type material struct {
		Name           string
		Qty            *float64
		Unit           string
		IngredientKind string
		EntityID       int64
		MinQuality     *float64
		Slots          any
	}
	parsed := make([]material, 0, len(raw))
	for _, r := range raw {
		m := material{Name: anyx.String(r["canonical_name"]), EntityID: asInt64(r["id"]), Unit: "SCU", IngredientKind: "resource"}
		if r["qty"] != nil {
			q := anyx.Float(r["qty"])
			m.Qty = &q
		}
		if meta := anyx.String(r["meta_json"]); meta != "" {
			var decoded map[string]any
			if json.Unmarshal([]byte(meta), &decoded) == nil {
				if u := anyx.String(decoded["unit"]); u != "" {
					m.Unit = u
				}
				if k := anyx.String(decoded["ingredient_kind"]); k != "" {
					m.IngredientKind = k
				}
				if decoded["min_quality"] != nil {
					mq := anyx.Float(decoded["min_quality"])
					if mq > 0 {
						m.MinQuality = &mq
					}
				}
				if s, ok := decoded["slots"]; ok && s != nil {
					m.Slots = s
				}
			}
		}
		parsed = append(parsed, m)
	}
	live, _ := LiveGameVersion(db)
	snap := overlayActive(db)
	materials = make([]map[string]any, 0, len(parsed))
	missing = []string{}
	for _, m := range parsed {
		var qty any
		if m.Qty != nil {
			qty = *m.Qty
		}
		entry := map[string]any{
			"name": m.Name, "qty": qty, "unit": m.Unit, "ingredient_kind": m.IngredientKind,
			"entity_id": m.EntityID,
		}
		if m.MinQuality != nil {
			entry["min_quality"] = *m.MinQuality
		}
		if m.Slots != nil {
			entry["slots"] = m.Slots
		}
		if q, ok := snap.BestBuy(m.EntityID); ok {
			entry["best_buy_price"] = q.Price
			entry["best_buy_terminal"] = q.Terminal
			entry["price_source"] = "uex"
			entry["price_game_version"] = q.GameVersion
			entry["price_stale"] = false
			entry["price_reported_at"] = q.ReportedAt
			entry["price_overlay"] = true
			materials = append(materials, entry)
			continue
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
		materials = append(materials, entry)
	}
	return materials, missing, nil
}

// CalcTradeProfit computes one deterministic trade run for a commodity. Units
// are capped by cargo capacity and by the budget, never guessed; with neither
// input it reports a 1-SCU baseline and sets unconstrained=true.
func CalcTradeProfit(db *sql.DB, commodity, system string, cargoSCU, maxBudget float64) (map[string]any, error) {
	commodity = strings.TrimSpace(commodity)
	if commodity == "" {
		return nil, fmt.Errorf("commodity is required")
	}
	buyRows, err := BestPrices(db, commodity, "buy", system, 5)
	if err != nil {
		return nil, err
	}
	sellRows, err := BestPrices(db, commodity, "sell", system, 5)
	if err != nil {
		return nil, err
	}
	live, _ := LiveGameVersion(db)
	out := map[string]any{
		"commodity": commodity, "system": strings.TrimSpace(system),
		"cargo_scu": cargoSCU, "max_budget": maxBudget,
		"units_scu": 0.0, "capital_auec": 0.0, "revenue_auec": 0.0,
		"gross_profit_auec": 0.0, "profit_per_scu": 0.0,
		"budget_limited": false, "cargo_limited": false, "unconstrained": false,
		"stale": false, "game_version": live,
	}
	buy := bestPriceRow(buyRows)
	if buy == nil {
		return tradeFailure(out, "no_buy_price", "本地无买入报价，无法计算跑商利润。"), nil
	}
	sell := bestPriceRow(sellRows)
	setTradeQuote(out, "buy", buy)
	if sell == nil {
		return tradeFailure(out, "no_sell_price", "本地无卖出报价，无法计算跑商利润。"), nil
	}
	setTradeQuote(out, "sell", sell)
	buyPrice := anyx.Float(buy["price"])
	sellPrice := anyx.Float(sell["price"])
	out["buy_price"] = buyPrice
	out["sell_price"] = sellPrice
	out["stale"] = IsStaleVsLive(live, anyx.String(buy["game_version"])) ||
		IsStaleVsLive(live, anyx.String(sell["game_version"]))
	if buyPrice <= 0 {
		return tradeFailure(out, "invalid_buy_price", "买入报价无效，无法计算跑商利润。"), nil
	}
	units, budgetLimited, cargoLimited := tradeUnits(cargoSCU, maxBudget, buyPrice)
	out["units_scu"] = units
	out["budget_limited"] = budgetLimited
	out["cargo_limited"] = cargoLimited
	out["unconstrained"] = cargoSCU <= 0 && maxBudget <= 0
	out["capital_auec"] = round2(units * buyPrice)
	out["revenue_auec"] = round2(units * sellPrice)
	out["gross_profit_auec"] = round2(units * (sellPrice - buyPrice))
	out["profit_per_scu"] = round2(sellPrice - buyPrice)
	if units <= 0 {
		return tradeFailure(out, "budget_too_low", fmt.Sprintf("预算不足以买入 1 SCU（单价 %.0f aUEC）。", buyPrice)), nil
	}
	if sellPrice <= buyPrice {
		out["status"] = "unprofitable"
		out["message"] = fmt.Sprintf("卖出价 %.0f 不高于买入价 %.0f，单趟毛利为负，不建议跑这条线。", sellPrice, buyPrice)
		return out, nil
	}
	out["status"] = "ok"
	out["message"] = fmt.Sprintf("按 %.2f SCU 计算，单趟毛利 %.0f aUEC。", units, out["gross_profit_auec"])
	return out, nil
}

// setTradeQuote is split out so every caller sees one deterministic shape.
func setTradeQuote(out map[string]any, key string, row map[string]any) {
	out[key] = map[string]any{
		"terminal":      anyx.String(row["terminal"]),
		"price":         anyx.Float(row["price"]),
		"scu_available": row["scu_available"],
		"reported_at":   anyx.String(row["reported_at"]),
		"game_version":  anyx.String(row["game_version"]),
		"source":        anyx.String(row["source"]),
	}
	if terminal := anyx.String(row["terminal"]); terminal != "" {
		out[key+"_terminal"] = terminal
	}
}

func bestPriceRow(rows []map[string]any) map[string]any {
	for _, row := range rows {
		if anyx.Float(row["price"]) > 0 {
			return row
		}
	}
	return nil
}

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
		// Whole-SCU truncation: budget can never buy a partial SCU.
		affordable = math.Floor(maxBudget / buyPrice)
	}
	units = floor2(math.Min(capUnits, affordable))
	if units < 0 {
		units = 0
	}
	return units, maxBudget > 0 && affordable <= capUnits, cargoSCU > 0 && capUnits <= affordable
}

func tradeFailure(out map[string]any, status, message string) map[string]any {
	out["status"] = status
	out["message"] = message
	return out
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func floor2(v float64) float64 {
	return math.Floor(v*100+1e-9) / 100
}
