package ingest

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// TestInitDBMigratesLegacyLocationDirectory locks the v0.2 upgrade path: an
// old DB has location_directory without ancestry_path/depth and no retrieval
// tables. InitDB must add the columns/indexes and create empty retrieval tables
// without touching existing rows.
func TestInitDBMigratesLegacyLocationDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`
		CREATE TABLE entities (
		  id INTEGER PRIMARY KEY AUTOINCREMENT, kind TEXT NOT NULL,
		  canonical_key TEXT NOT NULL DEFAULT '', canonical_name TEXT NOT NULL,
		  display_zh TEXT, slug TEXT, uuid TEXT,
		  primary_source TEXT NOT NULL DEFAULT '', game_version TEXT NOT NULL,
		  updated_at TEXT NOT NULL
		);
		CREATE TABLE aliases (
		  id INTEGER PRIMARY KEY AUTOINCREMENT, entity_id INTEGER NOT NULL,
		  alias TEXT NOT NULL, lang TEXT NOT NULL, source TEXT NOT NULL
		);
		CREATE TABLE location_directory (
		  entity_id INTEGER PRIMARY KEY, entity_kind TEXT NOT NULL,
		  canonical_name TEXT NOT NULL, zh_name TEXT, location_type TEXT,
		  system TEXT, planet TEXT, moon TEXT, parent_location_id INTEGER,
		  has_trade_prices INTEGER NOT NULL DEFAULT 0,
		  mission_count INTEGER NOT NULL DEFAULT 0
		);
		INSERT INTO entities (id, kind, canonical_name, game_version, updated_at)
		VALUES (1, 'location', 'Legacy Place', 'old', 'now');
		INSERT INTO location_directory (entity_id, entity_kind, canonical_name)
		VALUES (1, 'location', 'Legacy Place');
	`); err != nil {
		t.Fatal(err)
	}
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	cols, err := tableColumns(conn, "location_directory")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ancestry_path", "depth"} {
		if _, ok := cols[want]; !ok {
			t.Fatalf("location_directory missing %s after migration: %v", want, cols)
		}
	}
	var name string
	if err := conn.QueryRow("SELECT canonical_name FROM location_directory WHERE entity_id = 1").Scan(&name); err != nil || name != "Legacy Place" {
		t.Fatalf("legacy row lost: name=%q err=%v", name, err)
	}
	for _, table := range []string{"item_profiles", "alias_phonetics", "vocab_embeddings", "entity_embeddings"} {
		if ok, err := tableExists(conn, table); err != nil || !ok {
			t.Fatalf("missing retrieval table %s (err=%v)", table, err)
		}
	}
	// The ancestry index is created only after the migration adds the column.
	var indexName string
	if err := conn.QueryRow(
		"SELECT name FROM sqlite_master WHERE type='index' AND name='idx_location_dir_ancestry'",
	).Scan(&indexName); err != nil {
		t.Fatalf("ancestry index missing: %v", err)
	}
}
