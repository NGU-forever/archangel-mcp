package query_test

import (
	"path/filepath"
	"testing"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/query"
)

func TestBlueprintChainSccraftFallbackAndSlots(t *testing.T) {
	conn, err := ingest.Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := ingest.InitDB(conn); err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.SyncSccraftPayload(conn, []map[string]any{{
		"id":                 3532,
		"blueprint_id":       "bp_craft_kbar_ballisticcannon_s2",
		"name":               "10-Series Greatsword Cannon",
		"category":           "Vehiclegear / Weapons / Ballistic / Cannon",
		"component_type":     "WeaponGun",
		"component_size":     2.0,
		"craft_time_seconds": 960.0,
		"tiers":              1.0,
		"default_owned":      0.0,
		"version":            "LIVE-5.0.0-13468618",
		"ingredients": []any{
			map[string]any{
				"slot": "CYCLER",
				"options": []any{
					map[string]any{
						"guid": "86d00bd8-08f7-4231-b375-a609803fc46d",
						"name": "Riccite", "quantity_scu": 0.09, "min_quality": 250.0, "unit": "scu",
						"loc_key": "items_commodities_riccite",
					},
				},
				"quality_effects": []any{
					map[string]any{"stat": "Impact Force", "quality_min": 0.0, "quality_max": 1000.0, "modifier_at_min": 0.95, "modifier_at_max": 1.05, "type": "multiplicative"},
				},
			},
		},
		"missions": []any{
			map[string]any{"mission_id": 185876, "name": "Kill Order", "drop_chance": "1.0000"},
		},
	}}, "LIVE-5.0.0-13468618"); err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.Consolidate(conn, ingest.ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}); err != nil {
		t.Fatal(err)
	}

	chain, err := query.BlueprintChain(conn, "10-Series Greatsword Cannon")
	if err != nil {
		t.Fatalf("BlueprintChain: %v", err)
	}
	if chain == nil {
		t.Fatal("expected non-nil blueprint chain")
	}
	obtain, _ := chain["obtain"].(map[string]any)
	if anyx.String(obtain["source"]) != "sccraft" {
		t.Fatalf("obtain.source = %q, want sccraft", anyx.String(obtain["source"]))
	}
	missions := anyx.Maps(obtain["missions"])
	if len(missions) != 1 || anyx.String(missions[0]["name"]) != "Kill Order" {
		t.Fatalf("unexpected fallback missions: %+v", missions)
	}
	mats := anyx.Maps(chain["materials"])
	if len(mats) != 1 {
		t.Fatalf("expected 1 material, got %d", len(mats))
	}
	if anyx.Float(mats[0]["min_quality"]) != 250 {
		t.Fatalf("expected min_quality=250, got %v", mats[0]["min_quality"])
	}
	if mats[0]["slots"] == nil {
		t.Fatalf("expected slots metadata on material, got %+v", mats[0])
	}
}
