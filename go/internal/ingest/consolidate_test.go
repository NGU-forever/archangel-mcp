package ingest

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func buildConsolidateFixture(t *testing.T) *sql.DB {
	t.Helper()
	conn := openTestDB(t)
	vehicles := []map[string]any{
		{
			"uuid": "u-gladius", "name": "Gladius", "game_name": "Aegis Gladius", "slug": "gladius",
			"cargo_capacity": 32.0,
			"manufacturer":   map[string]any{"name": "Aegis Dynamics", "code": "AEGS"},
			"size":           map[string]any{"en_EN": "Small", "zh_CN": "小"},
			"career":         map[string]any{"en_EN": "Combat", "zh_CN": "战斗"},
		},
	}
	if _, err := SyncScwVehicles(conn, vehicles); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncUexPayload(conn, UexPayload{
		GameVersion: "4.10.3",
		Terminals:   []map[string]any{{"id": 1.0, "name": "Area 18 TDD", "code": "A18", "star_system_name": "Stanton"}},
		Commodities: []map[string]any{{"id": 10.0, "name": "Gold", "slug": "gold"}},
		Prices: []map[string]any{
			{"id_commodity": 10.0, "id_terminal": 1.0, "price_sell": 9500.0, "scu_sell": 100.0},
		},
		Vehicles: []map[string]any{
			{"id": 7.0, "name": "Gladius", "name_full": "Aegis Gladius", "slug": "gladius"},
		},
		VehiclePurchases: []map[string]any{
			{"id_vehicle": 7.0, "id_terminal": 1.0, "price_buy": 1000000.0, "vehicle_name": "Gladius"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncScwBlueprints(conn, []map[string]any{
		{
			"uuid": "bp-gold", "output_name": "Gold Ingot", "craft_time_seconds": 120.0,
			"ingredients": []any{
				map[string]any{"name": "Gold", "kind": "resource", "quantity_scu": 2.0},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{
		"version": "4.10.3-live.test",
		"factions": map[string]any{
			"f1": map[string]any{"name": "Testers"},
		},
		"locationPools": map[string]any{
			"loc1": map[string]any{"name": "Area 18", "type": "LandingZone", "system": "Stanton"},
		},
		"contracts": []any{
			map[string]any{
				"id": "m1", "debugName": "Fixture_Mission_1", "title": "Test Mission",
				"contractorName": "Testers", "factionGuid": "f1",
				"rewardUEC": 1000.0, "availableSystems": []any{"Stanton"},
				"locations":   []any{"loc1"},
				"minStanding": map[string]any{"name": "Junior", "minReputation": 100.0},
				"canBeShared": true, "onceOnly": false,
				"description": "A short test contract description.",
			},
		},
	}
	if _, err := SyncScmdbPayload(conn, payload); err != nil {
		t.Fatal(err)
	}
	en := map[string]string{
		"vehicle_Name_Gladius":   "Gladius",
		"item_Name_Ammonia":      "Ammonia description.",
		"items_commodities_Gold": "Gold",
	}
	zh := map[string]string{
		"vehicle_Name_Gladius":   "短剑",
		"item_Name_Ammonia":      "氨描述",
		"items_commodities_Gold": "黄金",
	}
	if _, err := SyncLocalization(conn, t.TempDir(), en, zh); err != nil {
		t.Fatal(err)
	}
	return conn
}

func scalarInt(t *testing.T, conn *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := conn.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func TestConsolidateMergesAndCleans(t *testing.T) {
	conn := buildConsolidateFixture(t)
	opts := ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "report.json")}
	res, err := Consolidate(conn, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res.Entities == 0 || res.SourceEntities == 0 {
		t.Fatalf("empty consolidate result: %+v", res)
	}

	// One canonical Gladius, with multi-source lineage and Chinese display name.
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM entities WHERE kind = 'ship' AND canonical_name = 'Aegis Gladius'"); n != 1 {
		t.Fatalf("gladius rows=%d want 1", n)
	}
	var shipID int64
	if err := conn.QueryRow("SELECT id FROM entities WHERE kind = 'ship' AND canonical_name = 'Aegis Gladius'").Scan(&shipID); err != nil {
		t.Fatal(err)
	}
	var sources int
	if err := conn.QueryRow("SELECT COUNT(DISTINCT source) FROM entity_sources WHERE entity_id = ?", shipID).Scan(&sources); err != nil {
		t.Fatal(err)
	}
	if sources < 2 {
		t.Fatalf("gladius sources=%d want >=2", sources)
	}
	var zh string
	if err := conn.QueryRow("SELECT COALESCE(display_zh, '') FROM entities WHERE id = ?", shipID).Scan(&zh); err != nil || zh != "短剑" {
		t.Fatalf("display_zh=%q err=%v", zh, err)
	}

	// Gold is connected to both UEX prices and the SCW blueprint recipe.
	var goldID int64
	if err := conn.QueryRow("SELECT id FROM entities WHERE kind = 'commodity' AND canonical_name = 'Gold'").Scan(&goldID); err != nil {
		t.Fatal(err)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM prices WHERE commodity_entity_id = ?", goldID); n != 1 {
		t.Fatalf("gold prices=%d want 1", n)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM relations WHERE rel_type = 'blueprint_requires' AND to_id = ?", goldID); n != 1 {
		t.Fatalf("gold recipe edges=%d want 1", n)
	}

	// Localization description pseudo-entity is gone, but the dictionary keeps it.
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM entities WHERE canonical_name LIKE 'Ammonia description%'"); n != 0 {
		t.Fatalf("description pseudo-entity survived: %d", n)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM loc_dictionary WHERE en_name = 'Ammonia description.' AND zh_name = '氨描述'"); n != 1 {
		t.Fatalf("dictionary fallback missing")
	}

	// Serving tables.
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM mission_profiles WHERE debug_name = 'Fixture_Mission_1'"); n != 1 {
		t.Fatalf("mission profile missing")
	}
	var reward float64
	var locationCount int
	if err := conn.QueryRow("SELECT reward_uec, location_count FROM mission_profiles WHERE debug_name = 'Fixture_Mission_1'").Scan(&reward, &locationCount); err != nil {
		t.Fatal(err)
	}
	if reward != 1000 || locationCount != 1 {
		t.Fatalf("mission reward=%v locations=%d", reward, locationCount)
	}
	var terminalID, parentID sql.NullInt64
	if err := conn.QueryRow("SELECT entity_id, parent_location_id FROM location_directory WHERE canonical_name = 'Area 18 TDD'").Scan(&terminalID, &parentID); err != nil {
		t.Fatal(err)
	}
	if !terminalID.Valid || !parentID.Valid {
		t.Fatalf("terminal directory row incomplete: %v %v", terminalID, parentID)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM ship_profiles WHERE entity_id = ? AND cargo_scu = 32", shipID); n != 1 {
		t.Fatalf("ship profile missing cargo")
	}

	// Idempotent: a second pass keeps the same identity and edge counts.
	firstEntities := res.Entities
	res2, err := Consolidate(conn, opts)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Entities != firstEntities {
		t.Fatalf("second run entities=%d want %d", res2.Entities, firstEntities)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM entities WHERE kind = 'ship' AND canonical_name = 'Aegis Gladius'"); n != 1 {
		t.Fatalf("second run split gladius: %d", n)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM relations WHERE rel_type = 'blueprint_requires'"); n != 1 {
		t.Fatalf("second run recipe edges=%d", n)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM prices"); n != 2 {
		t.Fatalf("second run prices=%d want 2 (commodity sell + ship buy)", n)
	}
}
func TestConsolidateEmptyDB(t *testing.T) {
	conn := openTestDB(t)
	path := filepath.Join(t.TempDir(), "report.json")
	res, err := Consolidate(conn, ConsolidateOptions{ReportPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if res.Entities != 0 || res.SourceEntities != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("report not written: %v", err)
	}
}
func TestConsolidateCreatesUniqueCanonicalIndex(t *testing.T) {
	conn := buildConsolidateFixture(t)
	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}); err != nil {
		t.Fatal(err)
	}
	rows, err := conn.Query("PRAGMA index_list(entities)")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := false
	for rows.Next() {
		var seq int
		var name string
		var unique, partial int
		var origin string
		if err := rows.Scan(&seq, &name, &unique, &origin, &partial); err != nil {
			t.Fatal(err)
		}
		if name == "idx_entities_canonical_key" {
			seen = true
			if unique != 1 {
				t.Fatalf("canonical index is not UNIQUE (unique=%d)", unique)
			}
		}
	}
	if !seen {
		t.Fatal("idx_entities_canonical_key missing")
	}
	if _, err := conn.Exec("INSERT INTO entities (kind, canonical_key, canonical_name, game_version, updated_at) VALUES ('ship', 'dupkey', 'Dup A', 'x', 'x'), ('ship', 'dupkey', 'Dup B', 'x', 'x')"); err == nil {
		t.Fatal("duplicate canonical key insert must fail")
	}
}

func TestConsolidateKeepsRawLoserFacts(t *testing.T) {
	conn := buildConsolidateFixture(t)
	var shipID int64
	if err := conn.QueryRow("SELECT id FROM entities WHERE kind = 'ship' AND canonical_name = 'Aegis Gladius'").Scan(&shipID); err != nil {
		t.Fatal(err)
	}
	winner, loser := 100.0, 200.0
	if err := UpsertFact(conn, shipID, "mass", scwAPISource, scwAPIGameVersion, nil, "", &winner, "kg"); err != nil {
		t.Fatal(err)
	}
	if err := UpsertFact(conn, shipID, "mass", locSource, locGameVersion, nil, "", &loser, "kg"); err != nil {
		t.Fatal(err)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM src_facts WHERE key = 'mass'"); n != 2 {
		t.Fatalf("staged mass rows=%d want 2 (raw losers must be kept)", n)
	}
	opts := ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}
	if _, err := Consolidate(conn, opts); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow("SELECT id FROM entities WHERE kind = 'ship' AND canonical_name = 'Aegis Gladius'").Scan(&shipID); err != nil {
		t.Fatal(err)
	}
	var source string
	var num float64
	if err := conn.QueryRow("SELECT source, value_num FROM facts WHERE entity_id = ? AND key = 'mass'", shipID).Scan(&source, &num); err != nil {
		t.Fatal(err)
	}
	if source != scwAPISource || num != winner {
		t.Fatalf("canonical winner=%s/%v want scw_api/%v", source, num, winner)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM src_facts WHERE key = 'mass'"); n != 2 {
		t.Fatalf("second pass wiped staged raw rows: %d", n)
	}
}
func TestConsolidateLinksBlueprintOutput(t *testing.T) {
	conn := buildConsolidateFixture(t)
	// A crafted item that shares the blueprint's output name.
	itemID, err := UpsertEntity(conn, "item", "Gold Ingot", "4.10.3", "", "item-gold-ingot")
	if err != nil {
		t.Fatal(err)
	}
	if err := UpsertFact(conn, itemID, "item_class", "uex", "4.10.3", nil, "weapon", nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}); err != nil {
		t.Fatal(err)
	}
	var bpID, outID int64
	if err := conn.QueryRow("SELECT entity_id, output_entity_id FROM blueprint_profiles WHERE canonical_name = 'Gold Ingot'").Scan(&bpID, &outID); err != nil {
		t.Fatal(err)
	}
	if outID == 0 {
		t.Fatal("blueprint output_entity_id not linked")
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM relations WHERE from_id = ? AND to_id = ? AND rel_type = 'crafts'", bpID, outID); n != 1 {
		t.Fatalf("crafts relation rows=%d", n)
	}
}
func TestConsolidateBootstrapsMissingStagingSource(t *testing.T) {
	conn := buildConsolidateFixture(t)
	// Simulate a source synced before the staging layer existed: canonical rows
	// exist, staging rows do not.
	for _, table := range []string{"src_entities", "src_aliases", "src_facts", "src_relations", "src_prices", "src_documents"} {
		if _, err := conn.Exec("DELETE FROM " + table + " WHERE source IN ('scw_api', 'uex')"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}); err != nil {
		t.Fatal(err)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM entities WHERE kind = 'ship' AND canonical_name = 'Aegis Gladius'"); n != 1 {
		t.Fatalf("ship lost after missing-source bootstrap: %d", n)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM prices"); n != 2 {
		t.Fatalf("prices lost after missing-source bootstrap: %d", n)
	}
	if n := scalarInt(t, conn, "SELECT COUNT(*) FROM src_entities WHERE source = 'uex'"); n == 0 {
		t.Fatal("uex staging was not rebuilt")
	}
}

func TestConsolidateLinksSuffixTerminalParentAndBackfillsSystem(t *testing.T) {
	conn := buildConsolidateFixture(t)
	if _, err := SyncUexPayload(conn, UexPayload{
		GameVersion: "4.10.3",
		Terminals: []map[string]any{
			{"id": 1.0, "name": "Area 18 TDD", "code": "A18", "star_system_name": "Stanton"},
			{"id": 2.0, "name": "TDD - Trade and Development Division - Area 18", "code": "A18TDD", "star_system_name": "Stanton"},
		},
		Commodities: []map[string]any{{"id": 10.0, "name": "Gold", "slug": "gold"}},
		Prices: []map[string]any{
			{"id_commodity": 10.0, "id_terminal": 2.0, "price_sell": 9500.0, "scu_sell": 100.0},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncScmdbPayload(conn, map[string]any{
		"version":  "4.10.3-live.test",
		"factions": map[string]any{"f1": map[string]any{"name": "Testers"}},
		"locationPools": map[string]any{
			// Mirrors live SCMDB: no space ("Area18") and empty star system.
			"loc1": map[string]any{"name": "Area18", "type": "Destination", "system": ""},
		},
		"contracts": []any{},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}); err != nil {
		t.Fatal(err)
	}

	var locID int64
	var locSys string
	if err := conn.QueryRow(`
		SELECT entity_id, system FROM location_directory
		WHERE entity_kind = 'location' AND canonical_name = 'Area18'
	`).Scan(&locID, &locSys); err != nil {
		t.Fatal(err)
	}
	if locSys != "Stanton" {
		t.Fatalf("Area18 backfilled system=%q want Stanton", locSys)
	}
	var parentID sql.NullInt64
	if err := conn.QueryRow(`
		SELECT parent_location_id FROM location_directory
		WHERE entity_kind = 'terminal' AND canonical_name = 'TDD - Trade and Development Division - Area 18'
	`).Scan(&parentID); err != nil {
		t.Fatal(err)
	}
	if !parentID.Valid || parentID.Int64 != locID {
		t.Fatalf("suffix terminal parent_location_id=%+v want %d", parentID, locID)
	}
}
