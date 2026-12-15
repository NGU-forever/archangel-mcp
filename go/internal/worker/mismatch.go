package worker

var expected = map[string]map[string]struct{}{
	"trade":         set("prices"),
	"trade_route":   set("prices"),
	"ship_stats":    set("facts", "resolve", "filter"),
	"ship_buy":      set("facts", "resolve", "docs", "filter"),
	"mission_rep":   set("missions", "resolve", "facts", "relations"),
	"mission_money": set("missions", "resolve", "facts", "answer", "relations"),
	"blueprint":     set("facts", "resolve", "answer", "blueprint_chain", "relations"),
	"crafting":      set("facts", "resolve", "answer", "blueprint_chain", "relations"),
	"loadout":       set("facts", "resolve", "answer"),
	"mining":        set("facts", "resolve", "answer"),
	"bug_tip":       set("docs", "answer"),
	"client_help":   set("docs"),
	"howto":         set("docs", "answer"),
	"earn_meta":     set("missions", "docs", "answer"),
	"pledge_meta":   set("docs"),
	"event_guide":   set("docs", "freshness"),
	"lore_docs":     set("docs", "answer"),
	"patch_live":    set("freshness"),
	"other":         set("answer", "resolve", "plan", "facts", "docs", "missions", "prices", "locations", "filter", "relations", "blueprint_chain"),
}

var strong = map[string]map[string]struct{}{
	"trade":         set("prices"),
	"trade_route":   set("prices"),
	"ship_stats":    set("facts", "filter"),
	"ship_buy":      set("facts", "filter"),
	"mission_rep":   set("missions", "relations"),
	"mission_money": set("missions", "relations"),
	"blueprint":     set("facts", "blueprint_chain", "relations"),
	"crafting":      set("facts", "blueprint_chain", "relations"),
	"loadout":       set("facts"),
	"mining":        set("facts"),
	"bug_tip":       set("docs"),
	"client_help":   set("docs"),
	"howto":         set("docs", "answer"),
	"earn_meta":     set("missions"),
	"pledge_meta":   set("docs"),
	"event_guide":   set("docs", "freshness"),
	"lore_docs":     set("docs"),
	"patch_live":    set("freshness"),
	// "other" is the catch-all: it accepts every family through expected above
	// but deliberately keeps no strong gate, so an answer/docs-only result is
	// never force-retried as a "missing" family.
	"other": set(),
}

var toolFamily = map[string]string{
	"sc_best_prices":     "prices",
	"sc_terminal_prices": "prices",
	"sc_entity_facts":    "facts",
	"sc_resolve_name":    "resolve",
	"sc_list_missions":   "missions",
	"sc_locations":       "locations",
	"sc_query_relations": "relations",
	"sc_filter_entities": "filter",
	"sc_blueprint_chain": "blueprint_chain",
	"sc_search_docs":     "docs",
	"sc_data_freshness":  "freshness",
	"sc_answer":          "answer",
	"sc_query_plan":      "plan",
}

var weakAlone = set("docs", "freshness", "plan")

func set(xs ...string) map[string]struct{} {
	m := map[string]struct{}{}
	for _, x := range xs {
		m[x] = struct{}{}
	}
	return m
}

func dataUseful(data any) bool {
	if data == nil {
		return false
	}
	switch t := data.(type) {
	case []any:
		return len(t) > 0
	case []map[string]any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	case string:
		return t != ""
	default:
		return true
	}
}

func evidenceWeightTyped(row CallResult) int {
	if row.EvidenceWeight == nil {
		return 1
	}
	return *row.EvidenceWeight
}

func evidenceWeight(row map[string]any) int {
	return evidenceWeightTyped(CallResultFromMap(row))
}

func familiesPresentTyped(callResults []CallResult) map[string]struct{} {
	found := map[string]struct{}{}
	for _, row := range callResults {
		if !row.OK {
			continue
		}
		if evidenceWeightTyped(row) <= 0 {
			continue
		}
		if !dataUseful(row.Data) {
			continue
		}
		if fam, ok := toolFamily[row.Tool]; ok {
			found[fam] = struct{}{}
		}
	}
	return found
}

func familiesPresent(callResults []map[string]any) map[string]struct{} {
	return familiesPresentTyped(callResultsFromMaps(callResults))
}

func intersect(a, b map[string]struct{}) bool {
	for k := range a {
		if _, ok := b[k]; ok {
			return true
		}
	}
	return false
}

func subset(a, b map[string]struct{}) bool {
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

func StrongFamilyMissingTyped(primary string, callResults []CallResult) bool {
	s := strong[primary]
	if s == nil {
		s = strong["other"]
	}
	if len(s) == 0 {
		return false
	}
	present := familiesPresentTyped(callResults)
	return !intersect(present, s)
}

func StrongFamilyMissing(primary string, callResults []map[string]any) bool {
	return StrongFamilyMissingTyped(primary, callResultsFromMaps(callResults))
}

func CheckMismatchTyped(primary string, callResults []CallResult) bool {
	exp := expected[primary]
	if exp == nil {
		exp = expected["other"]
	}
	present := familiesPresentTyped(callResults)
	if len(present) == 0 {
		return false
	}
	if intersect(present, exp) {
		strongExp := map[string]struct{}{}
		for k := range exp {
			if _, weak := weakAlone[k]; !weak {
				strongExp[k] = struct{}{}
			}
		}
		if len(strongExp) > 0 && !intersect(present, strongExp) && subset(present, weakAlone) {
			return true
		}
		return false
	}
	return true
}

func CheckMismatch(primary string, callResults []map[string]any) bool {
	return CheckMismatchTyped(primary, callResultsFromMaps(callResults))
}

func ReplanSuggested(mismatch bool, replanCount, limit int) bool {
	return mismatch && replanCount < limit
}

func EvidenceIsEmpty(evidence []map[string]any) bool {
	return len(evidence) == 0
}

func SlotRetrySuggested(evidenceEmpty, mismatch bool, replanCount, limit int, strongMissing bool) bool {
	if mismatch {
		return false
	}
	if replanCount >= limit {
		return false
	}
	return evidenceEmpty || strongMissing
}

func CollectFailedCallsTyped(callResults []CallResult) []map[string]any {
	out := []map[string]any{}
	for _, row := range callResults {
		if row.Skipped {
			continue
		}
		args := row.Args
		if args == nil {
			args = map[string]any{}
		}
		meta := row.Meta
		if meta == nil {
			meta = map[string]any{}
		}
		if !row.OK {
			out = append(out, map[string]any{
				"tool": row.Tool, "args": args, "reason": firstNonNil(row.Error, "error"),
			})
			continue
		}
		if meta["why"] == "no_match" {
			out = append(out, map[string]any{
				"tool": row.Tool, "args": args, "reason": firstNonNil(meta["message"], "no_match"),
			})
		}
	}
	return out
}

func CollectFailedCalls(callResults []map[string]any) []map[string]any {
	return CollectFailedCallsTyped(callResultsFromMaps(callResults))
}

func firstNonNil(a, b any) any {
	if a == nil || a == "" {
		return b
	}
	return a
}
