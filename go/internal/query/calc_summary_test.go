package query_test

import (
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestComputeBlueprintCostSummaryAllPriced(t *testing.T) {
	got := query.ComputeBlueprintCostSummary([]map[string]any{
		{"name": "Agricium", "qty": 2.0, "best_buy_price": 100.0},
		{"name": "Bexalite", "qty": 1.5, "best_buy_price": 40.0, "price_stale": true},
	})
	assertFloat(t, got["estimated_min_cost"], 260)
	assertInt(t, got["priced_materials"], 2)
	assertInt(t, got["total_materials"], 2)
	if got["has_missing_price"] != false || got["stale"] != true {
		t.Fatalf("flags=%#v", got)
	}
	if names := got["unpriced_materials"].([]string); len(names) != 0 {
		t.Fatalf("unexpected unpriced=%v", names)
	}
}

func TestComputeBlueprintCostSummaryPartialAndNoQty(t *testing.T) {
	got := query.ComputeBlueprintCostSummary([]map[string]any{
		{"name": "Agricium", "qty": 2.0, "best_buy_price": 100.0},
		{"name": "Bexalite", "qty": 1.0, "missing_price": true},
		{"name": "Titanium", "best_buy_price": 50.0},
	})
	// Only Agricium is fully costable; Bexalite and Titanium must not be
	// silently treated as zero-cost.
	assertFloat(t, got["estimated_min_cost"], 200)
	assertInt(t, got["priced_materials"], 1)
	assertInt(t, got["total_materials"], 3)
	if got["has_missing_price"] != true {
		t.Fatalf("has_missing_price must be true: %#v", got)
	}
	names := got["unpriced_materials"].([]string)
	if len(names) != 2 || names[0] != "Bexalite" || names[1] != "Titanium" {
		t.Fatalf("unpriced=%v", names)
	}
}

func TestComputeBlueprintCostSummaryAllMissing(t *testing.T) {
	got := query.ComputeBlueprintCostSummary([]map[string]any{
		{"name": "Agricium", "qty": 1.5, "missing_price": true},
		{"name": "Bexalite", "qty": 2.0, "missing_price": true},
	})
	assertFloat(t, got["estimated_min_cost"], 0)
	assertInt(t, got["priced_materials"], 0)
	assertInt(t, got["total_materials"], 2)
	if got["has_missing_price"] != true {
		t.Fatalf("all-missing summary must flag the gap: %#v", got)
	}
	if len(got["unpriced_materials"].([]string)) != 2 {
		t.Fatalf("unpriced=%v", got["unpriced_materials"])
	}
}

func TestBlueprintChainCostSummary(t *testing.T) {
	db := testfixture.New(t)
	var bexID, terminalID int64
	if err := db.QueryRow("SELECT id FROM entities WHERE canonical_name = 'Bexalite'").Scan(&bexID); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT id FROM entities WHERE kind = 'terminal' ORDER BY id LIMIT 1").Scan(&terminalID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, source, game_version)
		VALUES (?, ?, 'buy', 123.5, 'uex', '4.10.3')
	`, bexID, terminalID); err != nil {
		t.Fatal(err)
	}
	chain, err := query.BlueprintChain(db, "Test BP")
	if err != nil {
		t.Fatal(err)
	}
	if chain == nil {
		t.Fatal("no chain")
	}
	cost, ok := chain["cost_summary"].(map[string]any)
	if !ok {
		t.Fatalf("cost_summary=%#v", chain["cost_summary"])
	}
	assertFloat(t, cost["estimated_min_cost"], 247)
	assertInt(t, cost["priced_materials"], 1)
	assertInt(t, cost["total_materials"], 2)
	if cost["has_missing_price"] != true {
		t.Fatalf("Agricium has no quote and must stay a gap: %#v", cost)
	}
	names := cost["unpriced_materials"].([]string)
	if len(names) != 1 || names[0] != "Agricium" {
		t.Fatalf("unpriced=%v", names)
	}
}

func TestCalcTradeProfitCargoOnly(t *testing.T) {
	db := testfixture.New(t)
	got, err := query.CalcTradeProfit(db, "Gold", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got["status"] != "ok" {
		t.Fatalf("status=%v message=%v", got["status"], got["message"])
	}
	assertFloat(t, got["units_scu"], 10)
	assertFloat(t, got["buy_price"], 7000)
	assertFloat(t, got["sell_price"], 9500)
	assertFloat(t, got["capital_auec"], 70000)
	assertFloat(t, got["revenue_auec"], 95000)
	assertFloat(t, got["gross_profit_auec"], 25000)
	assertFloat(t, got["profit_per_scu"], 2500)
	if got["budget_limited"] != false || got["cargo_limited"] != true {
		t.Fatalf("limits=%#v", got)
	}
	if got["buy_terminal"] != "Area 18 TDD" || got["sell_terminal"] != "Area 18 TDD" {
		t.Fatalf("terminals buy=%v sell=%v", got["buy_terminal"], got["sell_terminal"])
	}
}

func TestCalcTradeProfitBudgetTruncates(t *testing.T) {
	db := testfixture.New(t)
	got, err := query.CalcTradeProfit(db, "Gold", "", 10, 35000)
	if err != nil {
		t.Fatal(err)
	}
	assertFloat(t, got["units_scu"], 5)
	assertFloat(t, got["capital_auec"], 35000)
	assertFloat(t, got["gross_profit_auec"], 12500)
	if got["budget_limited"] != true {
		t.Fatalf("budget must be flagged: %#v", got)
	}
	// Budget-only runs still compute units from spendable capital.
	got, err = query.CalcTradeProfit(db, "Gold", "", 0, 14000)
	if err != nil {
		t.Fatal(err)
	}
	assertFloat(t, got["units_scu"], 2)
	assertFloat(t, got["capital_auec"], 14000)
	assertFloat(t, got["gross_profit_auec"], 5000)
	if got["cargo_limited"] != false {
		t.Fatalf("cargo cap must be off: %#v", got)
	}
}

func TestCalcTradeProfitBaselineAndStale(t *testing.T) {
	db := testfixture.New(t)
	got, err := query.CalcTradeProfit(db, "黄金", "", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	assertFloat(t, got["units_scu"], 1)
	if got["unconstrained"] != true {
		t.Fatalf("1 SCU baseline must be explicit: %#v", got)
	}
	if got["stale"] != false || got["game_version"] != testfixture.FreshUEXVersion {
		t.Fatalf("fresh version flags=%#v", got)
	}

	staleDB := testfixture.NewWithOptions(t, testfixture.Options{UEXGameVersion: testfixture.StaleUEXVersion})
	got, err = query.CalcTradeProfit(staleDB, "Gold", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got["stale"] != true {
		t.Fatalf("stale snapshot must set stale=true: %#v", got)
	}
	if got["game_version"] != testfixture.FreshUEXVersion {
		t.Fatalf("game_version=%v", got["game_version"])
	}
}

func TestCalcTradeProfitNoBuyNoSellAndInverted(t *testing.T) {
	db := testfixture.New(t)
	var terminalID int64
	if err := db.QueryRow("SELECT id FROM entities WHERE kind = 'terminal' ORDER BY id LIMIT 1").Scan(&terminalID); err != nil {
		t.Fatal(err)
	}
	insertPrice := func(name, side string, price float64) {
		t.Helper()
		var id int64
		if err := db.QueryRow("SELECT id FROM entities WHERE canonical_name = ? AND kind = 'commodity'", name).Scan(&id); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := db.Exec(`
			INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, source, game_version)
			VALUES (?, ?, ?, ?, 'uex', '4.10.3')
		`, id, terminalID, side, price); err != nil {
			t.Fatal(err)
		}
	}

	got, err := query.CalcTradeProfit(db, "Unobtainium", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got["status"] != "no_buy_price" {
		t.Fatalf("unknown commodity status=%v", got["status"])
	}

	insertPrice("Agricium", "buy", 100)
	got, err = query.CalcTradeProfit(db, "Agricium", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got["status"] != "no_sell_price" {
		t.Fatalf("buy-only status=%v", got["status"])
	}

	insertPrice("Bexalite", "buy", 100)
	insertPrice("Bexalite", "sell", 90)
	got, err = query.CalcTradeProfit(db, "Bexalite", "", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got["status"] != "unprofitable" {
		t.Fatalf("inverted status=%v", got["status"])
	}
	assertFloat(t, got["gross_profit_auec"], -100)
	assertFloat(t, got["profit_per_scu"], -10)
}

func assertFloat(t *testing.T, got any, want float64) {
	t.Helper()
	if v, ok := got.(float64); !ok || v != want {
		t.Fatalf("got %#v (%T), want float64 %v", got, got, want)
	}
}

func assertInt(t *testing.T, got any, want int) {
	t.Helper()
	if v, ok := got.(int); !ok || v != want {
		t.Fatalf("got %#v (%T), want int %v", got, got, want)
	}
}
