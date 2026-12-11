package overlay_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/orchestrate"
	"github.com/frankxiong/sc-search/internal/overlay"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func overlayTestDB(t *testing.T) *sql.DB {
	t.Helper()
	t.Setenv("SC_SEARCH_USER_ALIASES", filepath.Join(t.TempDir(), "no-aliases.json"))
	conn := testfixture.NewWithOptions(t, testfixture.Options{UEXGameVersion: testfixture.StaleUEXVersion})
	if _, err := conn.Exec(`
		UPDATE prices SET price = 6200
		WHERE side = 'sell' AND source = 'uex'
		  AND commodity_entity_id = (SELECT id FROM entities WHERE kind = 'commodity' AND canonical_name = 'Gold')
	`); err != nil {
		t.Fatal(err)
	}
	return conn
}

func canonicalKey(t *testing.T, conn *sql.DB, kind, name string) string {
	t.Helper()
	var key string
	if err := conn.QueryRow(`SELECT canonical_key FROM entities WHERE kind = ? AND canonical_name = ? LIMIT 1`, kind, name).Scan(&key); err != nil {
		t.Fatal(err)
	}
	return key
}

func writeOverlay(t *testing.T, ov *overlay.MarketOverlay) string {
	t.Helper()
	data, _, err := overlay.MarshalOverlay(ov)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, overlay.OverlayFileName)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SC_SEARCH_OVERLAY", path)
	overlay.ResetCache()
	t.Cleanup(overlay.ResetCache)
	return path
}

func freshOverlay(t *testing.T, conn *sql.DB) *overlay.MarketOverlay {
	t.Helper()
	gold := canonicalKey(t, conn, "commodity", "Gold")
	area := canonicalKey(t, conn, "terminal", "Area 18 TDD")
	return &overlay.MarketOverlay{
		SchemaVersion: overlay.SchemaVersion,
		Source:        "uex",
		GameVersion:   testfixture.FreshUEXVersion,
		GeneratedAt:   time.Now().Add(time.Minute).UTC().Truncate(time.Second).Format(time.RFC3339),
		CommodityPrices: []overlay.PriceQuote{
			{ItemKey: gold, TerminalKey: area, Side: "sell", Price: 7850, SCU: 1200},
			{ItemKey: gold, TerminalKey: area, Side: "buy", Price: 7100, SCU: 500},
		},
	}
}

func TestOverlayHotMountFreshnessAndBlueprint(t *testing.T) {
	conn := overlayTestDB(t)
	writeOverlay(t, freshOverlay(t, conn))

	rows, err := query.BestPrices(conn, "黄金", "sell", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0]["price"] != 7850.0 {
		t.Fatalf("best sell rows=%#v want overlay 7850", rows)
	}
	if rows[0]["game_version"] != testfixture.FreshUEXVersion {
		t.Fatalf("overlay row version=%v", rows[0]["game_version"])
	}
	meta := query.AttachFreshness(conn, query.MetaFromRows(rows))
	if meta["stale"] != false || meta["overlay"] != true {
		t.Fatalf("freshness meta=%#v want stale=false overlay=true", meta)
	}

	terminalRows, err := query.TerminalPrices(conn, "Area 18 TDD", "sell")
	if err != nil {
		t.Fatal(err)
	}
	terminalHit := false
	for _, row := range terminalRows {
		if row["commodity"] == "Gold" && row["price"] == 7850.0 {
			terminalHit = true
		}
	}
	if !terminalHit {
		t.Fatalf("terminal overlay rows=%#v", terminalRows)
	}

	runs, err := query.DataFreshness(conn, "uex")
	if err != nil {
		t.Fatal(err)
	}
	annotated, freshnessMeta := query.AnnotateFreshnessRows(conn, runs)
	if len(annotated) == 0 || annotated[0]["overlay"] != true || annotated[0]["stale"] != false {
		t.Fatalf("annotated freshness=%#v meta=%#v", annotated, freshnessMeta)
	}

	answer, err := query.AnswerQuestion(conn, "黄金在哪卖贵", "brief", "")
	if err != nil {
		t.Fatal(err)
	}
	evidence, _ := answer["evidence"].(map[string]any)
	prices, _ := evidence["prices"].([]map[string]any)
	if len(prices) == 0 || prices[0]["price"] != 7850.0 {
		t.Fatalf("answer evidence prices=%#v", evidence["prices"])
	}
	evMeta, _ := evidence["meta"].(map[string]any)
	if evMeta["stale"] == true {
		t.Fatalf("overlay answer must not be stale: %#v", evMeta)
	}

	// Blueprint material costs must read the overlay buy price without
	// rewriting the base SQLite file.
	if _, err := ingest.SyncScwBlueprints(conn, []map[string]any{{
		"uuid": "bp-overlay", "output_name": "Overlay Test Rig", "craft_time_seconds": 60.0,
		"ingredients": []any{map[string]any{"name": "Gold", "kind": "resource", "quantity_scu": 2.0}},
	}}); err != nil {
		t.Fatal(err)
	}
	chain, err := query.BlueprintChain(conn, "Overlay Test Rig")
	if err != nil {
		t.Fatal(err)
	}
	if chain == nil {
		t.Fatal("blueprint chain nil")
	}
	mats, _ := chain["materials"].([]map[string]any)
	if len(mats) != 1 || mats[0]["best_buy_price"] != 7100.0 {
		t.Fatalf("blueprint materials=%#v want overlay buy 7100", mats)
	}
	summary, _ := chain["cost_summary"].(map[string]any)
	if summary["estimated_min_cost"] != 14200.0 || summary["stale"] == true {
		t.Fatalf("cost summary=%#v want 14200 fresh", summary)
	}
}

func TestOverlayInactiveWhenOlderThanBaseIsDiscarded(t *testing.T) {
	conn := overlayTestDB(t)
	ov := freshOverlay(t, conn)
	ov.GeneratedAt = time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	writeOverlay(t, ov)

	rows, err := query.BestPrices(conn, "Gold", "sell", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0]["price"] != 6200.0 {
		t.Fatalf("stale overlay must not mount: %#v", rows)
	}
	meta := query.AttachFreshness(conn, query.MetaFromRows(rows))
	if meta["stale"] != true || meta["overlay"] == true {
		t.Fatalf("meta=%#v want base stale=true without overlay", meta)
	}
}

func TestOverlayDeleteFallsBackToBase(t *testing.T) {
	conn := overlayTestDB(t)
	path := writeOverlay(t, freshOverlay(t, conn))
	if rows, err := query.BestPrices(conn, "Gold", "sell", "", 10); err != nil || len(rows) == 0 || rows[0]["price"] != 7850.0 {
		t.Fatalf("overlay rows=%#v err=%v", rows, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	overlay.ResetCache()
	rows, err := query.BestPrices(conn, "Gold", "sell", "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 || rows[0]["price"] != 6200.0 {
		t.Fatalf("after delete rows=%#v want base 6200", rows)
	}
}

func TestAskConsumesOverlayFreshness(t *testing.T) {
	conn := overlayTestDB(t)
	writeOverlay(t, freshOverlay(t, conn))
	res := orchestrate.NewEngine(conn).Ask(context.Background(), orchestrate.AskInput{
		Question: "黄金哪里卖最贵", TraceLevel: "none",
	})
	if !res.OK || res.Audit == nil {
		t.Fatalf("ask failed: ok=%v status=%s err=%+v", res.OK, res.Status, res.Error)
	}
	if res.Audit.FreshnessGate.Stale {
		t.Fatalf("freshness_gate=%+v want stale=false after overlay mount", res.Audit.FreshnessGate)
	}
	if !strings.Contains(res.AnswerDraft, "7850") {
		t.Fatalf("answer draft must quote overlay price: %s", res.AnswerDraft)
	}
}

func TestOverlayShipPurchaseOverridesProfiles(t *testing.T) {
	conn := overlayTestDB(t)
	var carrackID int64
	if err := conn.QueryRow(`SELECT id FROM entities WHERE kind = 'ship' AND canonical_name = 'Anvil Carrack' LIMIT 1`).Scan(&carrackID); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`
		INSERT INTO ship_profiles (entity_id, canonical_name, manufacturer, cargo_scu, min_buy_price)
		VALUES (?, 'Anvil Carrack', 'Anvil Aerospace', 456, NULL)
	`, carrackID); err != nil {
		t.Fatal(err)
	}
	ov := freshOverlay(t, conn)
	ov.ShipPurchases = []overlay.VehicleQuote{{
		ShipKey:     canonicalKey(t, conn, "ship", "Anvil Carrack"),
		TerminalKey: canonicalKey(t, conn, "terminal", "Area 18 TDD"),
		Price:       25000000,
	}}
	writeOverlay(t, ov)

	maxPrice := 30000000.0
	rows, err := query.FilterEntities(conn, query.FilterEntitiesParams{
		Kind: "ship", BuyableOnly: true, MaxPrice: &maxPrice,
		SortBy: "min_buy_price", Limit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["canonical_name"] != "Anvil Carrack" {
		t.Fatalf("overlay ship rows=%#v", rows)
	}
	if rows[0]["min_buy_price"] != 25000000.0 || rows[0]["min_buy_terminal"] != "Area 18 TDD" {
		t.Fatalf("overlay ship profile=%#v", rows[0])
	}
}

func TestOverlayExportWritesManifestAndPackage(t *testing.T) {
	conn := overlayTestDB(t)
	out := t.TempDir()
	manifest, err := overlay.Export(conn, overlay.ExportOptions{OutDir: out, BaseURL: "https://example.invalid/overlay"})
	if err != nil {
		t.Fatal(err)
	}
	if manifest.RowCount == 0 || manifest.SHA256 == "" || !strings.HasSuffix(manifest.URL, "/market_overlay.json.gz") {
		t.Fatalf("manifest=%#v", manifest)
	}
	raw, err := os.ReadFile(filepath.Join(out, overlay.OverlayFileName))
	if err != nil {
		t.Fatal(err)
	}
	if overlay.SHA256Hex(raw) != manifest.SHA256 {
		t.Fatal("exported gzip sha mismatch")
	}
	ov, err := overlay.UnmarshalOverlay(raw)
	if err != nil {
		t.Fatal(err)
	}
	gold := canonicalKey(t, conn, "commodity", "Gold")
	found := false
	for _, q := range ov.CommodityPrices {
		if q.ItemKey == gold && q.Side == "sell" {
			found = true
		}
	}
	if !found {
		t.Fatalf("export missing Gold sell quote: %#v", ov.CommodityPrices)
	}
	if _, err := os.Stat(filepath.Join(out, overlay.ManifestFileName)); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateInstallsVerifiesAndRejectsBadPackages(t *testing.T) {
	ov := &overlay.MarketOverlay{
		SchemaVersion: overlay.SchemaVersion, Source: "uex",
		GameVersion: testfixture.FreshUEXVersion,
		GeneratedAt: time.Now().UTC().Truncate(time.Second).Format(time.RFC3339),
		CommodityPrices: []overlay.PriceQuote{{
			ItemKey: "gold", TerminalKey: "area18tdd", Side: "sell", Price: 7850,
		}},
	}
	good, goodSHA, err := overlay.MarshalOverlay(ov)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := append([]byte(nil), good...)
	copy(corrupt[10:], []byte("not-gzip!!"))

	state := struct {
		manifest []byte
		body     []byte
	}{}
	writeManifest := func(sha string, body []byte) {
		state.body = body
		manifest, _ := json.Marshal(map[string]any{
			"schema_version": overlay.SchemaVersion,
			"game_version":   testfixture.FreshUEXVersion,
			"generated_at":   ov.GeneratedAt,
			"row_count":      ov.RowCount(),
			"sha256":         sha,
			"url":            "pkg",
		})
		state.manifest = manifest
	}
	writeManifest(goodSHA, good)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write(state.manifest)
		case "/pkg":
			_, _ = w.Write(state.body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dataDir := t.TempDir()
	res, err := overlay.Update(overlay.UpdateOptions{ManifestURL: srv.URL, DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "updated" || res.RowCount != 1 {
		t.Fatalf("update result=%#v", res)
	}
	installed, err := os.ReadFile(filepath.Join(dataDir, overlay.OverlayFileName))
	if err != nil {
		t.Fatal(err)
	}
	if overlay.SHA256Hex(installed) != goodSHA {
		t.Fatal("installed bytes changed")
	}

	again, err := overlay.Update(overlay.UpdateOptions{ManifestURL: srv.URL, DataDir: dataDir})
	if err != nil || again.Status != "up-to-date" {
		t.Fatalf("second update=%#v err=%v", again, err)
	}

	// Digest mismatch: reject without touching the installed package.
	writeManifest(strings.Repeat("0", 64), good)
	if _, err := overlay.Update(overlay.UpdateOptions{ManifestURL: srv.URL, DataDir: dataDir}); err == nil {
		t.Fatal("sha mismatch must be rejected")
	}
	if after, _ := os.ReadFile(filepath.Join(dataDir, overlay.OverlayFileName)); string(after) != string(installed) {
		t.Fatal("rejected digest must leave original intact")
	}

	// Gzip corruption with a matching digest: reject at decode time.
	writeManifest(overlay.SHA256Hex(corrupt), corrupt)
	if _, err := overlay.Update(overlay.UpdateOptions{ManifestURL: srv.URL, DataDir: dataDir}); err == nil {
		t.Fatal("corrupt gzip must be rejected")
	}
	if after, _ := os.ReadFile(filepath.Join(dataDir, overlay.OverlayFileName)); string(after) != string(installed) {
		t.Fatal("corrupt package must leave original intact")
	}
}
