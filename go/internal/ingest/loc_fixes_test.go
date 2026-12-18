package ingest

import (
	"path/filepath"
	"testing"
)

func TestLocDictionaryNoSpuriousLegacyWithinSameRun(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	id, _ := UpsertEntity(conn, "ship", "Carrack", "4.10.3", "carrack", "uuid-carrack")
	tx, err := conn.Begin()
	if err != nil {
		t.Fatal(err)
	}
	align := &alignResult{
		BySrc: map[srcKey]*alignedGroup{
			{"localization", "ship", "uuid-carrack"}: {ID: id, Kind: "ship"},
		},
	}
	// Multiple global.ini translations for the same English name in one run.
	_, err = buildLocDictionary(tx, stagedData{
		Aliases: []stagedAlias{
			{Source: "localization", Kind: "ship", SourceUID: "uuid-carrack", EnName: "Carrack", Alias: "铁砧 克拉克", Lang: "zh"},
			{Source: "localization", Kind: "ship", SourceUID: "uuid-carrack", EnName: "Carrack", Alias: "克拉克", Lang: "zh"},
		},
	}, align)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var zh string
	_ = conn.QueryRow(`SELECT zh_name FROM loc_dictionary WHERE ini_key='loc:carrack|ship'`).Scan(&zh)
	if zh != "克拉克" {
		t.Fatalf("expected shortest candidate 克拉克, got %q", zh)
	}
	var legacy int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM aliases WHERE source='localization_legacy'`).Scan(&legacy)
	if legacy != 0 {
		t.Fatalf("expected 0 spurious legacy aliases within same run, got %d", legacy)
	}
}

func TestBlueprintBackfillsChineseFromOutput(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	itemID, _ := UpsertEntity(conn, "item", "P4-AR Rifle", "4.10.3", "", "uuid-p4ar")
	_ = UpsertFact(conn, itemID, "item_type", "scw_items", "4.10.3", nil, "WeaponPersonal", nil, "")
	_ = UpsertAlias(conn, itemID, "P4-AR 步枪", "zh", "localization")

	bpID, _ := UpsertEntity(conn, "blueprint", "P4-AR Rifle", "4.10.3", "", "bp-p4ar")
	_ = UpsertFact(conn, bpID, "craft_time_seconds", "scw_blueprint", "4.10.3", nil, "", nil, "s")

	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}); err != nil {
		t.Fatal(err)
	}
	var dispZH string
	if err := conn.QueryRow(`SELECT COALESCE(display_zh, '') FROM entities WHERE kind='blueprint'`).Scan(&dispZH); err != nil {
		t.Fatal(err)
	}
	if dispZH != "P4-AR 步枪" {
		t.Fatalf("blueprint display_zh=%q want P4-AR 步枪", dispZH)
	}
	var derivedCnt int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM aliases WHERE source='derived' AND alias IN ('P4-AR 步枪', 'P4-AR 步枪蓝图')`).Scan(&derivedCnt)
	if derivedCnt != 2 {
		t.Fatalf("expected 2 derived aliases, got %d", derivedCnt)
	}
}

func TestLocalizationIndexIsolatesKindAndMatchesMultiple(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	commID, _ := UpsertEntity(conn, "commodity", "Gold", "4.10.3", "", "c-gold")
	itemID, _ := UpsertEntity(conn, "item", "Gold", "4.10.3", "", "i-gold")
	shipID, _ := UpsertEntity(conn, "ship", "Anvil Carrack", "4.10.3", "", "s-carrack")
	runID, _ := StartRun(conn, locSource, locGameVersion)

	enMap := map[string]string{
		"generic_gold":        "Gold",
		"vehicle_name_crk":    "Carrack",
		"items_commodities_g": "Gold",
	}
	zhMap := map[string]string{
		"generic_gold":        "黄金",
		"vehicle_name_crk":    "克拉克",
		"items_commodities_g": "金矿",
	}
	if _, err := ApplyLocalizationMaps(conn, enMap, zhMap, runID, locGameVersion); err != nil {
		t.Fatal(err)
	}
	// Both commodity and item get 黄金 from applyMatchedAliases (no overwrite).
	var commHit, itemHit, itemWrong int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM aliases WHERE entity_id=? AND alias='黄金'`, commID).Scan(&commHit)
	_ = conn.QueryRow(`SELECT COUNT(*) FROM aliases WHERE entity_id=? AND alias='黄金'`, itemID).Scan(&itemHit)
	// items_commodities_g is kind=commodity, so item must NOT get 金矿.
	_ = conn.QueryRow(`SELECT COUNT(*) FROM aliases WHERE entity_id=? AND alias='金矿'`, itemID).Scan(&itemWrong)
	if commHit != 1 || itemHit != 1 || itemWrong != 0 {
		t.Fatalf("commHit=%d itemHit=%d itemWrong=%d", commHit, itemHit, itemWrong)
	}
	// Short name Carrack matches Anvil Carrack via ShipShortKey.
	var shipHit int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM aliases WHERE entity_id=? AND alias='克拉克'`, shipID).Scan(&shipHit)
	if shipHit != 1 {
		t.Fatalf("expected Anvil Carrack to receive 克拉克 via ShipShortKey, got %d", shipHit)
	}
}
