package query

import (
	"database/sql"
	"fmt"
	"sort"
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

// ShipCargoSCU resolves a ship and returns its cargo capacity. Profiles are the
// fast path; a facts fallback keeps unconsolidated DBs working.
func ShipCargoSCU(db *sql.DB, ship string) (string, float64, error) {
	matches, err := ResolveNameByKinds(db, ship, []string{"ship"})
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
	id := asInt64(entity["id"])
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
			CommodityID: asInt64(item["commodity_entity_id"]),
			Commodity:   anyx.String(item["commodity"]),
			TerminalID:  asInt64(item["terminal_entity_id"]),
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
	live, _ := LiveGameVersion(db)
	stale := false
	for _, q := range buys {
		if q.GameVersion != "" && IsStaleVsLive(live, q.GameVersion) {
			stale = true
			break
		}
	}
	return live, stale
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
