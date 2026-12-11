package query

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/overlay"
)

// overlayActive returns the mounted overlay only when it supersedes the base
// UEX snapshot. Missing/corrupt/older packages degrade to the base DB.
func overlayActive(db *sql.DB) *overlay.Snapshot {
	snap := overlay.Current(db)
	if snap == nil || !snap.Active {
		return nil
	}
	return snap
}

func overlayPriceRow(q overlay.Quote) map[string]any {
	var scu any
	if q.SCU > 0 {
		scu = q.SCU
	}
	return map[string]any{
		"commodity": q.Commodity, "terminal": q.Terminal,
		"commodity_id": q.CommodityID, "terminal_id": q.TerminalID,
		"side": q.Side, "price": q.Price, "scu_available": scu,
		"reported_at": q.ReportedAt, "source": "uex",
		"game_version": q.GameVersion, "terminal_system": q.TerminalSystem,
	}
}

// mergeCommodityOverlay makes the overlay authoritative for one commodity+side:
// base UEX rows are replaced or dropped, non-UEX rows are preserved.
func mergeCommodityOverlay(items []map[string]any, commodityID int64, side string, snap *overlay.Snapshot) []map[string]any {
	quotes := snap.EntitySideQuotes(commodityID, side)
	if len(quotes) == 0 {
		return items
	}
	byTerminal := make(map[int64]overlay.Quote, len(quotes))
	for _, q := range quotes {
		byTerminal[q.TerminalID] = q
	}
	out := make([]map[string]any, 0, len(items)+len(quotes))
	used := make(map[int64]bool, len(quotes))
	for _, row := range items {
		tid := asInt64(row["terminal_id"])
		if q, ok := byTerminal[tid]; ok {
			if !used[tid] {
				out = append(out, overlayPriceRow(q))
				used[tid] = true
			}
			continue
		}
		if strings.EqualFold(anyx.String(row["source"]), "uex") {
			continue
		}
		out = append(out, row)
	}
	for _, q := range quotes {
		if !used[q.TerminalID] {
			out = append(out, overlayPriceRow(q))
		}
	}
	return out
}

// mergeTerminalOverlay replaces every base UEX quote for commodities covered by
// the overlay at the matched terminals.
func mergeTerminalOverlay(items []map[string]any, terminalIDs []int64, side string, snap *overlay.Snapshot) []map[string]any {
	quotes := make([]overlay.Quote, 0)
	seenQuote := map[string]bool{}
	covered := map[int64]bool{}
	for _, tid := range terminalIDs {
		for _, q := range snap.TerminalQuotes(tid, side) {
			key := fmt.Sprintf("%d|%d|%s", q.TerminalID, q.CommodityID, q.Side)
			if seenQuote[key] {
				continue
			}
			seenQuote[key] = true
			covered[q.CommodityID] = true
			quotes = append(quotes, q)
		}
	}
	if len(quotes) == 0 {
		return items
	}
	out := make([]map[string]any, 0, len(items)+len(quotes))
	for _, row := range items {
		if covered[asInt64(row["commodity_id"])] {
			continue
		}
		out = append(out, row)
	}
	for _, q := range quotes {
		out = append(out, overlayPriceRow(q))
	}
	sort.SliceStable(out, func(i, j int) bool {
		ci := anyx.String(out[i]["commodity"])
		cj := anyx.String(out[j]["commodity"])
		if ci != cj {
			return ci < cj
		}
		si := anyx.String(out[i]["side"])
		sj := anyx.String(out[j]["side"])
		if si != sj {
			return si < sj
		}
		return anyx.String(out[i]["terminal"]) < anyx.String(out[j]["terminal"])
	})
	return out
}

// finalizePriceRows applies the system filter, deterministic price ordering and
// trims temporary join columns before returning rows to callers.
func finalizePriceRows(items []map[string]any, system, order string, limit int) []map[string]any {
	if strings.TrimSpace(system) != "" {
		items = filterPriceRowsBySystem(items, system)
	}
	sort.SliceStable(items, func(i, j int) bool {
		pi := anyx.Float(items[i]["price"])
		pj := anyx.Float(items[j]["price"])
		if pi != pj {
			if strings.EqualFold(order, "DESC") {
				return pi > pj
			}
			return pi < pj
		}
		return anyx.String(items[i]["terminal"]) < anyx.String(items[j]["terminal"])
	})
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	for _, row := range items {
		delete(row, "terminal_system")
		delete(row, "terminal_id")
		delete(row, "commodity_id")
	}
	return items
}

func filterPriceRowsBySystem(items []map[string]any, system string) []map[string]any {
	filtered := make([]map[string]any, 0, len(items))
	lowerSys := strings.ToLower(strings.TrimSpace(system))
	for _, row := range items {
		terminalSystem := strings.ToLower(anyx.String(row["terminal_system"]))
		inSystem := (terminalSystem != "" && strings.Contains(terminalSystem, lowerSys)) ||
			TerminalMatchesSystem(anyx.String(row["terminal"]), system)
		if inSystem {
			filtered = append(filtered, row)
		}
	}
	return filtered
}

// overlayEntityPriceRows projects every overlay quote for one local entity into
// the historical price-row shape used by entity facts and ship shops.
func overlayEntityPriceRows(snap *overlay.Snapshot, entityID int64) []map[string]any {
	quotes := snap.EntityQuotes(entityID)
	out := make([]map[string]any, 0, len(quotes))
	for _, q := range quotes {
		out = append(out, overlayPriceRow(q))
	}
	for _, row := range out {
		delete(row, "terminal_system")
		delete(row, "terminal_id")
		delete(row, "commodity_id")
	}
	return out
}

// applyShipPriceOverlay overwrites ship_profiles min_buy_* with overlay prices.
func applyShipPriceOverlay(rows []map[string]any, snap *overlay.Snapshot) {
	for _, row := range rows {
		quotes := snap.ShipQuotes(asInt64(row["id"]))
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

// finalizeShipOverlayRows applies overlay-aware max_price/buyable_only filters,
// ordering and limit after SQL has fetched a widened candidate pool.
func finalizeShipOverlayRows(rows []map[string]any, p FilterEntitiesParams) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		price, has := row["min_buy_price"]
		if p.MaxPrice != nil && (!has || price == nil || anyx.Float(price) > *p.MaxPrice) {
			continue
		}
		if p.BuyableOnly && (!has || price == nil) {
			continue
		}
		out = append(out, row)
	}
	if p.SortBy == "min_buy_price" {
		sort.SliceStable(out, func(i, j int) bool {
			pi, pj := out[i]["min_buy_price"], out[j]["min_buy_price"]
			if pi == nil || pj == nil {
				return pi != nil
			}
			return anyx.Float(pi) < anyx.Float(pj)
		})
	}
	if p.Limit > 0 && len(out) > p.Limit {
		out = out[:p.Limit]
	}
	return out
}

// mergeTradeQuotesOverlay overlays commodity quotes onto trade_planner inputs
// so PlanTradeRoutes automatically reflects fresh market_overlay prices.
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
