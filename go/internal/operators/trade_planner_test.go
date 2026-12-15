package operators_test

import (
	"database/sql"
	"strings"
	"testing"

	"github.com/frankxiong/sc-search/internal/operators"
	// Blank import registers query's resolution/version hooks into operators.
	_ "github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestPlanTradeRoutesBudgetCapTruncatesWholeSCU(t *testing.T) {
	db := testfixture.New(t)
	res, err := operators.PlanTradeRoutes(db, operators.TradePlanOpts{
		CargoSCU: 200, MaxBudget: 500000,
	})
	if err != nil {
		t.Fatal(err)
	}
	gold := tradeRouteByCommodity(res.Routes, "Gold")
	if gold == nil {
		t.Fatalf("missing Gold route: %+v", res.Routes)
	}
	// Best Gold pair is Checkmate buy 7200 -> Area 18 sell 9500.
	if gold.UnitsSCU != 69 {
		t.Fatalf("Gold units=%v want 69 (500000/7200 floored)", gold.UnitsSCU)
	}
	if !gold.BudgetLimited || gold.CargoLimited {
		t.Fatalf("Gold limits=%+v want budget only", gold)
	}
	if gold.CapitalUsed != 496800 {
		t.Fatalf("capital=%v want 496800", gold.CapitalUsed)
	}
	if gold.GrossProfit != 158700 {
		t.Fatalf("gross=%v want 158700", gold.GrossProfit)
	}
}

func TestPlanTradeRoutesCargoCap(t *testing.T) {
	db := testfixture.New(t)
	res, err := operators.PlanTradeRoutes(db, operators.TradePlanOpts{
		CargoSCU: 50, MaxBudget: 1000000,
	})
	if err != nil {
		t.Fatal(err)
	}
	gold := tradeRouteByCommodity(res.Routes, "Gold")
	if gold == nil {
		t.Fatalf("missing Gold route: %+v", res.Routes)
	}
	if gold.UnitsSCU != 50 || !gold.CargoLimited || gold.BudgetLimited {
		t.Fatalf("Gold units=%v limits cargo=%v budget=%v", gold.UnitsSCU, gold.CargoLimited, gold.BudgetLimited)
	}
	if gold.GrossProfit != 115000 {
		t.Fatalf("gross=%v want 115000", gold.GrossProfit)
	}
}

func TestPlanTradeRoutesExcludesIllegalByDefault(t *testing.T) {
	db := testfixture.New(t)
	seedCommodityWithPrices(t, db, "WiDoW", 1000, 9000)

	legal, err := operators.PlanTradeRoutes(db, operators.TradePlanOpts{CargoSCU: 10, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if tradeRouteByCommodity(legal.Routes, "WiDoW") != nil {
		t.Fatalf("illegal commodity leaked into default plan: %+v", legal.Routes)
	}
	black, err := operators.PlanTradeRoutes(db, operators.TradePlanOpts{CargoSCU: 10, Limit: 20, AllowIllegal: true})
	if err != nil {
		t.Fatal(err)
	}
	widow := tradeRouteByCommodity(black.Routes, "WiDoW")
	if widow == nil {
		t.Fatalf("explicit black-market plan must include WiDoW: %+v", black.Routes)
	}
	if widow.GrossProfit <= 0 {
		t.Fatalf("WiDoW profit=%v", widow.GrossProfit)
	}
}

func TestPlanTradeRoutesRoundTripLoop(t *testing.T) {
	db := testfixture.New(t)
	res, err := operators.PlanTradeRoutes(db, operators.TradePlanOpts{
		CargoSCU: 456, OriginSystem: "stanton", RoundTrip: true, Limit: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	gold := tradeRouteByCommodity(res.Routes, "Gold")
	if gold == nil {
		t.Fatalf("missing Gold outbound route: %+v", res.Routes)
	}
	if gold.ReturnCommodity != "Quantanium" {
		t.Fatalf("return commodity=%q want Quantanium", gold.ReturnCommodity)
	}
	if !strings.Contains(gold.ReturnBuy, "Checkmate") || !strings.Contains(gold.ReturnSell, "Area 18") {
		t.Fatalf("return terminals buy=%q sell=%q", gold.ReturnBuy, gold.ReturnSell)
	}
	if gold.ReturnProfit <= 0 || gold.TotalLoopProfit <= gold.GrossProfit {
		t.Fatalf("loop profit not added: return=%v total=%v outbound=%v",
			gold.ReturnProfit, gold.TotalLoopProfit, gold.GrossProfit)
	}
	for i := 1; i < len(res.Routes); i++ {
		if res.Routes[i-1].TotalLoopProfit < res.Routes[i].TotalLoopProfit {
			t.Fatalf("round-trip routes not sorted by total loop profit: %+v", res.Routes)
		}
	}
}

func TestPlanTradeRoutesBoundShipFeedsCargo(t *testing.T) {
	db := testfixture.New(t)
	res, err := operators.PlanTradeRoutes(db, operators.TradePlanOpts{
		Ship: "卡拉克", MaxBudget: 1500000, OriginSystem: "stanton",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Ship != "Anvil Carrack" || res.CargoSCU != 456 {
		t.Fatalf("ship=%q cargo=%v want Anvil Carrack/456", res.Ship, res.CargoSCU)
	}
	if len(res.Routes) == 0 {
		t.Fatalf("expected routes: warnings=%v", res.Warnings)
	}
	gold := tradeRouteByCommodity(res.Routes, "Gold")
	if gold == nil {
		t.Fatalf("missing Gold route: %+v", res.Routes)
	}
	// 1500000/7000 = 214.28 -> 214 whole SCU, budget-limited.
	if gold.UnitsSCU != 214 || !gold.BudgetLimited {
		t.Fatalf("units=%v budget_limited=%v want 214/true", gold.UnitsSCU, gold.BudgetLimited)
	}
}

func TestPlanTradeRoutesStockWarningAndMissingCargo(t *testing.T) {
	db := testfixture.New(t)
	res, err := operators.PlanTradeRoutes(db, operators.TradePlanOpts{
		CargoSCU: 200, OriginSystem: "stanton", Limit: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, " "), "库存") {
		t.Fatalf("stock cap warning missing: %v", res.Warnings)
	}
	if len(res.Routes) == 0 {
		t.Fatalf("expected stock-caveated routes")
	}

	empty, err := operators.PlanTradeRoutes(db, operators.TradePlanOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(empty.Routes) != 0 || len(empty.Warnings) == 0 {
		t.Fatalf("missing cargo must fail closed: %+v", empty)
	}
}

func tradeRouteByCommodity(routes []operators.TradeRoute, commodity string) *operators.TradeRoute {
	for i := range routes {
		if routes[i].Commodity == commodity {
			return &routes[i]
		}
	}
	return nil
}

func seedCommodityWithPrices(t *testing.T, db *sql.DB, name string, buy, sell float64) {
	t.Helper()
	var exists int64
	_ = db.QueryRow(`SELECT id FROM entities WHERE canonical_name = ? AND kind = 'commodity'`, name).Scan(&exists)
	if exists == 0 {
		res, err := db.Exec(`
			INSERT INTO entities (kind, canonical_name, slug, game_version, updated_at)
			VALUES ('commodity', ?, ?, ?, datetime('now'))`,
			name, strings.ToLower(name), testfixture.FreshUEXVersion)
		if err != nil {
			t.Fatalf("insert commodity: %v", err)
		}
		exists, err = res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
	}
	var sellTerminal, buyTerminal int64
	if err := db.QueryRow(`SELECT id FROM entities WHERE canonical_name = 'Area 18 TDD'`).Scan(&buyTerminal); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT id FROM entities WHERE canonical_name = 'Checkmate'`).Scan(&sellTerminal); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		terminal int64
		side     string
		price    float64
	}{
		{buyTerminal, "buy", buy},
		{sellTerminal, "sell", sell},
	} {
		if _, err := db.Exec(`
			INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, source, game_version)
			VALUES (?, ?, ?, ?, 'uex', ?)`,
			exists, row.terminal, row.side, row.price, testfixture.FreshUEXVersion); err != nil {
			t.Fatalf("insert price: %v", err)
		}
	}
}
