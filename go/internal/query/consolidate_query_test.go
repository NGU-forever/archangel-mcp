package query_test

import (
	"path/filepath"
	"testing"

	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestEntityFactsCompactIncludesCargoAndDocs(t *testing.T) {
	db := testfixture.New(t)
	bundle, err := query.EntityFacts(db, "Anvil Carrack", "compact")
	if err != nil {
		t.Fatal(err)
	}
	if bundle == nil {
		t.Fatal("no bundle")
	}
	foundCargo := false
	for _, f := range bundle["facts"].([]map[string]any) {
		if f["key"] == "cargo_scu" && f["value_num"] == 456.0 {
			foundCargo = true
		}
	}
	if !foundCargo {
		t.Fatalf("compact facts lost cargo_scu: %v", bundle["facts"])
	}
	sources := bundle["sources"].([]map[string]any)
	if len(sources) == 0 {
		t.Fatal("missing entity sources")
	}
	docs := bundle["docs"].([]map[string]any)
	if len(docs) != 1 {
		t.Fatalf("docs=%d want 1", len(docs))
	}
}

func TestEntityFactsPriceSummaryKeepsStaleGate(t *testing.T) {
	db := testfixture.NewWithOptions(t, testfixture.Options{UEXGameVersion: testfixture.StaleUEXVersion})
	bundle, err := query.EntityFacts(db, "Gold", "compact")
	if err != nil {
		t.Fatal(err)
	}
	if bundle == nil {
		t.Fatal("no bundle")
	}
	summary, ok := bundle["prices_summary"].(map[string]any)
	if !ok {
		t.Fatal("missing prices_summary")
	}
	sell, ok := summary["sell"].(map[string]any)
	if !ok {
		t.Fatalf("missing sell summary: %v", summary)
	}
	if sell["stale"] != true {
		t.Fatalf("sell.stale=%v want true", sell["stale"])
	}
	if sell["game_version"] != testfixture.StaleUEXVersion {
		t.Fatalf("sell.game_version=%v", sell["game_version"])
	}
}

func TestResolveNameDictionaryFallback(t *testing.T) {
	db := testfixture.New(t)
	if _, err := db.Exec(`
		INSERT INTO loc_dictionary (ini_key, kind_hint, en_name, zh_name)
		VALUES ('test:blaster', 'item', 'Test Blaster', '测试爆能枪')
	`); err != nil {
		t.Fatal(err)
	}
	rows, err := query.ResolveName(db, "测试爆能枪")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["kind"] != "dictionary_term" {
		t.Fatalf("unexpected rows: %#v", rows)
	}
	if rows[0]["canonical_name"] != "Test Blaster" {
		t.Fatalf("en name=%v", rows[0]["canonical_name"])
	}
}

func TestListLocationsIncludesTerminals(t *testing.T) {
	db := testfixture.New(t)
	rows, err := query.ListLocations(db, "", "", "", 50)
	if err != nil {
		t.Fatal(err)
	}
	gotTerminal := false
	for _, r := range rows {
		if r["entity_kind"] == "terminal" && r["canonical_name"] == "Area 18 TDD" {
			gotTerminal = true
		}
	}
	if !gotTerminal {
		t.Fatalf("ListLocations missed UEX terminal: %#v", rows)
	}
}

func TestConsolidatedQueryLayer(t *testing.T) {
	db := testfixture.New(t)
	if _, err := ingest.Consolidate(db, ingest.ConsolidateOptions{
		ReportPath: filepath.Join(t.TempDir(), "report.json"),
	}); err != nil {
		t.Fatal(err)
	}

	// location_directory now covers both locations and terminals.
	rows, err := query.ListLocations(db, "Area 18", "Stanton", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) < 2 {
		t.Fatalf("directory rows=%d want location+terminal", len(rows))
	}
	if rows[0]["entity_kind"] != "location" {
		t.Fatalf("first row kind=%v", rows[0]["entity_kind"])
	}

	// Missions are served by mission_profiles with total/truncation intact.
	list, err := query.ListMissions(db, "Bit Zeros", "", "", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Rows) != 5 || list.Total < 50 || !list.Truncated {
		t.Fatalf("profile mission list rows=%d total=%d truncated=%v", len(list.Rows), list.Total, list.Truncated)
	}

	// Rank/keyword filtering also runs on the profile table (no fact joins).
	ranked, err := query.ListMissions(db, "Bit Zeros", "Mercenary", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(ranked.Rows) != 10 || ranked.Total < 48 {
		t.Fatalf("ranked missions rows=%d total=%d", len(ranked.Rows), ranked.Total)
	}

	// Attribute filter through ship_profiles.
	ships, err := query.FilterEntities(db, query.FilterEntitiesParams{Kind: "ship", MinCargoSCU: floatPtr(100)})
	if err != nil {
		t.Fatal(err)
	}
	if len(ships) != 1 || ships[0]["canonical_name"] != "Anvil Carrack" {
		t.Fatalf("filter ships=%#v", ships)
	}

	// Relation graph: both blueprints need Bexalite.
	rels, err := query.QueryRelations(db, "Bexalite", "blueprint_requires", "inbound", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 2 {
		t.Fatalf("Bexalite inbound=%d want 2", len(rels))
	}

	// Give one blueprint material a UEX quote, then verify the chain joins it and
	// returns numeric prices plus the materialized output name.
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
	mats := chain["materials"].([]map[string]any)
	if len(mats) != 2 {
		t.Fatalf("materials=%d want 2", len(mats))
	}
	priced := false
	for _, m := range mats {
		if m["name"] == "Bexalite" {
			price, ok := m["best_buy_price"].(float64)
			if !ok || price != 123.5 {
				t.Fatalf("best_buy_price=%#v want float64 123.5", m["best_buy_price"])
			}
			priced = true
		}
	}
	if !priced {
		t.Fatal("Bexalite material missing")
	}
	if len(chain["missing"].([]string)) != 1 {
		t.Fatalf("missing=%v want only Agricium", chain["missing"])
	}
	blueprint := chain["blueprint"].(map[string]any)
	if blueprint["output_name"] != "Test BP" {
		t.Fatalf("output_name=%v", blueprint["output_name"])
	}
}

func floatPtr(v float64) *float64 { return &v }
