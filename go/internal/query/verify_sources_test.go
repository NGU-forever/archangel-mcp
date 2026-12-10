package query_test

import (
	"path/filepath"
	"testing"

	"github.com/frankxiong/sc-search/internal/ingest"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestVerifySourcesForDomainPriority(t *testing.T) {
	sqlDB := testfixture.New(t)
	rows := []struct {
		domain, site, url string
		live, priority    int
	}{
		{"trade", "UEX Corp", "https://uexcorp.space", 1, 10},
		{"trade", "SC Trade Tools", "https://sc-trade.tools", 1, 20},
		{"general", "RSI", "https://robertsspaceindustries.com", 0, 600},
		{"loadout", "Erkul Browse", "https://erkul.games/browse", 1, 10},
		{"mining", "Regolith", "https://regolith.rocks", 1, 10},
		{"mission", "Subliminal.gg", "https://subliminal.gg/missions/x", 1, 10},
		{"blueprint", "SCMDB", "https://scmdb.net", 1, 10},
	}
	for _, r := range rows {
		if _, err := sqlDB.Exec(`
			INSERT INTO verify_sources
			  (domain, site_name, url, usage_note, requires_live_check, priority)
			VALUES (?, ?, ?, '', ?, ?)
		`, r.domain, r.site, r.url, r.live, r.priority); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct{ domain, wantFirst string }{
		{"trade", "https://uexcorp.space"},
		{"mission", "https://subliminal.gg/missions/x"},
		{"loadout", "https://erkul.games/browse"},
		{"mining", "https://regolith.rocks"},
		{"blueprint", "https://scmdb.net"},
		{"trade_route", "https://uexcorp.space"},
	}
	for _, tc := range cases {
		got, err := query.VerifySourcesFor(sqlDB, tc.domain, 5)
		if err != nil {
			t.Fatalf("%s: %v", tc.domain, err)
		}
		if len(got) == 0 || got[0]["url"] != tc.wantFirst {
			t.Fatalf("%s first=%v want %s", tc.domain, got, tc.wantFirst)
		}
	}
	trade, err := query.VerifySourcesFor(sqlDB, "trade", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(trade) != 3 {
		t.Fatalf("trade rows=%d want domain(2)+general(1): %#v", len(trade), trade)
	}
	if trade[2]["url"] != "https://robertsspaceindustries.com" {
		t.Fatalf("general fallback should come after domain rows: %#v", trade)
	}
	if trade[0]["requires_live_check"] != "true" {
		t.Fatalf("requires_live_check=%q", trade[0]["requires_live_check"])
	}
}

func TestVerifySourcesForFallsBackToGuides(t *testing.T) {
	sqlDB := testfixture.New(t) // verify_sources is empty
	query.SetGuidesRoot(testfixture.Root(t))

	got, err := query.VerifySourcesFor(sqlDB, "loadout", 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 {
		t.Fatal("expected community_guides fallback for empty verify_sources")
	}
	if got[0]["url"] != "https://erkul.games/browse" {
		t.Fatalf("fallback url=%q", got[0]["url"])
	}
	if got[0]["source"] != "community_guides" {
		t.Fatalf("fallback source=%q", got[0]["source"])
	}
}

func TestVerifySourcesForMissingTableDegrades(t *testing.T) {
	query.SetGuidesRoot(t.TempDir())
	sqlDB, err := ingest.Open(filepath.Join(t.TempDir(), "bare.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()

	got, err := query.VerifySourcesFor(sqlDB, "trade", 3)
	if err != nil {
		t.Fatalf("missing verify_sources must degrade, got %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected no rows without schema/guides, got %#v", got)
	}
}
