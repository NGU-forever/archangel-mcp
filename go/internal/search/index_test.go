package search_test

import (
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/frankxiong/sc-search/internal/search"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func entityID(t *testing.T, db *sql.DB, kind, name string) int64 {
	t.Helper()
	var id int64
	if err := db.QueryRow(
		"SELECT id FROM entities WHERE kind = ? AND canonical_name = ? LIMIT 1", kind, name,
	).Scan(&id); err != nil {
		t.Fatalf("entity %s/%s: %v", kind, name, err)
	}
	return id
}

func TestIndexExactAliasAndKindFilter(t *testing.T) {
	sqlDB := testfixture.New(t)
	idx := search.Load(sqlDB)
	if !idx.Loaded() {
		t.Fatal("index not loaded")
	}
	hits := idx.Resolve("卡拉克", nil)
	if len(hits) == 0 || hits[0].CanonicalName != "Anvil Carrack" || hits[0].Tier != 1 {
		t.Fatalf("unexpected exact hits: %+v", hits)
	}
	hits = idx.ResolveExact("卡拉克", []string{"commodity"})
	if len(hits) != 0 {
		t.Fatalf("kind filter leaked: %+v", hits)
	}
}

func TestIndexPhoneticChineseTypoAndLatinTypo(t *testing.T) {
	sqlDB := testfixture.New(t)
	carrack := entityID(t, sqlDB, "ship", "Anvil Carrack")
	if _, err := sqlDB.Exec(
		"INSERT INTO alias_phonetics (entity_id, kind, alias_text, pinyin_full, pinyin_abbr) VALUES (?, 'ship', '卡拉克', 'kalake', 'klk')",
		carrack,
	); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		"INSERT INTO aliases (entity_id, alias, lang, source) VALUES (?, 'Carrack', 'en', 'test')",
		carrack,
	); err != nil {
		t.Fatal(err)
	}
	idx := search.Load(sqlDB)

	cases := []struct {
		query string
		tier  int
	}{
		{"卡拉客能装多少货", 3},
		{"kalake", 3},
		{"Carack", 3},
	}
	for _, c := range cases {
		hits := idx.Resolve(c.query, []string{"ship"})
		if len(hits) == 0 {
			t.Fatalf("%q: no hit", c.query)
		}
		if hits[0].CanonicalName != "Anvil Carrack" || hits[0].Tier != c.tier {
			t.Fatalf("%q: got %+v want Anvil Carrack tier %d", c.query, hits[0], c.tier)
		}
		if hits[0].Source() != "phonetic_fuzzy" {
			t.Fatalf("%q: match_source=%q", c.query, hits[0].Source())
		}
	}
}

func TestIndexVectorTierAndThreshold(t *testing.T) {
	sqlDB := testfixture.New(t)
	// No matching alias: only the vector tier can bind this entity.
	if _, err := sqlDB.Exec(
		"INSERT INTO entities (kind, canonical_key, canonical_name, display_zh, game_version, updated_at) VALUES ('location', 'crusader', 'Crusader', '', 'test', '2026-01-01')",
	); err != nil {
		t.Fatal(err)
	}
	locID := entityID(t, sqlDB, "location", "Crusader")
	vec := []byte{100, 0, 0, 0, 0, 0, 0, 0}
	if _, err := sqlDB.Exec(
		"INSERT INTO entity_embeddings (entity_id, kind, model_id, dim, scale, vec_int8) VALUES (?, 'location', 'test', 8, 1.0, ?)",
		locID, vec,
	); err != nil {
		t.Fatal(err)
	}
	for _, token := range search.Tokenize("十字军卫星") {
		if _, err := sqlDB.Exec(
			"INSERT OR REPLACE INTO vocab_embeddings (token, idf, vec_int8) VALUES (?, 1.0, ?)",
			token, vec,
		); err != nil {
			t.Fatal(err)
		}
	}
	idx := search.Load(sqlDB)
	hits := idx.Resolve("十字军卫星", nil)
	if len(hits) == 0 {
		t.Fatal("vector tier returned no hit")
	}
	if hits[0].CanonicalName != "Crusader" || hits[0].Tier != 4 {
		t.Fatalf("unexpected vector hit: %+v", hits[0])
	}
	if hits[0].Source() != "vector_fuzzy" {
		t.Fatalf("source=%q", hits[0].Source())
	}
	// An unrelated query must stay below the anti-hallucination threshold.
	if hits := idx.Resolve("完全无关的问题", []string{"location"}); len(hits) > 0 && hits[0].CanonicalName == "Crusader" {
		t.Fatalf("below-threshold vector bound: %+v", hits)
	}
}

func TestDictMatcherDimensionsAndBoundaries(t *testing.T) {
	matcher := search.NewDictMatcher(search.DefaultDictEntries())
	matches := matcher.MatchUnique("Mirai 的船，十字军星附近，斯坦顿")
	manufacturers := map[string]bool{}
	system := ""
	for _, match := range matches {
		switch match.Kind {
		case "manufacturer":
			manufacturers[match.Value] = true
		case "system":
			system = match.Value
		}
	}
	if !manufacturers["Mirai"] {
		t.Fatalf("Mirai not matched: %+v", matches)
	}
	if system != "斯坦顿" && system != "stanton" {
		t.Fatalf("system not matched: %+v", matches)
	}
	// ASCII boundary: "originated" must not match the Origin manufacturer.
	for _, match := range matcher.Match("originated gameplay") {
		if match.Value == "Origin" {
			t.Fatalf("boundary leak: %+v", match)
		}
	}
}

func TestIndexDegradesOnBareLegacySchema(t *testing.T) {
	raw, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(`
		CREATE TABLE entities (
		  id INTEGER PRIMARY KEY, kind TEXT NOT NULL, canonical_key TEXT DEFAULT '',
		  canonical_name TEXT NOT NULL, display_zh TEXT, game_version TEXT, updated_at TEXT
		);
		CREATE TABLE aliases (
		  id INTEGER PRIMARY KEY, entity_id INTEGER, alias TEXT, lang TEXT,
		  source TEXT, is_ambiguous INTEGER DEFAULT 0
		);
		INSERT INTO entities (id, kind, canonical_key, canonical_name, display_zh, game_version, updated_at)
		VALUES (1, 'ship', 'carrack', 'Anvil Carrack', '卡拉克', 'test', 'now');
		INSERT INTO aliases (entity_id, alias, lang, source) VALUES (1, '卡拉克', 'zh', 'test');
	`); err != nil {
		t.Fatal(err)
	}
	idx := search.Load(raw)
	if !idx.Loaded() {
		t.Fatal("legacy index must still load")
	}
	hits := idx.Resolve("卡拉克", nil)
	if len(hits) == 0 || hits[0].CanonicalName != "Anvil Carrack" {
		t.Fatalf("legacy exact resolution failed: %+v", hits)
	}
	if got := idx.Resolve("zzz_unknown_entity", nil); len(got) != 0 {
		t.Fatalf("unknown entity must stay unbound without baked tables: %+v", got)
	}
}

func TestDamerauLevenshtein(t *testing.T) {
	cases := []struct {
		a, b string
		max  int
		want int
	}{
		{"kalake", "kalake", 1, 0},
		{"卡拉客", "卡拉克", 1, 1},
		{"carack", "carrack", 1, 1},
		{"abc", "abcd", 1, 1},
		{"abc", "xyz", 1, 2},
		{"ab", "ba", 1, 1},
	}
	for _, c := range cases {
		if got := search.DamerauLevenshtein(c.a, c.b, c.max); got != c.want {
			t.Errorf("distance(%q,%q)=%d want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestHashTokenVectorPythonParity(t *testing.T) {
	want := []int8{-83, -45, -34, -119, -95, 67, -82, 127}
	got := search.HashTokenVector("卡拉克", 8)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("hash parity mismatch at %d: got %v want %v", i, got, want)
		}
	}
}
