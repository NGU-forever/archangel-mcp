package operators

import (
	"fmt"
	"sort"
	"strings"
)

func bestReturnLeg(opts TradePlanOpts, buys, sells []tradeQuote, illegal map[int64]bool, out *TradeRoute) (TradeRoute, bool) {
	enforceIllegal := !opts.AllowIllegal
	buyBest := map[string]tradeQuote{}
	for _, q := range buys {
		if q.Commodity == out.Commodity {
			continue
		}
		if enforceIllegal && (illegal[q.CommodityID] || isIllegalCommodityName(q.Commodity)) {
			continue
		}
		if !returnBuyMatches(q, out) {
			continue
		}
		key := commodityKey(q)
		if cur, ok := buyBest[key]; !ok || q.Price < cur.Price ||
			(q.Price == cur.Price && q.Terminal < cur.Terminal) {
			buyBest[key] = q
		}
	}
	best := TradeRoute{}
	found := false
	for key, buy := range buyBest {
		sell, ok := bestReturnSell(sells, key, buy, out, illegal, enforceIllegal)
		if !ok || sell.Price <= buy.Price {
			continue
		}
		units, _, _ := tradeUnits(opts.CargoSCU, 0, buy.Price)
		if units <= 0 {
			continue
		}
		candidate := TradeRoute{
			Commodity: buy.Commodity, BuyTerminal: buy.Terminal, BuySystem: buy.System,
			SellTerminal: sell.Terminal, SellSystem: sell.System,
			BuyPrice: buy.Price, SellPrice: sell.Price, UnitsSCU: units,
			CapitalUsed: round2(units * buy.Price),
			GrossProfit: round2(units * (sell.Price - buy.Price)),
		}
		if !found || candidate.GrossProfit > best.GrossProfit ||
			(candidate.GrossProfit == best.GrossProfit && candidate.BuyTerminal < best.BuyTerminal) {
			best, found = candidate, true
		}
	}
	return best, found
}

func returnBuyMatches(q tradeQuote, out *TradeRoute) bool {
	if out.SellTerminal != "" && q.Terminal == out.SellTerminal {
		return true
	}
	return out.SellSystem != "" && containsFold(q.System, out.SellSystem)
}

func bestReturnSell(sells []tradeQuote, key string, buy tradeQuote, out *TradeRoute, illegal map[int64]bool, enforceIllegal bool) (tradeQuote, bool) {
	best := tradeQuote{}
	found := false
	for _, q := range sells {
		if commodityKey(q) != key {
			continue
		}
		if enforceIllegal && (illegal[q.CommodityID] || isIllegalCommodityName(q.Commodity)) {
			continue
		}
		if q.Terminal == buy.Terminal {
			continue
		}
		// Prefer the outbound buy terminal; fall back to the origin system.
		exact := q.Terminal == out.BuyTerminal
		system := out.BuySystem != "" && containsFold(q.System, out.BuySystem)
		if !exact && !system {
			continue
		}
		if !found || q.Price > best.Price ||
			(q.Price == best.Price && (exact && !(best.Terminal == out.BuyTerminal))) {
			best, found = q, true
		}
	}
	return best, found
}

func sortTradeRoutes(routes []TradeRoute, roundTrip bool) {
	sort.SliceStable(routes, func(i, j int) bool {
		if roundTrip {
			if routes[i].TotalLoopProfit != routes[j].TotalLoopProfit {
				return routes[i].TotalLoopProfit > routes[j].TotalLoopProfit
			}
		}
		if routes[i].GrossProfit != routes[j].GrossProfit {
			return routes[i].GrossProfit > routes[j].GrossProfit
		}
		if routes[i].Commodity != routes[j].Commodity {
			return routes[i].Commodity < routes[j].Commodity
		}
		return routes[i].BuyTerminal < routes[j].BuyTerminal
	})
}

func commodityKey(q tradeQuote) string {
	if q.CommodityID != 0 {
		return fmt.Sprintf("id:%d", q.CommodityID)
	}
	return "name:" + strings.ToLower(q.Commodity)
}

func sameSystem(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	return a != "" && b != "" && strings.EqualFold(a, b)
}

func containsFold(haystack, needle string) bool {
	return strings.Contains(strings.ToLower(haystack), strings.ToLower(strings.TrimSpace(needle)))
}
