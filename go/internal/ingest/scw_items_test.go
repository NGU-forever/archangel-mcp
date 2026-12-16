package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncScwItemsAndConsolidateMaterializesItemProfiles(t *testing.T) {
	dir := t.TempDir()
	conn, err := Open(filepath.Join(dir, "test.sqlite"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatalf("init: %v", err)
	}
	rows := []map[string]any{
		{
			"uuid":     "fr76-uuid-1",
			"slug":     "fr-76",
			"name":     "FR-76",
			"type":     "Shield",
			"sub_type": "UNDEFINED",
			"size":     float64(2),
			"grade":    "A",
			"class":    "Military",
			"mass":     float64(185),
			"version":  "4.10.3-LIVE.13165946",
			"manufacturer": map[string]any{
				"name": "Gorgon Defender Industries",
				"code": "GAMA",
			},
			"shield": map[string]any{
				"max_health": float64(10350),
				"regen_rate": float64(420),
			},
			"description": map[string]any{
				"zh_CN": "军用A级2号护盾发生器",
			},
		},
		{
			"uuid":     "adp-helmet-1",
			"slug":     "adp-helmet",
			"name":     "ADP Helmet",
			"type":     "Char_Armor_Helmet",
			"sub_type": "Heavy",
			"size":     float64(1),
			"version":  "4.10.3-LIVE.13165946",
			"suit_armor": map[string]any{
				"damage_reduction": float64(0.4),
			},
		},
		// Duplicate UUID should be skipped cleanly.
		{
			"uuid": "fr76-uuid-1",
			"name": "FR-76",
			"type": "Shield",
		},
	}
	n, err := SyncScwItems(conn, rows)
	if err != nil {
		t.Fatalf("SyncScwItems: %v", err)
	}
	if n != 2 {
		t.Fatalf("expected 2 items synced, got %d", n)
	}
	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: os.DevNull}); err != nil {
		t.Fatalf("Consolidate: %v", err)
	}
	var itemType, subType, mfr, grade, cls, stats string
	var size int
	err = conn.QueryRow(`
		SELECT item_type, sub_type, manufacturer, size, grade, class, key_stats_json
		FROM item_profiles WHERE canonical_name = 'FR-76'
	`).Scan(&itemType, &subType, &mfr, &size, &grade, &cls, &stats)
	if err != nil {
		t.Fatalf("query FR-76 item_profile: %v", err)
	}
	if itemType != "Shield" || size != 2 || grade != "A" || cls != "Military" || mfr != "Gorgon Defender Industries" {
		t.Fatalf("unexpected FR-76 profile: type=%q size=%d grade=%q class=%q mfr=%q", itemType, size, grade, cls, mfr)
	}
	if !strings.Contains(stats, "10350") {
		t.Fatalf("expected shield stats in key_stats_json, got %q", stats)
	}
	var armorType, armorSub string
	if err := conn.QueryRow(`
		SELECT item_type, sub_type FROM item_profiles WHERE canonical_name = 'ADP Helmet'
	`).Scan(&armorType, &armorSub); err != nil {
		t.Fatalf("query ADP Helmet item_profile: %v", err)
	}
	if armorType != "Armor" || armorSub != "Helmet" {
		t.Fatalf("expected Armor/Helmet, got %q/%q", armorType, armorSub)
	}
}
