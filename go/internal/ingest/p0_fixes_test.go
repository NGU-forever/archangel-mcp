package ingest

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetchUexLiveVersion(t *testing.T) {
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/2.0/game_versions" {
				return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(`{}`)), Header: http.Header{}}, nil
			}
			body := `{"status":"ok","http_code":200,"data":{"live":"4.10.3","ptu":"5.0.0"}}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
		}),
	}

	got := fetchUexLiveVersion(client, "https://api.uexcorp.space/2.0", "tok")
	if got != "4.10.3" {
		t.Fatalf("got %q, want 4.10.3", got)
	}
}

func TestPickGameVersionHighestSemver(t *testing.T) {
	got := pickGameVersion(
		[]map[string]any{
			{"name": "Admin - ARC-L1", "game_version": "3.24.2"},
			{"name": "New Terminal", "game_version": "4.2"},
			{"name": "No Ver"},
		},
		[]map[string]any{
			{"name": "100i", "game_version": "4.10.3"},
			{"name": "Old", "game_version": "3.22.0b"},
		},
	)
	if got != "4.10.3" {
		t.Fatalf("got %q, want 4.10.3", got)
	}
	if fb := pickGameVersion([]map[string]any{{"game_version": "custom-tag"}}); fb != "custom-tag" {
		t.Fatalf("fallback got %q, want custom-tag", fb)
	}
}

func TestFormatUexTimestamp(t *testing.T) {
	cases := []struct {
		name string
		vals []any
		want string
	}{
		{"float64 unix", []any{float64(1797553770), float64(1700000000)}, "2026-12-18T00:29:30Z"},
		{"int64 fallback to second", []any{float64(0), int64(1703514825)}, "2023-12-25T14:33:45Z"},
		{"millis unix", []any{int64(1797553770000)}, "2026-12-18T00:29:30Z"},
		{"numeric string", []any{"1797553770"}, "2026-12-18T00:29:30Z"},
		{"json.Number", []any{json.Number("1797553770")}, "2026-12-18T00:29:30Z"},
		{"rfc3339 passthrough", []any{"2026-12-18T00:00:00Z"}, "2026-12-18T00:00:00Z"},
		{"empty", []any{nil, "", "0", 0}, ""},
	}
	for _, tc := range cases {
		if got := formatUexTimestamp(tc.vals...); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSyncUexPayloadRecordsReportedAt(t *testing.T) {
	dir := t.TempDir()
	conn, err := Open(filepath.Join(dir, "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	_, err = SyncUexPayload(conn, UexPayload{
		GameVersion: "4.10.3",
		Terminals:   []map[string]any{{"id": 1.0, "name": "Admin - ARC-L1", "game_version": "3.24.2"}},
		Commodities: []map[string]any{{"id": 10.0, "name": "Gold"}},
		Prices: []map[string]any{{
			"id_commodity":  10.0,
			"id_terminal":   1.0,
			"price_buy":     100.0,
			"date_modified": float64(1797553770),
			"date_added":    float64(1703514825),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var gv, reported string
	if err := conn.QueryRow(`SELECT game_version, reported_at FROM prices WHERE source='uex'`).Scan(&gv, &reported); err != nil {
		t.Fatal(err)
	}
	if gv != "4.10.3" || reported != "2026-12-18T00:29:30Z" {
		t.Fatalf("got gv=%q reported=%q", gv, reported)
	}
}

func TestApplyScwBlueprintsClearsStaging(t *testing.T) {
	dir := t.TempDir()
	conn, err := Open(filepath.Join(dir, "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	runID, err := StartRun(conn, scwBPSource, scwBPGameVersion)
	if err != nil {
		t.Fatal(err)
	}
	bp1 := []map[string]any{{
		"uuid":               "bp-1",
		"output_name":        "Test Rifle",
		"craft_time_seconds": 60.0,
		"ingredients":        []any{map[string]any{"name": "Iron", "kind": "resource", "quantity": 2.0}},
	}}
	if _, err := ApplyScwBlueprints(conn, bp1, runID); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyScwBlueprints(conn, bp1, runID); err != nil {
		t.Fatal(err)
	}
	var sf, sr int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM src_facts WHERE source = ?`, scwBPSource).Scan(&sf)
	_ = conn.QueryRow(`SELECT COUNT(*) FROM src_relations WHERE source = ?`, scwBPSource).Scan(&sr)
	if sf != 1 || sr != 1 {
		t.Fatalf("expected 1 staged fact & 1 staged relation after repeat sync, got sf=%d sr=%d", sf, sr)
	}
}

func TestStageEntityRefUsesOwnGameVersionAndDedupesFacts(t *testing.T) {
	dir := t.TempDir()
	conn, err := Open(filepath.Join(dir, "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	id, err := UpsertEntity(conn, "item", "FR-76", "4.10.3-LIVE.13165946", "fr-76", "uuid-fr76")
	if err != nil {
		t.Fatal(err)
	}
	if err := UpsertFact(conn, id, "size", "scw_items", "4.10.3-LIVE.13165946", nil, "2", nil, ""); err != nil {
		t.Fatal(err)
	}
	if err := UpsertFact(conn, id, "size", "scw_items", "4.10.3-LIVE.13165946", nil, "2", nil, ""); err != nil {
		t.Fatal(err)
	}
	// Alias staged without version first, then fact staged with uex's own version.
	if err := UpsertAlias(conn, id, "FR-76", "en", "uex"); err != nil {
		t.Fatal(err)
	}
	if err := UpsertFact(conn, id, "price_hint", "uex", "4.10.3", nil, "100", nil, ""); err != nil {
		t.Fatal(err)
	}
	var uexGV string
	if err := conn.QueryRow(`SELECT game_version FROM src_entities WHERE source='uex' AND kind='item'`).Scan(&uexGV); err != nil {
		t.Fatal(err)
	}
	if uexGV != "4.10.3" {
		t.Fatalf("uex staged game_version=%q, want 4.10.3", uexGV)
	}
	var scwFactCount int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM src_facts WHERE source='scw_items' AND key='size'`).Scan(&scwFactCount)
	if scwFactCount != 1 {
		t.Fatalf("expected 1 staged fact for scw_items/size, got %d", scwFactCount)
	}
}

func TestClearSourceFactsRelationsDropsPriorVersion(t *testing.T) {
	dir := t.TempDir()
	conn, err := Open(filepath.Join(dir, "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	a, _ := UpsertEntity(conn, "ship", "Gladius", "4.10.3", "", "")
	b, _ := UpsertEntity(conn, "location", "Stanton", "4.10.3", "", "")
	_ = UpsertFact(conn, a, "mass", "scmdb", "4.10.3", nil, "", nil, "kg")
	_ = InsertRelation(conn, a, b, "located_in", "scmdb", "4.10.3", nil, "")
	if err := ClearSourceFactsRelations(conn, "scmdb", "5.0.0"); err != nil {
		t.Fatal(err)
	}
	var fc, rc int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM facts WHERE source='scmdb'`).Scan(&fc)
	_ = conn.QueryRow(`SELECT COUNT(*) FROM relations WHERE source='scmdb'`).Scan(&rc)
	if fc != 0 || rc != 0 {
		t.Fatalf("expected prior version rows cleared, got facts=%d relations=%d", fc, rc)
	}
}

func TestMigrateDropsLegacyUUIDAndRedundantPriceIndex(t *testing.T) {
	dir := t.TempDir()
	conn, err := Open(filepath.Join(dir, "t.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	// Simulate legacy DB with game_version in idx_entities_uuid and redundant price index.
	if _, err := conn.Exec(`
		DROP INDEX idx_entities_uuid;
		CREATE UNIQUE INDEX idx_entities_uuid ON entities(kind, uuid, game_version) WHERE uuid IS NOT NULL AND uuid != '';
		CREATE INDEX idx_prices_commodity_side ON prices(commodity_entity_id, side);
	`); err != nil {
		t.Fatal(err)
	}
	if err := InitDB(conn); err != nil {
		t.Fatal(err)
	}
	var idxSQL string
	if err := conn.QueryRow(`SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_entities_uuid'`).Scan(&idxSQL); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(idxSQL), "game_version") {
		t.Fatalf("idx_entities_uuid still contains game_version: %s", idxSQL)
	}
	var redundant int
	_ = conn.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_prices_commodity_side'`).Scan(&redundant)
	if redundant != 0 {
		t.Fatalf("expected idx_prices_commodity_side to be dropped")
	}
}
