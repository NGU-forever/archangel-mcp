package ingest

import (
	"encoding/json"
	"math"
	"path/filepath"
	"testing"
)

func TestNormalizeSccraftVersion(t *testing.T) {
	cases := map[string]string{
		"LIVE-5.0.0-13468618":        "5.0.0-live.13468618",
		"PTU-5.0.0-13238477":         "5.0.0-ptu.13238477",
		"LIVE-4.8.0-hotfix-11952564": "4.8.0-live.hotfix-11952564",
		"5.0.0-live.13468618":        "5.0.0-live.13468618",
		"":                           "",
	}
	for in, want := range cases {
		if got := NormalizeSccraftVersion(in); got != want {
			t.Fatalf("NormalizeSccraftVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSccraftBeatsStaleScwBlueprintWithoutBlending(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}

	// 1. Legacy 4.x recipe from scw_blueprint: Iron (0.5) + Copper (0.2).
	if _, err := SyncScwBlueprints(conn, []map[string]any{{
		"uuid":               "bp-uuid-1",
		"output_name":        "10-Series Greatsword Cannon",
		"craft_time_seconds": 600.0,
		"craft_time_label":   "10m",
		"ingredients": []any{
			map[string]any{"name": "Iron", "kind": "resource", "quantity_scu": 0.5, "resource_type_uuid": "iron-uuid"},
			map[string]any{"name": "Copper", "kind": "resource", "quantity_scu": 0.2, "resource_type_uuid": "copper-uuid"},
		},
	}}); err != nil {
		t.Fatalf("SyncScwBlueprints: %v", err)
	}

	// 2. Fresh 5.0 recipe from sccraft: Iron across TWO slots (0.64 + 0.32 = 0.96) + Riccite (0.09); Copper removed.
	if _, err := SyncSccraftPayload(conn, []map[string]any{{
		"id":                 3532,
		"blueprint_id":       "bp_craft_kbar_ballisticcannon_s2",
		"name":               "10-Series Greatsword Cannon",
		"loc_key":            "item_namekbar_ballisticcannon_s2",
		"category":           "Vehiclegear / Weapons / Ballistic / Cannon",
		"component_type":     "WeaponGun",
		"component_size":     2.0,
		"craft_time_seconds": 960.0,
		"tiers":              1.0,
		"default_owned":      0.0,
		"version":            "LIVE-5.0.0-13468618",
		"ingredients": []any{
			map[string]any{
				"slot": "FRAME",
				"options": []any{
					map[string]any{
						"guid": "f386a33c-ac9a-400a-a7b8-fe1fc7c8d270",
						"name": "Iron", "quantity_scu": 0.64, "min_quality": 1.0, "unit": "scu",
						"loc_key": "items_commodities_iron",
					},
				},
				"quality_effects": []any{
					map[string]any{"stat": "Integrity", "quality_min": 0.0, "quality_max": 1000.0, "modifier_at_min": 0.9, "modifier_at_max": 1.1, "type": "multiplicative"},
				},
			},
			map[string]any{
				"slot": "BARREL",
				"options": []any{
					map[string]any{
						"guid": "f386a33c-ac9a-400a-a7b8-fe1fc7c8d270",
						"name": "Iron", "quantity_scu": 0.32, "min_quality": 200.0, "unit": "scu",
						"loc_key": "items_commodities_iron",
					},
				},
			},
			map[string]any{
				"slot": "CYCLER",
				"options": []any{
					map[string]any{
						"guid": "86d00bd8-08f7-4231-b375-a609803fc46d",
						"name": "Riccite", "quantity_scu": 0.09, "min_quality": 1.0, "unit": "scu",
						"loc_key": "items_commodities_riccite",
					},
				},
			},
		},
		"missions": []any{
			map[string]any{"mission_id": 185876, "name": "Kill Order", "drop_chance": "1.0000"},
			map[string]any{"mission_id": 185877, "name": "Primo Target", "drop_chance": "1.0000"},
		},
	}}, "LIVE-5.0.0-13468618"); err != nil {
		t.Fatalf("SyncSccraftPayload: %v", err)
	}

	// 3. Consolidate must let 5.0 sccraft replace the entire 4.x recipe cleanly.
	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}); err != nil {
		t.Fatalf("Consolidate: %v", err)
	}

	if active := GetDBMeta(conn, "active_game_version"); active != "5.0.0" {
		t.Fatalf("active_game_version = %q, want 5.0.0", active)
	}

	// No ghost mission entities created from sccraft display titles.
	var missionEntities int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM entities WHERE kind = 'mission'`).Scan(&missionEntities)
	if missionEntities != 0 {
		t.Fatalf("expected 0 ghost mission entities, got %d", missionEntities)
	}

	// Blueprint profile should have craft_time=960, ingredient_count=2 (Iron + Riccite, NO Copper), mission_count=2, output_entity_id populated.
	var craftSec float64
	var ingCount, missionCount int
	var outID int64
	if err := conn.QueryRow(`
		SELECT craft_time_seconds, ingredient_count, mission_count, COALESCE(output_entity_id, 0)
		FROM blueprint_profiles WHERE canonical_name = '10-Series Greatsword Cannon'
	`).Scan(&craftSec, &ingCount, &missionCount, &outID); err != nil {
		t.Fatalf("query blueprint_profiles: %v", err)
	}
	if craftSec != 960 || ingCount != 2 || missionCount != 2 || outID == 0 {
		t.Fatalf("got craftSec=%v ingCount=%d missionCount=%d outID=%d, want 960 / 2 / 2 / non-zero",
			craftSec, ingCount, missionCount, outID)
	}

	// Verify Copper was NOT blended in, and Iron summed 0.64 + 0.32 = 0.96 with 2 slots preserved.
	rows, err := conn.Query(`
		SELECT te.canonical_name, r.qty, r.meta_json, r.source
		FROM relations r
		JOIN entities fe ON fe.id = r.from_id
		JOIN entities te ON te.id = r.to_id
		WHERE fe.kind = 'blueprint' AND r.rel_type = 'blueprint_requires'
		ORDER BY te.canonical_name
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	gotMats := map[string]float64{}
	var ironMeta string
	for rows.Next() {
		var name, meta, src string
		var qty float64
		if err := rows.Scan(&name, &qty, &meta, &src); err != nil {
			t.Fatal(err)
		}
		if src != "sccraft" {
			t.Fatalf("expected winning recipe source sccraft, got %q for %s", src, name)
		}
		gotMats[name] = qty
		if name == "Iron" {
			ironMeta = meta
		}
	}
	if _, hasCopper := gotMats["Copper"]; hasCopper {
		t.Fatalf("stale 4.x ingredient Copper leaked into 5.0 recipe: %+v", gotMats)
	}
	if math.Abs(gotMats["Iron"]-0.96) > 1e-6 {
		t.Fatalf("Iron qty = %v, want 0.96 (0.64 + 0.32)", gotMats["Iron"])
	}
	if math.Abs(gotMats["Riccite"]-0.09) > 1e-6 {
		t.Fatalf("Riccite qty = %v, want 0.09", gotMats["Riccite"])
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(ironMeta), &decoded); err != nil {
		t.Fatalf("decode iron meta_json: %v", err)
	}
	slots, _ := decoded["slots"].([]any)
	if len(slots) != 2 {
		t.Fatalf("expected 2 aggregated Iron slots in meta_json, got %v", decoded)
	}
	if mq, _ := decoded["min_quality"].(float64); mq != 200 {
		t.Fatalf("expected max min_quality=200 across Iron slots, got %v", decoded["min_quality"])
	}
}
