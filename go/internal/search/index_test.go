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

func TestZHLongNameSubRootAndFuzzyPinyin(t *testing.T) {
	db := testfixture.New(t)

	res, err := db.Exec(`INSERT INTO entities (kind, canonical_name, canonical_key, display_zh, game_version, updated_at) VALUES ('blueprint', 'Skarnov "Raider Camo" Rifle', 'skarnovraidercamorifle', '斯卡诺夫 步枪 “掠夺者迷彩”', '4.10.3', '2026-12-12T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if _, err := db.Exec(`INSERT INTO aliases (entity_id, alias, lang, source) VALUES (?, '斯卡诺夫 步枪 “掠夺者迷彩”', 'zh', 'localization')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO alias_phonetics (entity_id, kind, alias_text, pinyin_full, pinyin_abbr) VALUES (?, 'blueprint', '斯卡诺夫 步枪 “掠夺者迷彩”', 'sikanuofu buqiang “lveduozhemicai”', 'sknf bq ldzmc”')`, id); err != nil {
		t.Fatal(err)
	}

	idx := search.Load(db)

	// 1) n/l fuzzy pinyin + sub-root extraction: "斯卡洛夫怎么造" -> Skarnov
	hits := idx.Resolve("斯卡洛夫怎么造", nil)
	if len(hits) == 0 || hits[0].CanonicalName != `Skarnov "Raider Camo" Rifle` {
		t.Fatalf("expected Skarnov hit for 斯卡洛夫怎么造, got %+v", hits)
	}
	if hits[0].Tier != 3 || hits[0].Source() != "phonetic_fuzzy" {
		t.Fatalf("expected tier=3 phonetic_fuzzy, got tier=%d source=%s", hits[0].Tier, hits[0].Source())
	}

	// 2) exact sub-root inside question: "斯卡诺夫怎么造"
	exactSub := idx.Resolve("斯卡诺夫怎么造", nil)
	if len(exactSub) == 0 || exactSub[0].CanonicalName != `Skarnov "Raider Camo" Rifle` {
		t.Fatalf("expected Skarnov hit for 斯卡诺夫怎么造, got %+v", exactSub)
	}

	// 3) negative case: generic stop root "步枪" must not bind Skarnov
	neg := idx.Resolve("这把步枪怎么样", nil)
	for _, h := range neg {
		if h.EntityID == id {
			t.Fatalf("generic word 步枪 must not match Skarnov: %+v", neg)
		}
	}
}

func TestZHHomophoneAndFuzzyRules(t *testing.T) {
	db := testfixture.New(t)

	// Insert a 3-char entity with zh/z + in/ing confusion potential
	res, err := db.Exec(`INSERT INTO entities (kind, canonical_name, canonical_key, display_zh, game_version, updated_at) VALUES ('ship', 'Starlight Express', 'starlightexpress', '星光快车', '4.10.3', '2026-12-12T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if _, err := db.Exec(`INSERT INTO aliases (entity_id, alias, lang, source) VALUES (?, '星光快车', 'zh', 'localization')`, id); err != nil {
		t.Fatal(err)
	}
	// Two-char entity that should not false-fire on unrelated sentences
	res2, err := db.Exec(`INSERT INTO entities (kind, canonical_name, canonical_key, display_zh, game_version, updated_at) VALUES ('ship', 'Lightning', 'lightning', '雷电', '4.10.3', '2026-12-12T00:00:00Z')`)
	if err != nil {
		t.Fatal(err)
	}
	id2, _ := res2.LastInsertId()
	if _, err := db.Exec(`INSERT INTO aliases (entity_id, alias, lang, source) VALUES (?, '雷电', 'zh', 'localization')`, id2); err != nil {
		t.Fatal(err)
	}

	idx := search.Load(db)

	// -ing / -in + zh/z style fuzzy: "新光快车多少钱" -> 星光快车
	hits := idx.Resolve("新光快车多少钱", nil)
	if len(hits) == 0 || hits[0].EntityID != id {
		t.Fatalf("expected 星光快车 hit for 新光快车多少钱, got %+v", hits)
	}

	// Two-char entity must not match unrelated fuzzy sentence ("类点" has same fuzzy pinyin as "雷电")
	neg := idx.Resolve("这里有一类点位信息", nil)
	for _, h := range neg {
		if h.EntityID == id2 {
			t.Fatalf("two-char entity 雷电 must not fuzzy-match unrelated sentence: %+v", neg)
		}
	}
}

func BenchmarkResolveFuzzyZH(b *testing.B) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	_, _ = db.Exec(`
		CREATE TABLE entities (id INTEGER PRIMARY KEY, kind TEXT, canonical_name TEXT, canonical_key TEXT, display_zh TEXT);
		CREATE TABLE aliases (id INTEGER PRIMARY KEY, entity_id INTEGER, alias TEXT, lang TEXT, source TEXT, is_ambiguous INTEGER DEFAULT 0);
		CREATE TABLE alias_phonetics (entity_id INTEGER, kind TEXT, alias_text TEXT, pinyin_full TEXT, pinyin_abbr TEXT);
		INSERT INTO entities (id, kind, canonical_name, canonical_key, display_zh) VALUES (1, 'blueprint', 'Skarnov "Raider Camo" Rifle', 'skarnovraidercamorifle', '斯卡诺夫 步枪 “掠夺者迷彩”');
		INSERT INTO aliases (entity_id, alias, lang, source) VALUES (1, '斯卡诺夫 步枪 “掠夺者迷彩”', 'zh', 'localization');
	`)
	idx := search.Load(db)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = idx.Resolve("斯卡洛夫怎么造", nil)
	}
}
