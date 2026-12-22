package mcp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/search"
)

func TestEntityFactsCompactHardpointsRentAndVersionSkew(t *testing.T) {
	t.Setenv("SC_SEARCH_USER_SOURCES", filepath.Join(t.TempDir(), "SOURCES.md"))
	t.Setenv("SC_SEARCH_TIPS", filepath.Join(t.TempDir(), "TIPS.md"))

	conn, err := ingest.Open(filepath.Join(t.TempDir(), "skew.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := ingest.InitDB(conn); err != nil {
		t.Fatal(err)
	}

	// Seed 5.0.0 live DB with mixed 5.0.0 (sccraft/uex) and 4.10.3 (scw_items/scmdb) data.
	stmts := []string{
		`INSERT OR REPLACE INTO db_meta (key, value) VALUES ('active_game_version', '5.0.0')`,
		`INSERT INTO ingest_runs (source, game_version, started_at, finished_at, status, row_count) VALUES ('sccraft', '5.0.0-live.1', '2026-12-19T00:00:00Z', '2026-12-19T00:01:00Z', 'ok', 10)`,
		`INSERT INTO ingest_runs (source, game_version, started_at, finished_at, status, row_count) VALUES ('scmdb', '4.10.3-live.1', '2026-12-19T00:00:00Z', '2026-12-19T00:01:00Z', 'ok', 10)`,
		`INSERT INTO ingest_runs (source, game_version, started_at, finished_at, status, row_count) VALUES ('uex', '5.0.0', '2026-12-19T00:00:00Z', '2026-12-19T00:01:00Z', 'ok', 10)`,

		// Ship with hardpoints_json + buy & rent prices.
		`INSERT INTO entities (id, kind, canonical_name, canonical_key, display_zh, game_version, primary_source, updated_at) VALUES (1, 'ship', 'Drake Cutlass Black', '` + search.NormalizeName("Drake Cutlass Black") + `', '黑弯刀', 'scw-live', 'scw_api', '2026-12-19T00:00:00Z')`,
		`INSERT INTO entities (id, kind, canonical_name, canonical_key, display_zh, game_version, primary_source, updated_at) VALUES (2, 'terminal', 'Vantage Rentals - Lorville', '` + search.NormalizeName("Vantage Rentals - Lorville") + `', '', '5.0.0', 'uex', '2026-12-19T00:00:00Z')`,
		`INSERT INTO facts (entity_id, key, value_text, source, game_version) VALUES (1, 'hardpoints_json', '{"Shield":["1x S2"],"QuantumDrive":["1x S2"]}', 'scw_api', 'scw-live')`,
		`INSERT INTO facts (entity_id, key, value_num, unit, source, game_version) VALUES (1, 'cargo_scu', 46, 'SCU', 'scw_api', 'scw-live')`,
		`INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, source, game_version) VALUES (1, 2, 'buy', 2010960, 'uex', '5.0.0')`,
		`INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, source, game_version) VALUES (1, 2, 'rent', 50274, 'uex', '5.0.0')`,
		`INSERT INTO ship_profiles (entity_id, canonical_name, zh_name, manufacturer, cargo_scu, min_buy_price, min_buy_terminal, buy_shop_count) VALUES (1, 'Drake Cutlass Black', '黑弯刀', 'Drake Interplanetary', 46, 2010960, 'Vantage Rentals - Lorville', 1)`,

		// Item with key_stats_json from 4.10.3 + grade from 5.0.0 -> must preserve compact facts AND flag version_skew.
		`INSERT INTO entities (id, kind, canonical_name, canonical_key, display_zh, game_version, primary_source, updated_at) VALUES (3, 'item', 'FR-76', '` + search.NormalizeName("FR-76") + `', 'FR-76', '5.0.0-live.1', 'sccraft', '2026-12-19T00:00:00Z')`,
		`INSERT INTO facts (entity_id, key, value_text, source, game_version) VALUES (3, 'item_type', 'Shield', 'scw_items', '4.10.3-LIVE.1')`,
		`INSERT INTO facts (entity_id, key, value_text, source, game_version) VALUES (3, 'grade', 'A', 'sccraft', '5.0.0-live.1')`,
		`INSERT INTO facts (entity_id, key, value_text, source, game_version) VALUES (3, 'key_stats_json', '{"max_health":10560}', 'scw_items', '4.10.3-LIVE.1')`,

		// Blueprint (5.0.0 sccraft) linked to drop mission pool (4.10.3 scmdb).
		`INSERT INTO entities (id, kind, canonical_name, canonical_key, display_zh, game_version, primary_source, updated_at) VALUES (4, 'blueprint', 'FS-9 LMG Blueprint', '` + search.NormalizeName("FS-9 LMG Blueprint") + `', 'FS-9 蓝图', '5.0.0-live.1', 'sccraft', '2026-12-19T00:00:00Z')`,
		`INSERT INTO entities (id, kind, canonical_name, canonical_key, display_zh, game_version, primary_source, updated_at) VALUES (5, 'blueprint_pool', 'Pool A', '` + search.NormalizeName("Pool A") + `', '', '4.10.3-live.1', 'scmdb', '2026-12-19T00:00:00Z')`,
		`INSERT INTO entities (id, kind, canonical_name, canonical_key, display_zh, game_version, primary_source, updated_at) VALUES (6, 'mission', 'Bunker Raid', '` + search.NormalizeName("Bunker Raid") + `', '', '4.10.3-live.1', 'scmdb', '2026-12-19T00:00:00Z')`,
		`INSERT INTO relations (from_id, to_id, rel_type, source, game_version) VALUES (5, 4, 'pool_contains_blueprint', 'scmdb', '4.10.3-live.1')`,
		`INSERT INTO relations (from_id, to_id, rel_type, source, game_version) VALUES (6, 5, 'mission_reward_blueprint_pool', 'scmdb', '4.10.3-live.1')`,
	}
	for _, stmt := range stmts {
		if _, err := conn.Exec(stmt); err != nil {
			t.Fatalf("seed stmt failed: %v\nSQL: %s", err, stmt)
		}
	}

	session := connectDefaultServer(t, conn)

	// 1. Ship compact facts must include hardpoints_json + rent summary.
	_, shipEnv := callTool(t, session, "sc_entity_facts", map[string]any{"name_or_id": "Drake Cutlass Black", "kind": "ship"})
	shipData, _ := shipEnv["data"].(map[string]any)
	shipFacts := anyx.Maps(shipData["facts"])
	foundHP := false
	for _, f := range shipFacts {
		if anyx.String(f["key"]) == "hardpoints_json" && strings.Contains(anyx.String(f["value_text"]), "Shield") {
			foundHP = true
		}
	}
	if !foundHP {
		t.Fatalf("expected hardpoints_json in compact ship facts, got %+v", shipFacts)
	}

	// 2. Ship filter must include min_rent_price.
	_, filterEnv := callTool(t, session, "sc_filter_entities", map[string]any{"kind": "ship", "buyable_only": true})
	shipRows := anyx.Maps(filterEnv["data"])
	if len(shipRows) != 1 || anyx.Float(shipRows[0]["min_rent_price"]) != 50274 {
		t.Fatalf("expected min_rent_price=50274 in ship filter, got %+v", shipRows)
	}

	// 3. Item with key_stats_json from 4.10.3 + grade from 5.0.0 must keep key_stats_json & flag version_skew.
	_, itemEnv := callTool(t, session, "sc_entity_facts", map[string]any{"name_or_id": "FR-76", "kind": "item"})
	itemData, _ := itemEnv["data"].(map[string]any)
	itemMeta, _ := itemEnv["meta"].(map[string]any)
	if !hasFactKey(anyx.Maps(itemData["facts"]), "key_stats_json") {
		t.Fatalf("expected key_stats_json in compact item facts, got %+v", itemData["facts"])
	}
	if !anyx.Bool(itemMeta["version_skew"]) {
		t.Fatalf("expected version_skew=true on mixed 5.0.0/4.10.3 item, got meta=%+v", itemMeta)
	}
	if itemMeta["coverage"] != coverageSnapshotStale {
		t.Fatalf("expected snapshot_stale for skewed item with full stats, got %v", itemMeta["coverage"])
	}

	// 4. Blueprint chain mixing 5.0.0 sccraft blueprint with 4.10.3 scmdb drop missions must flag version_skew.
	_, bpEnv := callTool(t, session, "sc_operator", map[string]any{"op": "blueprint_chain", "blueprint": "FS-9 LMG Blueprint"})
	bpMeta, _ := bpEnv["meta"].(map[string]any)
	if !anyx.Bool(bpMeta["version_skew"]) {
		t.Fatalf("expected version_skew=true on 5.0.0 blueprint + 4.10.3 scmdb obtain, got meta=%+v", bpMeta)
	}
	if bpMeta["coverage"] != coverageSnapshotStale {
		t.Fatalf("expected coverage=snapshot_stale on skewed blueprint_chain, got %v", bpMeta["coverage"])
	}
}
