package ingest

import (
	"path/filepath"
	"testing"
)

func TestInitDBSetsUserVersionAndDBMeta(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	var uv int
	if err := conn.QueryRow(`PRAGMA user_version`).Scan(&uv); err != nil || uv != CurrentSchemaVersion {
		t.Fatalf("user_version=%d err=%v want %d", uv, err, CurrentSchemaVersion)
	}
	if err := SetDBMeta(conn, "active_game_version", "5.0.0"); err != nil {
		t.Fatal(err)
	}
	if got := GetDBMeta(conn, "active_game_version"); got != "5.0.0" {
		t.Fatalf("got %q want 5.0.0", got)
	}
}

func TestVersionArbitrationByVolatility(t *testing.T) {
	// For ships, static rank is scw_api < uex < scmdb.
	// High volatility: 5.0.0 scmdb beats 4.10.3 scw_api under active 5.0.0.
	if c := preferCandidate("ship", volHigh, "scmdb", "5.0.0", "scw_api", "4.10.3", "5.0.0"); c >= 0 {
		t.Fatalf("expected 5.0.0 scmdb to beat 4.10.3 scw_api for volHigh, got %d", c)
	}
	// Medium volatility: cross-major 5.0.0 scmdb beats 4.10.3 scw_api.
	if c := preferCandidate("ship", volMedium, "scmdb", "5.0.0", "scw_api", "4.10.3", "5.0.0"); c >= 0 {
		t.Fatalf("expected 5.0.0 scmdb to beat 4.10.3 scw_api for volMedium cross-major, got %d", c)
	}
	// Medium volatility: same major, static source rank still wins (scw_api beats scmdb).
	if c := preferCandidate("ship", volMedium, "scw_api", "5.0.0", "scmdb", "5.0.0", "5.0.0"); c >= 0 {
		t.Fatalf("expected same-major scw_api to beat scmdb for volMedium, got %d", c)
	}
	// Low volatility: static source rank wins even across major versions.
	if c := preferCandidate("ship", volLow, "scw_api", "4.10.3", "scmdb", "5.0.0", "5.0.0"); c >= 0 {
		t.Fatalf("expected scw_api to beat scmdb for volLow, got %d", c)
	}
}

func TestRebuildPricesDropsCrossMajorStale(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	cid, _ := UpsertEntity(conn, "commodity", "Gold", "4.10.3", "gold", "")
	tid, _ := UpsertEntity(conn, "terminal", "Area18", "4.10.3", "a18", "")
	runID, _ := StartRun(conn, "uex", "5.0.0")
	_ = ReplacePrice(conn, cid, tid, "buy", 100, "uex", "4.10.3", runID, nil, "2026-12-01T00:00:00Z")
	_ = ReplacePrice(conn, cid, tid, "buy", 150, "uex", "5.0.0", runID, nil, "2026-12-18T00:00:00Z")
	_ = SetDBMeta(conn, "active_game_version", "5.0.0")
	_, _ = conn.Exec(`INSERT OR REPLACE INTO src_snapshots(source, game_version, fetched_at) VALUES ('uex', '5.0.0', '2026-12-18T00:00:00Z')`)

	if _, err := Consolidate(conn, ConsolidateOptions{ReportPath: filepath.Join(t.TempDir(), "r.json")}); err != nil {
		t.Fatal(err)
	}
	var cnt int
	var price float64
	var gv string
	_ = conn.QueryRow(`SELECT COUNT(*) FROM prices`).Scan(&cnt)
	if cnt != 1 {
		t.Fatalf("expected 1 winning price after consolidate, got %d", cnt)
	}
	_ = conn.QueryRow(`SELECT price, game_version FROM prices`).Scan(&price, &gv)
	if price != 150 || gv != "5.0.0" {
		t.Fatalf("got price=%v gv=%q, want 150 / 5.0.0", price, gv)
	}
	if active := GetDBMeta(conn, "active_game_version"); active != "5.0.0" {
		t.Fatalf("db_meta active_game_version=%q want 5.0.0", active)
	}
}

func TestExtractPatchNoteVersion(t *testing.T) {
	if got := extractPatchNoteVersion("Update:Star Citizen Alpha 4.10.3"); got != "4.10.3" {
		t.Fatalf("got %q want 4.10.3", got)
	}
	if got := extractPatchNoteVersion("Update:Star Citizen Alpha 5.0"); got != "5.0" {
		t.Fatalf("got %q want 5.0", got)
	}
	if got := extractPatchNoteVersion("No Version Here"); got != "" {
		t.Fatalf("got %q want empty", got)
	}
}

func TestLocDictionaryUpsertPreservesLegacyAlias(t *testing.T) {
	conn, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	id, _ := UpsertEntity(conn, "ship", "Carrack", "4.10.3", "carrack", "uuid-carrack")
	_ = UpsertFact(conn, id, "mass", "scw_api", "4.10.3", nil, "4000", nil, "t")
	_, _ = conn.Exec(`INSERT INTO loc_dictionary(ini_key, kind_hint, en_name, zh_name) VALUES ('loc:carrack|ship', 'ship', 'Carrack', '旧卡拉克')`)

	tx, err := conn.Begin()
	if err != nil {
		t.Fatal(err)
	}
	align := &alignResult{
		BySrc: map[srcKey]*alignedGroup{
			{"localization", "ship", "uuid-carrack"}: {ID: id, Kind: "ship"},
		},
	}
	n, err := buildLocDictionary(tx, stagedData{
		Aliases: []stagedAlias{{
			Source: "localization", Kind: "ship", SourceUID: "uuid-carrack",
			EnName: "Carrack", Alias: "卡拉克", Lang: "zh",
		}},
	}, align)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("expected 1 updated row, got %d", n)
	}
	var zh string
	_ = conn.QueryRow(`SELECT zh_name FROM loc_dictionary WHERE ini_key='loc:carrack|ship'`).Scan(&zh)
	if zh != "卡拉克" {
		t.Fatalf("loc_dictionary zh_name=%q want 卡拉克", zh)
	}
	var legacy int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM aliases WHERE entity_id=? AND alias='旧卡拉克' AND source='localization_legacy'`, id).Scan(&legacy)
	if legacy != 1 {
		t.Fatalf("expected old translation preserved as localization_legacy alias, got %d", legacy)
	}
}
