package search

import (
	"sort"
	"strings"
)

// ResolveFuzzy runs Tier 2 -> Tier 3 -> Tier 4 and returns the first non-empty
// tier. Callers that need all tiers can call the tier methods directly.
func (idx *Index) ResolveFuzzy(text string, kinds []string) []Hit {
	if idx == nil || strings.TrimSpace(text) == "" {
		return nil
	}
	if hits := idx.matchDictionary(text, kinds); len(hits) > 0 {
		return hits
	}
	if hits := idx.matchPhonetic(text, kinds); len(hits) > 0 {
		return hits
	}
	return idx.matchVector(text, kinds)
}

// matchDictionary is Tier 2: normalized substring matching plus token coverage
// over canonical names/aliases. It replaces hard-coded regexes for producers.
func (idx *Index) matchDictionary(text string, kinds []string) []Hit {
	nq := NormalizeName(text)
	if len([]rune(nq)) < 2 {
		return nil
	}
	best := map[int64]Hit{}
	add := func(hit Hit, score float64) {
		if !kindAllowed(hit.Kind, kinds) {
			return
		}
		hit.Tier = 2
		hit.Score = score
		current, ok := best[hit.EntityID]
		if !ok || score > current.Score {
			best[hit.EntityID] = hit
		}
	}
	for _, entry := range idx.substring {
		switch {
		case entry.Runes >= 4 && strings.Contains(nq, entry.Key):
			add(entry.Hit, 0.90)
		case len([]rune(nq)) >= 4 && !isNumericOnly(nq) && strings.Contains(entry.Key, nq):
			add(entry.Hit, 0.85)
		}
	}
	tokens := meaningfulOverlapTokens(Tokenize(text))
	if len(tokens) > 0 {
		counts := map[int64]int{}
		for _, token := range tokens {
			for _, id := range idx.tokenIndex[token] {
				counts[id]++
			}
		}
		for id, shared := range counts {
			ent, ok := idx.entities[id]
			if !ok {
				continue
			}
			score := 0.55 + 0.40*float64(shared)/float64(len(tokens))
			if score < 0.72 {
				continue
			}
			add(Hit{EntityID: id, Kind: ent.Kind, CanonicalName: ent.CanonicalName, DisplayZH: ent.DisplayZH, MatchedAlias: ent.CanonicalName, MatchedLang: "en"}, score)
		}
	}
	return rankHits(best, 10)
}

func isNumericOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func meaningfulOverlapTokens(tokens []string) []string {
	out := make([]string, 0, len(tokens))
	hasAlpha := false
	for _, tok := range tokens {
		if len([]rune(tok)) < 2 || isNumericOnly(tok) {
			continue
		}
		hasAlpha = true
		out = append(out, tok)
	}
	if !hasAlpha {
		return nil
	}
	return out
}

// matchPhonetic is Tier 3: pinyin full/abbr plus Damerau-Levenshtein <= 1 on
// Latin names and on same-length Chinese windows (卡拉客 -> 卡拉克).
func (idx *Index) matchPhonetic(text string, kinds []string) []Hit {
	if len(idx.phonetic) == 0 {
		return nil
	}
	best := map[int64]Hit{}
	add := func(entry phoneticEntry, score float64) {
		if !kindAllowed(entry.Kind, kinds) {
			return
		}
		hit := Hit{
			EntityID: entry.EntityID, Kind: entry.Kind, CanonicalName: entry.CanonicalName,
			DisplayZH: entry.DisplayZH, MatchedAlias: entry.AliasText, MatchedLang: "zh",
			Tier: 3, Score: score,
		}
		if entry.Latin {
			hit.MatchedLang = "en"
		}
		current, ok := best[hit.EntityID]
		if !ok || score > current.Score {
			best[hit.EntityID] = hit
		}
	}
	segments := latinSegments(text)
	runs := hanRuns(text)
	for _, entry := range idx.phonetic {
		if entry.Latin {
			matchLatinEntry(entry, segments, add)
		}
		if entry.Full != "" {
			matchPinyinEntry(entry, segments, add)
		}
		if hasHan(entry.AliasText) {
			matchHanEntry(entry, runs, add)
		}
	}
	return rankHits(best, 10)
}

var latinSegmentStop = map[string]bool{
	"scu": true, "uec": true, "auec": true, "dps": true, "fps": true,
	"min": true, "max": true, "live": true, "wiki": true,
}

func matchLatinEntry(entry phoneticEntry, segments []string, add func(phoneticEntry, float64)) {
	target := normalizeLatin(entry.AliasText)
	if len([]rune(target)) < 3 || isNumericOnly(target) {
		return
	}
	for _, segment := range segments {
		if isNumericOnly(segment) || latinSegmentStop[segment] {
			continue
		}
		if segment == target {
			add(entry, 0.84)
			continue
		}
		if len([]rune(target)) >= 4 && len([]rune(segment)) >= 4 &&
			abs(len([]rune(segment))-len([]rune(target))) <= 1 &&
			DamerauLevenshtein(segment, target, 1) <= 1 {
			add(entry, 0.76)
		}
	}
}

func matchPinyinEntry(entry phoneticEntry, segments []string, add func(phoneticEntry, float64)) {
	for _, segment := range segments {
		for _, candidate := range []string{entry.Full, entry.Abbr} {
			if candidate == "" || len([]rune(candidate)) < 2 {
				continue
			}
			if segment == candidate {
				add(entry, 0.84)
				continue
			}
			if len([]rune(candidate)) >= 3 &&
				abs(len([]rune(segment))-len([]rune(candidate))) <= 1 &&
				DamerauLevenshtein(segment, candidate, 1) <= 1 {
				add(entry, 0.78)
			}
		}
	}
}

func matchHanEntry(entry phoneticEntry, runs []string, add func(phoneticEntry, float64)) {
	aliasRunes := []rune(entry.AliasText)
	if len(aliasRunes) < 2 {
		return
	}
	for _, run := range runs {
		if abs(len([]rune(run))-len(aliasRunes)) > 6 {
			continue
		}
		for _, window := range windowsOfWidths(run, len(aliasRunes)-1, len(aliasRunes)+1) {
			if abs(len([]rune(window))-len(aliasRunes)) > 1 {
				continue
			}
			distance := DamerauLevenshtein(window, entry.AliasText, 1)
			switch distance {
			case 0:
				add(entry, 0.90)
			case 1:
				add(entry, 0.80)
			}
		}
	}
}

// matchVector is Tier 4: 128d int8 cosine Top-K. Below 0.72 returns nothing so
// an uncollected entity is rejected rather than hallucinated.
func (idx *Index) matchVector(text string, kinds []string) []Hit {
	if len(idx.vectors) == 0 || idx.encoder == nil {
		return nil
	}
	query, norm := idx.encoder.EncodeQuery(text)
	if len(query) == 0 || norm == 0 {
		return nil
	}
	hits := make([]Hit, 0, 8)
	for _, vector := range idx.vectors {
		if !kindAllowed(vector.Kind, kinds) {
			continue
		}
		score := CosineInt8(query, vector.Vec)
		if score < VectorThreshold {
			continue
		}
		ent, ok := idx.entities[vector.EntityID]
		if !ok {
			continue
		}
		hits = append(hits, Hit{
			EntityID: vector.EntityID, Kind: ent.Kind, CanonicalName: ent.CanonicalName,
			DisplayZH: ent.DisplayZH, MatchedAlias: ent.CanonicalName, MatchedLang: "en",
			Tier: 4, Score: 0.68 + (score-VectorThreshold)/(1-VectorThreshold)*0.10,
		})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].CanonicalName < hits[j].CanonicalName
	})
	if len(hits) > 5 {
		hits = hits[:5]
	}
	return hits
}

func rankHits(best map[int64]Hit, limit int) []Hit {
	if len(best) == 0 {
		return nil
	}
	out := make([]Hit, 0, len(best))
	for _, hit := range best {
		out = append(out, hit)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].CanonicalName < out[j].CanonicalName
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
