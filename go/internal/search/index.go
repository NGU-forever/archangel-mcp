// Package search is the pure-Go, CGO-free in-memory hybrid retrieval engine.
//
// It is loaded once per process from the optional offline-baked tables written
// by tools/offline. Every loader tolerates a missing table, an empty table or a
// legacy schema: the worst case is an empty index that callers treat as "fall
// back to SQL", never a panic and never a failed startup.
package search

import (
	"database/sql"
	"strings"
	"unicode"
)

// Alias is one localized alias of a canonical entity.
type Alias struct {
	Text      string
	Lang      string
	Ambiguous bool
}

// Entity is the in-memory projection of one canonical row.
type Entity struct {
	ID            int64
	Kind          string
	CanonicalName string
	DisplayZH     string
	Aliases       []Alias
}

// Hit is one retrieval candidate. Tier is 1 (exact), 2 (dictionary/token),
// 3 (phonetic/edit distance) or 4 (vector). Source is a stable label surfaced
// in Audit.BoundEntities as match_source.
type Hit struct {
	EntityID      int64
	Kind          string
	CanonicalName string
	DisplayZH     string
	MatchedAlias  string
	MatchedLang   string
	Tier          int
	Score         float64
	Ambiguous     bool
}

// Source maps a tier to the audit-facing match_source label.
func (h Hit) Source() string {
	switch h.Tier {
	case 1:
		return "exact_alias"
	case 2:
		return "dictionary_fuzzy"
	case 3:
		return "phonetic_fuzzy"
	case 4:
		return "vector_fuzzy"
	default:
		return "unknown"
	}
}

// Index is an immutable snapshot of one knowledge DB.
type Index struct {
	entities     map[int64]Entity
	exact        map[string][]Hit
	substring    []substringEntry
	tokenIndex   map[string][]int64
	phonetic     []phoneticEntry
	exactPYIndex map[string][]int
	fuzzyPYIndex map[string][]int
	dict         *DictMatcher
	encoder      *Encoder
	vectors      []EntityVector
	dim          int
	loaded       bool
}

func newIndex() *Index {
	return &Index{
		entities:     map[int64]Entity{},
		exact:        map[string][]Hit{},
		tokenIndex:   map[string][]int64{},
		exactPYIndex: map[string][]int{},
		fuzzyPYIndex: map[string][]int{},
		dict:         NewDictMatcher(nil),
		encoder:      NewEncoder(nil, 128),
		dim:          0,
	}
}

// Load builds an index from db without panicking on missing tables.
func Load(db *sql.DB) *Index {
	idx := newIndex()
	if db == nil {
		return idx
	}
	idx.loadEntities(db)
	idx.loadAliases(db)
	idx.loadUserAliases()
	idx.loadServingNames(db)
	idx.loadPhonetics(db)
	idx.loadVectors(db)
	idx.loadDictionary(db)
	idx.buildSubstrings()
	idx.loaded = true
	return idx
}

// Loaded reports whether the loader completed at least one pass.
func (idx *Index) Loaded() bool { return idx != nil && idx.loaded }

// Size reports entity / phonetic / vector row counts for diagnostics.
func (idx *Index) Size() (entities, phonetics, vectors int) {
	if idx == nil {
		return 0, 0, 0
	}
	return len(idx.entities), len(idx.phonetic), len(idx.vectors)
}

// Dict exposes the dimension matcher for constraint enrichment.
func (idx *Index) Dict() *DictMatcher {
	if idx == nil || idx.dict == nil {
		return NewDictMatcher(nil)
	}
	return idx.dict
}

// Resolve runs the exact hash first and then the fuzzy tiers.
func (idx *Index) Resolve(text string, kinds []string) []Hit {
	if idx == nil {
		return nil
	}
	if hits := idx.ResolveExact(text, kinds); len(hits) > 0 {
		return hits
	}
	return idx.ResolveFuzzy(text, kinds)
}

// ResolveExact is Tier 1: normalized hash over canonical names, display names
// and aliases.
func (idx *Index) ResolveExact(text string, kinds []string) []Hit {
	if idx == nil {
		return nil
	}
	key := NormalizeName(text)
	if key == "" {
		return nil
	}
	rows := idx.exact[key]
	if len(rows) == 0 {
		return nil
	}
	out := make([]Hit, 0, len(rows))
	seen := map[int64]bool{}
	for _, hit := range rows {
		if seen[hit.EntityID] || !kindAllowed(hit.Kind, kinds) {
			continue
		}
		seen[hit.EntityID] = true
		hit.Tier = 1
		hit.Score = 1.0
		out = append(out, hit)
	}
	return out
}

// NormalizeName lowercases and strips separators/punctuation so
// "TDD - Area 18", "tdd area18" and "TDD_Area_18" share one hash key.
func NormalizeName(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func kindAllowed(kind string, kinds []string) bool {
	if len(kinds) == 0 {
		return true
	}
	for _, k := range kinds {
		if strings.EqualFold(strings.TrimSpace(k), kind) {
			return true
		}
	}
	return false
}

// HasEmbeddedExact reports whether text contains any known canonical name or
// alias accepted by the caller predicate, avoiding full-table SQL LIKE scans.
func (idx *Index) HasEmbeddedExact(text string, accept func(string) bool) bool {
	if idx == nil || !idx.loaded {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return false
	}
	for _, entry := range idx.substring {
		for _, candidate := range [2]string{entry.Hit.MatchedAlias, entry.Hit.CanonicalName} {
			if candidate == "" || (accept != nil && !accept(candidate)) {
				continue
			}
			if strings.Contains(lower, strings.ToLower(candidate)) {
				return true
			}
		}
	}
	return false
}

func (idx *Index) addExact(key string, hit Hit) {
	key = NormalizeName(key)
	if key == "" || hit.EntityID == 0 {
		return
	}
	idx.exact[key] = append(idx.exact[key], hit)
}
