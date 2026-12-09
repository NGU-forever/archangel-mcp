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
