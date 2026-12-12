package search

import (
	"database/sql"
	"sort"
	"strings"
	"unicode/utf8"
)

func tableExists(db *sql.DB, name string) bool {
	var n int
	if err := db.QueryRow(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name,
	).Scan(&n); err != nil {
		return false
	}
	return n > 0
}

func (idx *Index) loadEntities(db *sql.DB) {
	rows, err := db.Query(`
		SELECT id, kind, canonical_name, COALESCE(display_zh, ''),
		       COALESCE(canonical_key, '')
		FROM entities
	`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var kind, name, zh, key string
		if err := rows.Scan(&id, &kind, &name, &zh, &key); err != nil {
			return
		}
		idx.entities[id] = Entity{ID: id, Kind: kind, CanonicalName: name, DisplayZH: zh}
		idx.addExact(name, Hit{EntityID: id, Kind: kind, CanonicalName: name, DisplayZH: zh, MatchedAlias: name, MatchedLang: "en"})
		idx.addExact(key, Hit{EntityID: id, Kind: kind, CanonicalName: name, DisplayZH: zh, MatchedAlias: name, MatchedLang: "en"})
		if zh != "" {
			idx.addExact(zh, Hit{EntityID: id, Kind: kind, CanonicalName: name, DisplayZH: zh, MatchedAlias: zh, MatchedLang: "zh"})
		}
	}
}

func (idx *Index) loadAliases(db *sql.DB) {
	rows, err := db.Query(`
		SELECT a.entity_id, a.alias, a.lang, COALESCE(a.is_ambiguous, 0),
		       e.kind, e.canonical_name, COALESCE(e.display_zh, '')
		FROM aliases a JOIN entities e ON e.id = a.entity_id
	`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var alias, lang, kind, name, zh string
		var ambiguous int
		if err := rows.Scan(&id, &alias, &lang, &ambiguous, &kind, &name, &zh); err != nil {
			return
		}
		ent := idx.entities[id]
		ent.Aliases = append(ent.Aliases, Alias{Text: alias, Lang: lang, Ambiguous: ambiguous != 0})
		idx.entities[id] = ent
		idx.addExact(alias, Hit{
			EntityID: id, Kind: kind, CanonicalName: name, DisplayZH: zh,
			MatchedAlias: alias, MatchedLang: lang, Ambiguous: ambiguous != 0,
		})
	}
}

type servingName struct {
	table  string
	kind   string
	name   string
	zh     string
	idCols string
}

func (idx *Index) loadServingNames(db *sql.DB) {
	specs := []servingName{
		{"item_profiles", "item", "canonical_name", "zh_name", "entity_id"},
		{"ship_profiles", "ship", "canonical_name", "zh_name", "entity_id"},
		{"blueprint_profiles", "blueprint", "canonical_name", "zh_name", "entity_id"},
		{"mission_profiles", "mission", "debug_name", "title_zh", "entity_id"},
		{"location_directory", "", "canonical_name", "zh_name", "entity_id"},
	}
	for _, spec := range specs {
		if !tableExists(db, spec.table) {
			continue
		}
		query := "SELECT " + spec.idCols + ", " + spec.name + ", COALESCE(" + spec.zh + ", '')"
		if spec.table == "location_directory" {
			query += ", entity_kind"
		}
		query += " FROM " + spec.table
		rows, err := db.Query(query)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id int64
			var name, zh, extra string
			if spec.table == "location_directory" {
				if err := rows.Scan(&id, &name, &zh, &extra); err != nil {
					rows.Close()
					return
				}
			} else if err := rows.Scan(&id, &name, &zh); err != nil {
				rows.Close()
				return
			}
			ent, ok := idx.entities[id]
			kind := spec.kind
			if spec.table == "location_directory" {
				kind = extra
			} else if ok {
				kind = ent.Kind
			}
			if kind == "" {
				continue
			}
			if !ok {
				ent = Entity{ID: id, Kind: kind, CanonicalName: name, DisplayZH: zh}
				idx.entities[id] = ent
			}
			idx.addExact(name, Hit{EntityID: id, Kind: kind, CanonicalName: ent.CanonicalName, DisplayZH: ent.DisplayZH, MatchedAlias: name, MatchedLang: "en"})
			if zh != "" {
				idx.addExact(zh, Hit{EntityID: id, Kind: kind, CanonicalName: ent.CanonicalName, DisplayZH: ent.DisplayZH, MatchedAlias: zh, MatchedLang: "zh"})
			}
		}
		rows.Close()
	}
	// Mission display titles are separate searchable names.
	if tableExists(db, "mission_profiles") {
		idx.loadMissionTitles(db)
	}
}

func (idx *Index) loadMissionTitles(db *sql.DB) {
	rows, err := db.Query(`SELECT entity_id, title, COALESCE(title_zh, '') FROM mission_profiles`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var title, zh string
		if err := rows.Scan(&id, &title, &zh); err != nil {
			return
		}
		ent, ok := idx.entities[id]
		if !ok {
			continue
		}
		idx.addExact(title, Hit{EntityID: id, Kind: ent.Kind, CanonicalName: ent.CanonicalName, DisplayZH: ent.DisplayZH, MatchedAlias: title, MatchedLang: "en"})
		if zh != "" {
			idx.addExact(zh, Hit{EntityID: id, Kind: ent.Kind, CanonicalName: ent.CanonicalName, DisplayZH: ent.DisplayZH, MatchedAlias: zh, MatchedLang: "zh"})
		}
	}
}

func (idx *Index) loadPhonetics(db *sql.DB) {
	seenHan := map[string]bool{}
	addHanEntry := func(ent Entity, aliasText, full, abbr string, derived bool) {
		key := itoa(ent.ID) + "|" + aliasText
		if seenHan[key] {
			return
		}
		seenHan[key] = true
		entry := phoneticEntry{
			EntityID: ent.ID, Kind: ent.Kind, AliasText: aliasText,
			Full: full, Abbr: abbr,
			CanonicalName: ent.CanonicalName, DisplayZH: ent.DisplayZH,
			Derived: derived,
		}
		enrichPhoneticEntry(&entry)
		idx.phonetic = append(idx.phonetic, entry)
	}

	if tableExists(db, "alias_phonetics") {
		if rows, err := db.Query(`
			SELECT entity_id, kind, alias_text, pinyin_full, pinyin_abbr
			FROM alias_phonetics
		`); err == nil {
			for rows.Next() {
				var entry phoneticEntry
				if err := rows.Scan(&entry.EntityID, &entry.Kind, &entry.AliasText, &entry.Full, &entry.Abbr); err != nil {
					break
				}
				ent, ok := idx.entities[entry.EntityID]
				if !ok {
					continue
				}
				key := itoa(ent.ID) + "|" + entry.AliasText
				seenHan[key] = true
				entry.CanonicalName = ent.CanonicalName
				entry.DisplayZH = ent.DisplayZH
				enrichPhoneticEntry(&entry)
				idx.phonetic = append(idx.phonetic, entry)
			}
			rows.Close()
		}
	}

	// Ensure Chinese DisplayZH / Aliases without alias_phonetics rows still
	// participate in Hanzi edit-distance and runtime pinyin matching.
	for _, ent := range idx.entities {
		if hasHan(ent.DisplayZH) {
			addHanEntry(ent, ent.DisplayZH, "", "", false)
		}
		for _, alias := range ent.Aliases {
			if hasHan(alias.Text) {
				addHanEntry(ent, alias.Text, "", "", false)
			}
		}
	}

	// Extract core sub-roots from long localized Chinese names (e.g.
	// "斯卡诺夫 步枪 “掠夺者迷彩”" -> "斯卡诺夫", "掠夺者迷彩"), suppressing
	// overly generic roots shared by >30 distinct entities.
	type subCandidate struct {
		ent  Entity
		root string
	}
	var candidates []subCandidate
	rootEntityCount := map[string]map[int64]bool{}
	for _, ent := range idx.entities {
		texts := make([]string, 0, 1+len(ent.Aliases))
		if hasHan(ent.DisplayZH) {
			texts = append(texts, ent.DisplayZH)
		}
		for _, a := range ent.Aliases {
			if hasHan(a.Text) {
				texts = append(texts, a.Text)
			}
		}
		for _, txt := range texts {
			for _, root := range SplitZHSubRoots(txt) {
				set := rootEntityCount[root]
				if set == nil {
					set = map[int64]bool{}
					rootEntityCount[root] = set
				}
				if !set[ent.ID] {
					set[ent.ID] = true
					candidates = append(candidates, subCandidate{ent: ent, root: root})
				}
			}
		}
	}
	for _, c := range candidates {
		if len(rootEntityCount[c.root]) > 30 {
			continue
		}
		addHanEntry(c.ent, c.root, "", "", true)
	}

	// Latin edit-distance entries are derived from canonical/alias names so
	// "Carack" -> "Carrack" works even when no Chinese alias is involved.
	seen := map[string]bool{}
	for _, ent := range idx.entities {
		for _, alias := range ent.Aliases {
			idx.addLatinPhonetic(ent, alias.Text, seen)
		}
		idx.addLatinPhonetic(ent, ent.CanonicalName, seen)
	}
	idx.buildPhoneticIndexes()
}

func (idx *Index) buildPhoneticIndexes() {
	for i := range idx.phonetic {
		e := &idx.phonetic[i]
		if e.ExactPY != "" {
			idx.exactPYIndex[e.ExactPY] = append(idx.exactPYIndex[e.ExactPY], i)
		}
		if e.FuzzyPY != "" {
			idx.fuzzyPYIndex[e.FuzzyPY] = append(idx.fuzzyPYIndex[e.FuzzyPY], i)
		}
	}
}

func (idx *Index) addLatinPhonetic(ent Entity, text string, seen map[string]bool) {
	if !isASCIIWord(text) {
		return
	}
	key := strings.ToLower(text)
	if seen[key] {
		return
	}
	seen[key] = true
	idx.phonetic = append(idx.phonetic, phoneticEntry{
		EntityID: ent.ID, Kind: ent.Kind, AliasText: text,
		CanonicalName: ent.CanonicalName, DisplayZH: ent.DisplayZH, Latin: true,
	})
}

func isASCIIWord(text string) bool {
	if len([]rune(text)) < 3 {
		return false
	}
	for _, r := range text {
		if r > 127 || (r != ' ' && r != '-' && r != '_' && r != '\'' && r != '.' && !isLetterDigit(r)) {
			return false
		}
	}
	return true
}

func isLetterDigit(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

func (idx *Index) loadVectors(db *sql.DB) {
	vocab := map[string]VocabEntry{}
	if tableExists(db, "vocab_embeddings") {
		rows, err := db.Query("SELECT token, idf, vec_int8 FROM vocab_embeddings")
		if err == nil {
			for rows.Next() {
				var token string
				var idf float64
				var blob []byte
				if err := rows.Scan(&token, &idf, &blob); err != nil {
					break
				}
				vocab[token] = VocabEntry{Token: token, IDF: idf, Vec: DecodeInt8(blob)}
			}
			rows.Close()
		}
	}
	if tableExists(db, "entity_embeddings") {
		rows, err := db.Query(`SELECT entity_id, kind, dim, scale, vec_int8 FROM entity_embeddings`)
		if err == nil {
			for rows.Next() {
				var ev EntityVector
				var blob []byte
				if err := rows.Scan(&ev.EntityID, &ev.Kind, &ev.Dim, &ev.Scale, &blob); err != nil {
					break
				}
				ev.Vec = DecodeInt8(blob)
				if ev.Dim <= 0 || len(ev.Vec) != ev.Dim {
					continue
				}
				if idx.dim == 0 {
					idx.dim = ev.Dim
				}
				if ev.Dim != idx.dim {
					continue
				}
				idx.vectors = append(idx.vectors, ev)
			}
			rows.Close()
		}
	}
	if idx.dim == 0 {
		idx.dim = 128
	}
	if len(vocab) > 0 {
		idx.encoder = NewEncoder(vocab, idx.dim)
	}
}

func (idx *Index) loadDictionary(db *sql.DB) {
	entries := DefaultDictEntries()
	add := func(kind, value string) {
		value = strings.TrimSpace(value)
		if value != "" {
			entries = append(entries, DictEntry{Kind: kind, Value: value, Canonical: value})
		}
	}
	if tableExists(db, "ship_profiles") {
		rows, err := db.Query(`SELECT DISTINCT COALESCE(manufacturer, '') FROM ship_profiles`)
		if err == nil {
			for rows.Next() {
				var value string
				if rows.Scan(&value) == nil {
					add("manufacturer", value)
				}
			}
			rows.Close()
		}
	}
	if tableExists(db, "item_profiles") {
		rows, err := db.Query(`SELECT DISTINCT COALESCE(manufacturer, '') FROM item_profiles`)
		if err == nil {
			for rows.Next() {
				var value string
				if rows.Scan(&value) == nil {
					add("manufacturer", value)
				}
			}
			rows.Close()
		}
	}
	rows, err := db.Query(`SELECT canonical_name FROM entities WHERE kind = 'faction'`)
	if err == nil {
		for rows.Next() {
			var value string
			if rows.Scan(&value) == nil {
				add("faction", value)
			}
		}
		rows.Close()
	}
	if tableExists(db, "location_directory") {
		rows, err = db.Query(`SELECT canonical_name, COALESCE(zh_name, '') FROM location_directory`)
		if err == nil {
			for rows.Next() {
				var name, zh string
				if rows.Scan(&name, &zh) == nil {
					add("location", name)
					add("location", zh)
				}
			}
			rows.Close()
		}
	}
	idx.dict = NewDictMatcher(entries)
}

type substringEntry struct {
	Key   string
	Hit   Hit
	Runes int
}

func (idx *Index) buildSubstrings() {
	seen := map[string]bool{}
	tokenSeen := map[string]bool{}
	for key, hits := range idx.exact {
		if utf8.RuneCountInString(key) < 2 {
			continue
		}
		for _, hit := range hits {
			dedupe := key + "|" + itoa(hit.EntityID)
			if seen[dedupe] {
				continue
			}
			seen[dedupe] = true
			idx.substring = append(idx.substring, substringEntry{Key: key, Hit: hit, Runes: utf8.RuneCountInString(key)})
			for _, token := range Tokenize(key) {
				tkey := token + "|" + itoa(hit.EntityID)
				if tokenSeen[tkey] {
					continue
				}
				tokenSeen[tkey] = true
				idx.tokenIndex[token] = append(idx.tokenIndex[token], hit.EntityID)
			}
		}
	}
	for _, entry := range idx.phonetic {
		if !entry.Derived || entry.HanRunes < 3 {
			continue
		}
		key := NormalizeName(entry.AliasText)
		if utf8.RuneCountInString(key) < 3 {
			continue
		}
		dedupe := key + "|" + itoa(entry.EntityID)
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		idx.substring = append(idx.substring, substringEntry{
			Key: key,
			Hit: Hit{
				EntityID:      entry.EntityID,
				Kind:          entry.Kind,
				CanonicalName: entry.CanonicalName,
				DisplayZH:     entry.DisplayZH,
				MatchedAlias:  entry.AliasText,
				MatchedLang:   "zh",
			},
			Runes: utf8.RuneCountInString(key),
		})
	}
	sort.SliceStable(idx.substring, func(i, j int) bool {
		return idx.substring[i].Runes > idx.substring[j].Runes
	})
}

func itoa(id int64) string {
	if id == 0 {
		return "0"
	}
	var digits [20]byte
	pos := len(digits)
	for id > 0 {
		pos--
		digits[pos] = byte('0' + id%10)
		id /= 10
	}
	return string(digits[pos:])
}
