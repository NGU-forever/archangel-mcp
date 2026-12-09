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

	// Blueprint chain returns materials and flags missing market prices.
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
	if len(chain["missing"].([]string)) != 2 {
		t.Fatalf("missing=%v want both materials", chain["missing"])
	}
}

func floatPtr(v float64) *float64 { return &v }
