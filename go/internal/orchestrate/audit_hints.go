package orchestrate

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

// orthogonalToolWhitelist is the default MCP surface. next_calls must never
// recommend a tool hidden from hosts in orthogonal mode.
var orthogonalToolWhitelist = map[string]bool{
	"sc_ask":             true,
	"sc_entity_facts":    true,
	"sc_filter_entities": true,
	"sc_best_prices":     true,
	"sc_query_relations": true,
}

func buildNextCalls(st *State, rep *AuditReport) []NextCallHint {
	if st == nil || rep == nil {
		return nil
	}
	out := []NextCallHint{}
	if b, ok := firstAmbiguousBinding(rep.BoundEntities); ok {
		out = append(out, ambiguousNextCall(st, b))
	}
	if len(rep.FilterAudit.RelaxedOrDropped) > 0 {
		out = append(out, filterNextCall(st, rep.FilterAudit))
	}
	if b, ok := firstDictionaryBinding(rep.BoundEntities); ok {
		out = append(out, dictionaryNextCall(b))
	}
	if st.Status == StatusPartial && len(out) < 2 {
		out = append(out, partialNextCall(st))
	}
	return uniqueHints(whitelistedHints(out), 2)
}

// whitelistedHints drops any hint pointing at a tool that orthogonal mode does
// not expose, so audit never sends hosts to an unregistered tool.
func whitelistedHints(in []NextCallHint) []NextCallHint {
	out := in[:0]
	for _, h := range in {
		if orthogonalToolWhitelist[h.Tool] {
			out = append(out, h)
		}
	}
	return out
}

func firstAmbiguousBinding(bs []EntityBindingAudit) (EntityBindingAudit, bool) {
	for _, b := range bs {
		if len(b.AmbiguousCandidates) > 0 {
			return b, true
		}
	}
	return EntityBindingAudit{}, false
}

func firstDictionaryBinding(bs []EntityBindingAudit) (EntityBindingAudit, bool) {
	for _, b := range bs {
		if b.Kind == "dictionary_term" {
			return b, true
		}
	}
	return EntityBindingAudit{}, false
}

func hasAmbiguousCandidates(bs []EntityBindingAudit) bool {
	_, ok := firstAmbiguousBinding(bs)
	return ok
}

func ambiguousNextCall(st *State, b EntityBindingAudit) NextCallHint {
	candidate := b.CanonicalName
	for _, c := range b.AmbiguousCandidates {
		name := c
		if idx := strings.LastIndex(c, " ("); idx > 0 && strings.HasSuffix(c, ")") {
			name = c[:idx]
		}
		if name != b.CanonicalName {
			candidate = name
			break
		}
	}
	slotKey := anyx.First(kindSlotKeys[b.Kind], "query")
	return NextCallHint{
		Tool: "sc_ask",
		Args: map[string]any{
			"question": st.Question, "primary": st.Primary,
			"slots": map[string]any{slotKey: candidate},
		},
		Reason: "实体存在歧义：已绑定 " + b.CanonicalName + "，可改用候选 " + candidate + " 精确复查",
	}
}

func filterNextCall(st *State, fa FilterAudit) NextCallHint {
	args := map[string]any{"kind": filterKindForPrimary(st.Primary), "limit": 10}
	for key, val := range fa.AppliedConstraints {
		if _, ok := filterToolArgs[key]; ok {
			args[key] = val
		}
	}
	return NextCallHint{
		Tool: "sc_filter_entities", Args: args,
		Reason: "已放宽过滤槽位 " + strings.Join(fa.RelaxedOrDropped, ", ") + "；可显式复查当前约束",
	}
}

func dictionaryNextCall(b EntityBindingAudit) NextCallHint {
	return NextCallHint{
		Tool:   "sc_entity_facts",
		Args:   map[string]any{"name_or_id": b.CanonicalName},
		Reason: "词典词条缺少静态属性，尝试实体事实查询确认是否有结构化条目",
	}
}

func partialNextCall(st *State) NextCallHint {
	term := englishSearchTerm(st)
	if term != "" {
		return NextCallHint{
			Tool: "sc_ask",
			Args: map[string]any{
				"question": st.Question, "primary": st.Primary,
				"slots": map[string]any{primarySlotKey(st.Primary): term},
			},
			Reason: "本地证据不完整（status=partial），用英文标准名复查一次",
		}
	}
	return NextCallHint{
		Tool:   "sc_filter_entities",
		Args:   map[string]any{"kind": filterKindForPrimary(st.Primary), "limit": 10},
		Reason: "本地证据不完整（status=partial），可改用筛选工具扩大检索",
	}
}

func uniqueHints(in []NextCallHint, limit int) []NextCallHint {
	out := []NextCallHint{}
	seen := map[string]bool{}
	for _, h := range in {
		raw, _ := json.Marshal(h.Args)
		key := h.Tool + "\x00" + string(raw)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, h)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func buildVerifySources(db *sql.DB, st *State) []VerifySourceHint {
	rows, err := query.VerifySourcesFor(db, domainForPrimary(st.Primary), 3)
	if err != nil || len(rows) == 0 {
		return nil
	}
	term := englishSearchTerm(st)
	out := make([]VerifySourceHint, 0, len(rows))
	for _, row := range rows {
		out = append(out, VerifySourceHint{
			SiteName: row["site_name"], URL: row["url"],
			SearchTerm: term,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].SiteName != out[j].SiteName {
			return out[i].SiteName < out[j].SiteName
		}
		return out[i].URL < out[j].URL
	})
	return out
}

func domainForPrimary(primary string) string {
	if domain, ok := verifyDomains[primary]; ok {
		return domain
	}
	return "general"
}

func englishSearchTerm(st *State) string {
	if canon := canonicalFromEvidence(st.Evidence); canon != "" {
		return canon
	}
	if st.Route != nil {
		kinds := make([]string, 0, len(st.Route.EntitiesByKind))
		for kind := range st.Route.EntitiesByKind {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			for _, row := range st.Route.EntitiesByKind[kind] {
				if name := asString(row["canonical_name"]); name != "" {
					return name
				}
			}
		}
	}
	for _, key := range []string{"ship", "commodity", "faction", "item", "blueprint", "terminal", "location"} {
		if v := asString(st.Slots[key]); v != "" && strings.IndexFunc(v, func(r rune) bool { return r > 127 }) < 0 {
			return v
		}
	}
	return ""
}

func primarySlotKey(primary string) string {
	switch primary {
	case "trade", "trade_route":
		return "commodity"
	case "ship_stats", "ship_buy", "loadout", "mining":
		return "ship"
	case "mission_rep", "mission_money":
		return "faction"
	case "blueprint", "crafting":
		return "blueprint"
	}
	return "item"
}

func filterKindForPrimary(primary string) string {
	switch primary {
	case "ship_stats", "ship_buy", "loadout", "mining":
		return "ship"
	case "blueprint", "crafting":
		return "blueprint"
	case "mission_rep", "mission_money":
		return "mission"
	}
	return "location"
}
