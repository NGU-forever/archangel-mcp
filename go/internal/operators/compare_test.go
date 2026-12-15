package operators_test

import (
	"database/sql"
	"math"
	"strings"
	"testing"

	"github.com/frankxiong/sc-search/internal/operators"
	// Blank import registers query's resolution/facts hooks into operators.
	_ "github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestCompareThreeShipsAlignsColumnsAndDiffs(t *testing.T) {
	db := testfixture.New(t)
	seedShipBuyPrice(t, db, "Anvil Carrack", 26657500)
	seedShipBuyPrice(t, db, "Aegis Gladius", 1500000)

	res, err := operators.CompareEntities(db, "ship", []string{"卡拉克", "短剑", "流星"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Kind != "ship" || len(res.Rows) != 3 {
		t.Fatalf("kind=%s rows=%d want ship/3", res.Kind, len(res.Rows))
	}
	if len(res.Columns) == 0 || res.Columns[0] != "厂商" {
		t.Fatalf("columns=%v", res.Columns)
	}
	carrack := compareRowByName(res.Rows, "Anvil Carrack")
	if carrack == nil {
		t.Fatalf("missing Carrack row: %+v", res.Rows)
	}
	if got := carrack["货舱(SCU)"]; got != 456.0 {
		t.Fatalf("Carrack cargo=%v want 456", got)
	}
	if got := carrack["最低买价(aUEC)"]; got != 26657500.0 {
		t.Fatalf("Carrack min buy=%v", got)
	}
	wantPerMillion := round2Local(456 * 1e6 / 26657500)
	if got := carrack["每百万aUEC货舱(SCU)"]; math.Abs(got.(float64)-wantPerMillion) > 0.01 {
		t.Fatalf("per-million=%v want %.4f", got, wantPerMillion)
	}

	gladius := compareRowByName(res.Rows, "Aegis Gladius")
	if gladius == nil || gladius["货舱(SCU)"] != nil {
		t.Fatalf("0-SCU ship must keep a nil cargo cell: %+v", gladius)
	}
	meteor := compareRowByName(res.Rows, "RSI Meteor")
	if meteor == nil || meteor["最低买价(aUEC)"] != nil || meteor["每百万aUEC货舱(SCU)"] != nil {
		t.Fatalf("unpriced ship must not synthesize a price: %+v", meteor)
	}
	if !containsSubstring(res.Warnings, "RSI Meteor") || !containsSubstring(res.Missing, "min_buy_price") {
		t.Fatalf("missing price must be surfaced: missing=%v warnings=%v", res.Missing, res.Warnings)
	}

	joined := strings.Join(res.DiffHighlights, " | ")
	if !strings.Contains(joined, "最大货舱") || !strings.Contains(joined, "Anvil Carrack") {
		t.Fatalf("diff highlights missing max cargo: %v", res.DiffHighlights)
	}
	if !strings.Contains(joined, "最低游戏内买价") || !strings.Contains(joined, "Aegis Gladius") {
		t.Fatalf("diff highlights missing min price: %v", res.DiffHighlights)
	}
	if !strings.Contains(joined, "性价比最高") || !strings.Contains(joined, "Anvil Carrack") {
		t.Fatalf("diff highlights missing per-million best: %v", res.DiffHighlights)
	}
}

func TestCompareMissingPriceIsSafe(t *testing.T) {
	db := testfixture.New(t)
	res, err := operators.CompareEntities(db, "ship", []string{"流星", "卡拉克"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 2 {
		t.Fatalf("rows=%d want 2", len(res.Rows))
	}
	for _, row := range res.Rows {
		if row["最低买价(aUEC)"] != nil {
			t.Fatalf("unpriced ship row has a price: %+v", row)
		}
		if row["每百万aUEC货舱(SCU)"] != nil {
			t.Fatalf("unpriced ship row has a ratio: %+v", row)
		}
	}
	if len(res.DiffHighlights) != 1 || !strings.Contains(res.DiffHighlights[0], "最大货舱") {
		t.Fatalf("only the cargo highlight should survive: %v", res.DiffHighlights)
	}
}

func TestCompareRequiresAtLeastTwoEntities(t *testing.T) {
	db := testfixture.New(t)
	res, err := operators.CompareEntities(db, "ship", []string{"卡拉克"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Rows) != 0 || len(res.Warnings) == 0 {
		t.Fatalf("single entity must fail closed: %+v", res)
	}
}

func seedShipBuyPrice(t *testing.T, db *sql.DB, ship string, price float64) {
	t.Helper()
	var shipID, terminalID int64
	if err := db.QueryRow(`SELECT id FROM entities WHERE canonical_name = ? AND kind = 'ship'`, ship).Scan(&shipID); err != nil {
		t.Fatalf("ship %s: %v", ship, err)
	}
	if err := db.QueryRow(`SELECT id FROM entities WHERE canonical_name = 'Area 18 TDD'`).Scan(&terminalID); err != nil {
		t.Fatalf("terminal: %v", err)
	}
	if _, err := db.Exec(`
		INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, source, game_version)
		VALUES (?, ?, 'buy', ?, 'uex', ?)`,
		shipID, terminalID, price, testfixture.FreshUEXVersion); err != nil {
		t.Fatalf("seed price for %s: %v", ship, err)
	}
}

func compareRowByName(rows []map[string]any, name string) map[string]any {
	for _, row := range rows {
		if anyxString(row["canonical_name"]) == name {
			return row
		}
	}
	return nil
}

func anyxString(v any) string {
	s, _ := v.(string)
	return s
}

func round2Local(v float64) float64 { return math.Round(v*100) / 100 }

func containsSubstring(items []string, want string) bool {
	for _, item := range items {
		if strings.Contains(item, want) {
			return true
		}
	}
	return false
}
