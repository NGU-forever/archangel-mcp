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
	// v0.2 rule: only a genuine multi-candidate entity ambiguity may ask the
	// host for a second local call. Dictionary facts, relaxed filters and
	// location expansion are all consumed server-side before present.
	out := []NextCallHint{}
	if b, ok := firstAmbiguousBinding(rep.BoundEntities); ok {
		out = append(out, ambiguousNextCall(st, b))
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
