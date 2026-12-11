package query_test

import (
	"database/sql"
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/search"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func itemInt(v int) *int { return &v }

func entityID(t *testing.T, db *sql.DB, kind, name string) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRow(
		"SELECT id FROM entities WHERE kind = ? AND canonical_name = ? LIMIT 1", kind, name,
	).Scan(&id); err != nil {
		t.Fatalf("entity %s/%s: %v", kind, name, err)
	}
	return id
}

func seedEntity(t *testing.T, db *sql.DB, kind, name, zh string) int64 {
	t.Helper()
	res, err := db.Exec(`
		INSERT INTO entities (kind, canonical_key, canonical_name, display_zh, game_version, updated_at)
		VALUES (?, ?, ?, ?, 'test', '2026-01-01')
	`, kind, search.NormalizeName(name), name, zh)
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func seedLocation(t *testing.T, db *sql.DB, entityID int64, kind, name, path string, depth int) {
	t.Helper()
	if _, err := db.Exec(`
		INSERT INTO location_directory
		  (entity_id, entity_kind, canonical_name, system, ancestry_path, depth)
		VALUES (?, ?, ?, 'Stanton', ?, ?)
	`, entityID, kind, name, path, depth); err != nil {
		t.Fatal(err)
	}
}

func TestExtractContextPhoneticTypo(t *testing.T) {
	db := testfixture.New(t)
	carrack := entityID(t, db, "ship", "Anvil Carrack")
	if _, err := db.Exec(
		"INSERT INTO alias_phonetics (entity_id, kind, alias_text, pinyin_full, pinyin_abbr) VALUES (?, 'ship', '卡拉克', 'kalake', 'klk')",
		carrack,
	); err != nil {
		t.Fatal(err)
	}
	search.Invalidate(db)
	ctx, err := query.ExtractContext(db, "卡拉客能装多少货", "")
	if err != nil {
		t.Fatal(err)
	}
	ships := ctx.EntitiesByKind["ship"]
	if len(ships) == 0 {
		t.Fatalf("no ship bound; entities=%v", ctx.Entities)
	}
	if ships[0]["canonical_name"] != "Anvil Carrack" {
		t.Fatalf("wrong ship: %v", ships[0])
	}
	if ships[0]["match_source"] != "phonetic_fuzzy" {
		t.Fatalf("match_source=%v want phonetic_fuzzy", ships[0]["match_source"])
	}
}

func TestFilterItemsByAttributes(t *testing.T) {
	db := testfixture.New(t)
	fr76 := seedEntity(t, db, "item", "FR-76", "FR-76")
	fr66 := seedEntity(t, db, "item", "FR-66", "FR-66")
	cooler := seedEntity(t, db, "item", "Cooler Military", "军用冷却器")
	rows := []struct {
		id    int64
		name  string
		typ   string
		size  int
		grade string
		class string
		price float64
	}{
		{fr76, "FR-76", "Shield", 2, "A", "Military", 18200},
		{fr66, "FR-66", "Shield", 1, "B", "Civilian", 5000},
		{cooler, "Cooler Military", "Cooler", 2, "A", "Military", 9000},
	}
	for _, row := range rows {
		if _, err := db.Exec(`
			INSERT INTO item_profiles
			  (entity_id, canonical_name, zh_name, item_type, manufacturer, size, grade, class,
			   key_stats_json, min_buy_price, min_buy_terminal, buy_shop_count)
			VALUES (?, ?, ?, ?, 'Ascension', ?, ?, ?, '{}', ?, 'Area 18 TDD', 1)
		`, row.id, row.name, row.name, row.typ, row.size, row.grade, row.class, row.price); err != nil {
			t.Fatal(err)
		}
	}
	got, err := query.FilterEntities(db, query.FilterEntitiesParams{
		Kind: "item", ItemType: "Shield", Size: itemInt(2), Grade: "A",
		Class: "Military", MaxPrice: floatPtr(20000), Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0]["canonical_name"] != "FR-76" {
		t.Fatalf("unexpected item filter rows: %+v", got)
	}
	cheap, err := query.FilterEntities(db, query.FilterEntitiesParams{
		Kind: "item", MaxPrice: floatPtr(10000), BuyableOnly: true, Limit: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(cheap) != 2 {
		t.Fatalf("max_price item filter got %d rows: %+v", len(cheap), cheap)
	}
}

func TestItemConstraintsAndRouteKind(t *testing.T) {
	db := testfixture.New(t)
	ctx, err := query.ExtractContext(db, "S2 军用 A 级护盾有哪些", "")
	if err != nil {
		t.Fatal(err)
	}
	checks := map[string]any{
		"item_type": "Shield",
		"size":      2,
		"grade":     "A",
		"class":     "Military",
	}
	for key, want := range checks {
		if got := ctx.Constraints[key]; got != want {
			t.Errorf("constraint %s=%v want %v", key, got, want)
		}
	}
	decision, err := query.RouteClassify(db, "S2 军用 A 级护盾有哪些", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Slots["kind"] != "item" {
		t.Fatalf("route kind=%v want item (slots=%v)", decision.Slots["kind"], decision.Slots)
	}
}

func TestAncestrySubtreeLocationRollup(t *testing.T) {
	db := testfixture.New(t)
	crusader := seedEntity(t, db, "location", "Crusader", "十字军")
	yela := seedEntity(t, db, "location", "Yela", "耶拉")
	grim := seedEntity(t, db, "terminal", "Grim HEX Terminal", "Grim HEX 终端")
	arccorp := seedEntity(t, db, "location", "ArcCorp", "弧光")
	area18 := seedEntity(t, db, "terminal", "TDD - Area 18", "")
	seedLocation(t, db, crusader, "location", "Crusader", "/stanton/crusader", 1)
	seedLocation(t, db, yela, "location", "Yela", "/stanton/crusader/yela", 2)
	seedLocation(t, db, grim, "terminal", "Grim HEX Terminal", "/stanton/crusader/yela/grim_hex", 4)
	seedLocation(t, db, arccorp, "location", "ArcCorp", "/stanton/arccorp", 1)
	seedLocation(t, db, area18, "terminal", "TDD - Area 18", "/stanton/arccorp/area_18/tdd", 4)

	rows, err := query.ListLocations(db, "Crusader", "", "terminal", 20)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, row := range rows {
		names[asTestString(row["canonical_name"])] = true
	}
	if !names["Grim HEX Terminal"] {
		t.Fatalf("subtree missing Grim HEX terminal: %v", names)
	}
	if names["TDD - Area 18"] {
		t.Fatalf("subtree leaked unrelated terminal: %v", names)
	}
	ids, paths := query.DescendantLocationIDs(db, "Crusader")
	if len(paths) == 0 || len(ids) < 3 {
		t.Fatalf("descendant ids=%v paths=%v", ids, paths)
	}
}

func TestBestPricesInLocationSubtree(t *testing.T) {
	db := testfixture.New(t)
	crusader := seedEntity(t, db, "location", "Crusader", "十字军")
	terminal := seedEntity(t, db, "terminal", "TDD - Orison", "奥里森贸易局")
	seedLocation(t, db, crusader, "location", "Crusader", "/stanton/crusader", 1)
	seedLocation(t, db, terminal, "terminal", "TDD - Orison", "/stanton/crusader/orison/tdd", 4)
	var goldID int64
	if err := db.QueryRow("SELECT id FROM entities WHERE kind='commodity' AND canonical_name='Gold'").Scan(&goldID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, source, game_version)
		VALUES (?, ?, 'sell', 9900, 'test-scope', '4.10.3')
	`, goldID, terminal); err != nil {
		t.Fatal(err)
	}
	rows, err := query.BestPricesInLocation(db, "Gold", "sell", "Crusader", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["terminal"] != "TDD - Orison" {
		t.Fatalf("unexpected scoped prices: %+v", rows)
	}
}

func TestRelationsScopedToSubtree(t *testing.T) {
	db := testfixture.New(t)
	mission := seedEntity(t, db, "mission", "Scoped Test Mission", "范围任务")
	crusader := seedEntity(t, db, "location", "Crusader", "十字军")
	outside := seedEntity(t, db, "location", "Checkmate", "")
	seedLocation(t, db, crusader, "location", "Crusader", "/stanton/crusader", 1)
	for _, to := range []int64{crusader, outside} {
		if _, err := db.Exec(`
			INSERT INTO relations (from_id, to_id, rel_type, source, game_version)
			VALUES (?, ?, 'mission_location', 'test', '4.10.3')
		`, mission, to); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := query.QueryRelationsByKindInLocation(
		db, "Scoped Test Mission", "mission", "mission_location", "outbound", "", "Crusader", 10,
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["to_name"] != "Crusader" {
		t.Fatalf("unexpected scoped relations: %+v", rows)
	}
}
