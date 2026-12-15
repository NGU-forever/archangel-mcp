package operators

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// TradePlanOpts is the deterministic trade-route planner input. CargoSCU may be
// omitted when Ship is set: the ship_profiles cargo_scu is then auto-fed in.
type TradePlanOpts struct {
	CargoSCU       float64 // cargo capacity in SCU; required unless Ship is set
	MaxBudget      float64 // capital cap in aUEC (<=0 = unlimited)
	OriginSystem   string  // optional stanton | pyro | nyx
	SameSystemOnly bool    // reject gate jumps (buy and sell must share a system)
	ExcludeIllegal bool    // legacy switch; illegal goods are excluded unless AllowIllegal
	AllowIllegal   bool    // explicit black-market opt-in
	RoundTrip      bool    // compute the A->B->A loop profit
	Limit          int     // Top-N; default 5
	Ship           string  // optional bound ship name used to infer cargo_scu
	Commodity      string  // optional commodity restriction (resolved canonical name)
}

// TradeRoute is one deterministic outbound leg (plus its return leg when
// RoundTrip is enabled).
type TradeRoute struct {
	Commodity       string  `json:"commodity"`
	BuyTerminal     string  `json:"buy_terminal"`
	BuySystem       string  `json:"buy_system,omitempty"`
	SellTerminal    string  `json:"sell_terminal"`
	SellSystem      string  `json:"sell_system,omitempty"`
	BuyPrice        float64 `json:"buy_price_auec"`
	SellPrice       float64 `json:"sell_price_auec"`
	UnitsSCU        float64 `json:"units_scu"`
	CapitalUsed     float64 `json:"capital_used_auec"`
	GrossProfit     float64 `json:"gross_profit_auec"`
	ROIPct          float64 `json:"roi_pct"`
	ProfitPerSCU    float64 `json:"profit_per_scu_auec"`
	BudgetLimited   bool    `json:"budget_limited"`
	CargoLimited    bool    `json:"cargo_limited"`
	StockLimitSCU   float64 `json:"stock_limit_scu,omitempty"`
	ReturnCommodity string  `json:"return_commodity,omitempty"`
	ReturnBuy       string  `json:"return_buy_terminal,omitempty"`
	ReturnSell      string  `json:"return_sell_terminal,omitempty"`
	ReturnProfit    float64 `json:"return_profit_auec,omitempty"`
	TotalLoopProfit float64 `json:"total_loop_profit_auec,omitempty"`
}

// TradePlanResult is the planner envelope. Routes is already sorted and
// truncated to Limit.
type TradePlanResult struct {
	Ship         string       `json:"ship,omitempty"`
	CargoSCU     float64      `json:"cargo_scu"`
	MaxBudget    float64      `json:"max_budget_auec"`
	OriginSystem string       `json:"origin_system,omitempty"`
	RoundTrip    bool         `json:"round_trip"`
	GameVersion  string       `json:"game_version,omitempty"`
	Stale        bool         `json:"stale"`
	Routes       []TradeRoute `json:"routes"`
	Warnings     []string     `json:"warnings,omitempty"`
	Missing      []string     `json:"missing,omitempty"`
}

// PlanTradeRoutes pairs every legal (buy_terminal, sell_terminal) quote for a
// commodity, caps units by cargo + budget, and ranks by gross profit (or loop
// profit when RoundTrip is set).
func PlanTradeRoutes(db *sql.DB, opts TradePlanOpts) (*TradePlanResult, error) {
	opts = normalizeTradeOpts(opts)
	res := &TradePlanResult{
		CargoSCU: opts.CargoSCU, MaxBudget: opts.MaxBudget,
		OriginSystem: strings.TrimSpace(opts.OriginSystem), RoundTrip: opts.RoundTrip,
		Routes: []TradeRoute{}, Warnings: []string{}, Missing: []string{},
	}
	if strings.TrimSpace(opts.Ship) != "" {
		ship, cargo, err := ShipCargoSCU(db, opts.Ship)
		if err != nil {
			return nil, err
		}
		res.Ship = ship
		if cargo <= 0 {
			res.Missing = append(res.Missing, "cargo_scu:"+ship)
			res.Warnings = append(res.Warnings, "飞船 "+ship+" 本地未收录货舱容量，请显式传 cargo_scu")
		} else if res.CargoSCU <= 0 {
			res.CargoSCU = cargo
			opts.CargoSCU = cargo
		}
	}
	if res.CargoSCU <= 0 {
		res.Missing = append(res.Missing, "cargo_scu")
		res.Warnings = append(res.Warnings, "缺少货舱容量：可传 ship 自动带入 cargo_scu，或直接给 cargo_scu")
		return res, nil
	}

	buys, sells, err := loadTradeQuotes(db)
	if err != nil {
		return nil, err
	}
	illegal := illegalCommoditySet(db, buys)
	res.GameVersion, res.Stale = tradeVersionState(db, buys)
	routes, warnings := buildOutboundRoutes(opts, buys, sells, illegal)
	res.Warnings = anyx.Unique(append(res.Warnings, warnings...))
	if opts.RoundTrip {
		for i := range routes {
			if ret, ok := bestReturnLeg(opts, buys, sells, illegal, &routes[i]); ok {
				routes[i].ReturnCommodity = ret.Commodity
				routes[i].ReturnBuy = ret.BuyTerminal
				routes[i].ReturnSell = ret.SellTerminal
				routes[i].ReturnProfit = ret.GrossProfit
				routes[i].TotalLoopProfit = round2(routes[i].GrossProfit + ret.GrossProfit)
			}
		}
	}
	sortTradeRoutes(routes, opts.RoundTrip)
	if len(routes) > opts.Limit {
		routes = routes[:opts.Limit]
	}
	res.Routes = routes
	return res, nil
}

func normalizeTradeOpts(opts TradePlanOpts) TradePlanOpts {
	if opts.Limit <= 0 {
		opts.Limit = 5
	}
	if opts.Limit > 20 {
		opts.Limit = 20
	}
	opts.OriginSystem = strings.TrimSpace(opts.OriginSystem)
	if opts.AllowIllegal {
		opts.ExcludeIllegal = false
	}
	return opts
}

// buildOutboundRoutes picks the most profitable legal (buy, sell) pair per
// commodity, then ranks globally. Arbitrage matters: the cheapest buy and the
// richest sell can share a terminal, so every pair must be considered.
func buildOutboundRoutes(opts TradePlanOpts, buys, sells []tradeQuote, illegal map[int64]bool) ([]TradeRoute, []string) {
	warnings := []string{}
	enforceIllegal := !opts.AllowIllegal
	buyGroups := groupTradeQuotes(buys, opts.OriginSystem, illegal, enforceIllegal)
	sellGroups := groupTradeQuotes(sells, "", illegal, enforceIllegal)
	routes := []TradeRoute{}
	for key, buyList := range buyGroups {
		route, warn, ok := bestPairForCommodity(buyList, sellGroups[key], opts)
		if !ok {
			continue
		}
		routes = append(routes, route)
		warnings = append(warnings, warn...)
	}
	return routes, anyx.Unique(warnings)
}

func groupTradeQuotes(quotes []tradeQuote, origin string, illegal map[int64]bool, enforceIllegal bool) map[string][]tradeQuote {
	out := map[string][]tradeQuote{}
	for _, q := range quotes {
		if enforceIllegal && (illegal[q.CommodityID] || isIllegalCommodityName(q.Commodity)) {
			continue
		}
		if origin != "" && !containsFold(q.System, origin) {
			continue
		}
		key := commodityKey(q)
		out[key] = append(out[key], q)
	}
	return out
}

func bestPairForCommodity(buys, sells []tradeQuote, opts TradePlanOpts) (TradeRoute, []string, bool) {
	if opts.Commodity != "" && (len(buys) == 0 || !strings.EqualFold(buys[0].Commodity, opts.Commodity)) {
		return TradeRoute{}, nil, false
	}
	best := TradeRoute{}
	found := false
	for _, buy := range buys {
		for _, sell := range sells {
			if sell.Terminal == buy.Terminal || sell.Price <= buy.Price {
				continue
			}
			if opts.SameSystemOnly && !sameSystem(buy.System, sell.System) {
				continue
			}
			units, budgetLimited, cargoLimited := tradeUnits(opts.CargoSCU, opts.MaxBudget, buy.Price)
			if units <= 0 {
				continue
			}
			candidate := TradeRoute{
				Commodity: buy.Commodity, BuyTerminal: buy.Terminal, BuySystem: buy.System,
				SellTerminal: sell.Terminal, SellSystem: sell.System,
				BuyPrice: buy.Price, SellPrice: sell.Price, UnitsSCU: units,
				CapitalUsed:   round2(units * buy.Price),
				GrossProfit:   round2(units * (sell.Price - buy.Price)),
				ProfitPerSCU:  round2(sell.Price - buy.Price),
				BudgetLimited: budgetLimited, CargoLimited: cargoLimited,
			}
			if candidate.CapitalUsed > 0 {
				candidate.ROIPct = round2(candidate.GrossProfit / candidate.CapitalUsed * 100)
			}
			if !found || candidate.GrossProfit > best.GrossProfit ||
				(candidate.GrossProfit == best.GrossProfit && candidate.BuyTerminal < best.BuyTerminal) {
				best = candidate
				found = true
			}
		}
	}
	if !found {
		return TradeRoute{}, nil, false
	}
	if buy, ok := findQuote(buys, best.BuyTerminal); ok && buy.Stock > 0 && buy.Stock < opts.CargoSCU {
		best.StockLimitSCU = buy.Stock
		return best, []string{fmt.Sprintf("%s @ %s 终端参考库存上限 %s SCU，大船可能需分批拿货",
			best.Commodity, best.BuyTerminal, trimFloat(buy.Stock))}, true
	}
	return best, nil, true
}

func findQuote(quotes []tradeQuote, terminal string) (tradeQuote, bool) {
	for _, q := range quotes {
		if q.Terminal == terminal {
			return q, true
		}
	}
	return tradeQuote{}, false
}
