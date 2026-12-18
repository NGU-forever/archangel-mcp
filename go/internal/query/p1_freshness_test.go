package query

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestDBWithMeta(t *testing.T, active string) *sql.DB {
	t.Helper()
	conn, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_, err = conn.Exec(`
		CREATE TABLE db_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		CREATE TABLE ingest_runs (id INTEGER PRIMARY KEY AUTOINCREMENT, source TEXT NOT NULL, game_version TEXT, started_at TEXT NOT NULL, finished_at TEXT, status TEXT NOT NULL, row_count INTEGER, notes TEXT);
	`)
	if err != nil {
		t.Fatal(err)
	}
	if active != "" {
		_, _ = conn.Exec(`INSERT INTO db_meta(key, value) VALUES ('active_game_version', ?)`, active)
	}
	return conn
}

func TestLiveGameVersionReadsDBMeta(t *testing.T) {
	conn := openTestDBWithMeta(t, "5.0.0-live.999")
	_, _ = conn.Exec(`INSERT INTO ingest_runs(source, game_version, started_at, status) VALUES ('scmdb', '4.10.3', '2026-12-01', 'ok')`)
	got, err := LiveGameVersion(conn)
	if err != nil || got != "5.0.0" {
		t.Fatalf("got %q err=%v want 5.0.0", got, err)
	}
}

func TestCollectStaleFields(t *testing.T) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	facts := []map[string]any{
		{"key": "mass", "game_version": "5.0.0"},
		{"key": "cargo_scu", "game_version": "4.10.3-live.123"},
		{"key": "description", "game_version": "scw-live"},
	}
	prices := map[string]any{
		"buy":  map[string]any{"game_version": "5.0.0", "reported_at": "2026-10-01T00:00:00Z"},
		"sell": map[string]any{"game_version": "4.10.3", "reported_at": "2026-12-17T00:00:00Z"},
	}
	got := CollectStaleFields("5.0.0", facts, prices, now)
	if len(got) != 3 {
		t.Fatalf("got %v (len %d), want 3 entries", got, len(got))
	}
}

func TestRankDocsByFreshness(t *testing.T) {
	conn := openTestDBWithMeta(t, "5.0.0")
	items := []map[string]any{
		{"title": "Alpha 4.8.0", "source": "patch_notes", "game_version": "4.8.0"},
		{"title": "Alpha 4.10.3", "source": "patch_notes", "game_version": "4.10.3"},
		{"title": "Alpha 5.0.0", "source": "patch_notes", "game_version": "5.0.0"},
	}
	ranked := rankDocsByFreshness(conn, items, 3)
	if ranked[0]["game_version"] != "5.0.0" || ranked[1]["game_version"] != "4.10.3" {
		t.Fatalf("unexpected order: %v", ranked)
	}
}
