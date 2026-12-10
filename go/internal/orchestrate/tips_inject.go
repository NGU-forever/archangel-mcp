package orchestrate

import (
	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

// answerBlocksWithTips builds the generic answer envelope and appends any
// runtime-matched sections from the user-private TIPS.md. It never writes tips
// to the public DB.
func answerBlocksWithTips(st *State) AnswerBlocks {
	blocks := newAnswerBlocks(st)
	injectUserTips(st, &blocks)
	return blocks
}

// injectUserTips appends runtime-matched sections from the user-private
// TIPS.md to the answer warnings. It never writes tips to the public DB.
func injectUserTips(st *State, blocks *AnswerBlocks) {
	if st == nil || blocks == nil || st.Status == StatusNotFact {
		return
	}
	matches := query.MatchUserTips(st.Question, tipTerms(st), 3)
	for _, m := range matches {
		note := "本机 TIPS · " + m.Title + "：" + m.Snippet
		if !containsStr(blocks.Warnings, note) {
			blocks.Warnings = append(blocks.Warnings, note)
		}
	}
}

// tipTerms collects the English canonical names and Chinese display names the
// resolver already bound for this question.
func tipTerms(st *State) []string {
	seen := map[string]struct{}{}
	terms := []string{}
	add := func(v string) {
		if v == "" || len(terms) >= 12 {
			return
		}
		if _, ok := seen[v]; ok {
			return
		}
		seen[v] = struct{}{}
		terms = append(terms, v)
	}
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != "sc_resolve_name" {
			continue
		}
		for _, row := range anyx.Maps(ev["data"]) {
			add(asString(row["canonical_name"]))
			add(asString(row["display_zh"]))
		}
	}
	for _, v := range st.Slots {
		add(asString(v))
	}
	return terms
}
