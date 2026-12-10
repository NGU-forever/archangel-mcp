package orchestrate

import (
	"strings"
	"testing"

	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestProjectTradeRendersProfitAndStale(t *testing.T) {
	st := &State{
		Primary: "trade",
		TradeProfit: map[string]any{
			"commodity": "Gold", "status": "ok",
			"units_scu": 10.0, "buy_price": 7000.0, "sell_price": 9500.0,
			"buy_terminal": "Area 18 TDD", "sell_terminal": "Checkmate",
			"capital_auec": 70000.0, "revenue_auec": 95000.0,
			"gross_profit_auec": 25000.0, "profit_per_scu": 2500.0,
			"stale": true, "game_version": "4.10.3",
		},
	}
	proj, ok := projectFor(st)
	if !ok {
		t.Fatal("trade projection did not activate")
	}
	joined := proj.Draft
	for _, f := range proj.Facts {
		joined += " " + f.Label + " " + f.Value
	}
	for _, want := range []string{"25000", "7000", "9500", "Area 18 TDD", "Checkmate", "10 SCU"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("projection missing %q: %s", want, joined)
		}
	}
	warnings := strings.Join(proj.Warnings, ";")
	if !strings.Contains(warnings, "stale") || !strings.Contains(warnings, "外部校准") {
		t.Fatalf("stale profit must request external calibration: %v", proj.Warnings)
	}
}

func TestProjectTradeUnavailable(t *testing.T) {
	st := &State{
		Primary: "trade_route",
		TradeProfit: map[string]any{
			"commodity": "Gold", "status": "no_sell_price",
			"message": "本地无卖出报价，无法计算跑商利润。",
		},
	}
	proj := projectTrade(st)
	if len(proj.Facts) != 1 || !strings.Contains(proj.Facts[0].Value, "无卖出报价") {
		t.Fatalf("facts=%+v", proj.Facts)
	}
	if strings.Contains(proj.Draft, "aUEC") {
		t.Fatalf("unavailable profit must not fabricate numbers: %q", proj.Draft)
	}
}

func TestAttachTradeProfit(t *testing.T) {
	db := testfixture.New(t)
	st := &State{
		Primary: "trade",
		Slots:   map[string]any{"commodity": "黄金", "min_cargo_scu": 10.0},
	}
	attachTradeProfit(db, st)
	if st.TradeProfit == nil {
		t.Fatal("trade profit not attached")
	}
	if st.TradeProfit["status"] != "ok" {
		t.Fatalf("profit=%#v", st.TradeProfit)
	}
	if units := st.TradeProfit["units_scu"]; units != 10.0 {
		t.Fatalf("units=%v", units)
	}

	// A ship filter shares the same slot names and must never call the trade calculator.
	ship := &State{Primary: "ship_stats", Slots: map[string]any{"min_cargo_scu": 100.0}}
	attachTradeProfit(db, ship)
	if ship.TradeProfit != nil {
		t.Fatalf("non-trade primary must not attach profit: %#v", ship.TradeProfit)
	}
}

func TestBuildClaimGapsIncludesUnpricedBlueprintMaterials(t *testing.T) {
	st := &State{
		Primary: "blueprint",
		Evidence: []map[string]any{{
			"tool": "sc_blueprint_chain",
			"data": map[string]any{
				"materials": []map[string]any{{"name": "Bexalite", "missing_price": true}},
				"cost_summary": map[string]any{
					"unpriced_materials": []string{"Bexalite"},
					"has_missing_price":  true,
				},
			},
		}},
	}
	gaps := strings.Join(buildClaimGaps(st), ";")
	if !strings.Contains(gaps, "Bexalite") || !strings.Contains(gaps, "estimated_min_cost") {
		t.Fatalf("claim gaps missing unpriced material: %q", gaps)
	}
}
