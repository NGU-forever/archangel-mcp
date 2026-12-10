package orchestrate

import (
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/router"
)

// browserGateFor builds host browser policy from path/primary/worker notes.
func browserGateFor(primary, path string, searchTerm string, fromAnswer map[string]any) BrowserGate {
	gate := BrowserGate{}
	if path == "" || path == "mcp_only" {
		return gate
	}
	if path == "browser_only" || path == "mcp_then_browser" {
		gate.Needed = true
		gate.WaitConfirm = true
	}

	if fromAnswer != nil {
		if b, ok := fromAnswer["browser"].(map[string]any); ok {
			gate = mergeBrowser(gate, b)
		}
	}

	switch primary {
	case "loadout":
		gate.Needed = true
		gate.WaitConfirm = true
		gate.LeaveOpen = true
		gate.HandoffToUser = true
		gate.Site = "erkul"
		if gate.StartURL == "" {
			res := query.GuidesFor("loadout", 1)
			if len(res) > 0 {
				gate.StartURL = res[0]["url"]
			}
			if gate.StartURL == "" {
				gate.StartURL = "https://erkul.games/browse"
			}
		}
	case "mining":
		gate.Needed = true
		gate.WaitConfirm = true
		gate.LeaveOpen = true
		gate.HandoffToUser = true
		gate.Site = "mining"
		if gate.StartURL == "" {
			res := query.GuidesFor("mining", 1)
			if len(res) > 0 {
				gate.StartURL = res[0]["url"]
			}
		}
	}

	if searchTerm != "" {
		gate.SearchTerm = searchTerm
	}
	if path == "mcp_only" {
		gate = BrowserGate{}
	}
	return gate
}

func mergeBrowser(base BrowserGate, b map[string]any) BrowserGate {
	if anyx.Bool(b["needed"]) {
		base.Needed = true
	}
	if anyx.Bool(b["wait_confirm"]) {
		base.WaitConfirm = true
	}
	if anyx.Bool(b["leave_open"]) {
		base.LeaveOpen = true
	}
	if anyx.Bool(b["handoff_to_user"]) {
		base.HandoffToUser = true
	}
	if s := asString(b["site"]); s != "" {
		base.Site = s
	}
	if s := asString(b["start_url"]); s != "" {
		base.StartURL = s
	}
	if s := asString(b["search_term"]); s != "" {
		base.SearchTerm = s
	}
	if raw, ok := b["resources"].([]map[string]any); ok {
		base.Resources = raw
	} else if raw, ok := b["resources"].([]any); ok {
		out := make([]map[string]any, 0, len(raw))
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		base.Resources = out
	}
	return base
}

func searchTermFromState(st *State) string {
	if canon := canonicalFromEvidence(st.Evidence); canon != "" {
		return canon
	}
	for _, key := range []string{"ship", "commodity", "faction", "item", "blueprint", "laser"} {
		if v := asString(st.Slots[key]); v != "" {
			return v
		}
	}
	return ""
}

func canonicalFromEvidence(evidence []map[string]any) string {
	for _, ev := range evidence {
		if asString(ev["tool"]) != "sc_resolve_name" {
			continue
		}
		rows := anyx.Maps(ev["data"])
		if len(rows) == 0 {
			continue
		}
		if name := asString(rows[0]["canonical_name"]); name != "" {
			return name
		}
	}
	return ""
}

// applyRetry mutates slots/primary for one controlled retry. Returns false if
// nothing useful changed. Every branch stays inside the hard MaxReplan=1 /
// MaxSlotRetry=1 budget, so retries can never loop.
func applyRetry(st *State) bool {
	wr := st.Worker
	if wr == nil {
		return false
	}
	pol := DefaultPolicy()

	// 1. Filter relaxation: a zero-entity AttributeFilter with several
	// constraints that returned nothing gets one secondary constraint removed.
	if st.SlotRetryCount < pol.MaxSlotRetry && tryFilterRelaxation(st) {
		st.SlotRetryCount++
		st.RetryKind = "filter_relaxation"
		return true
	}
	// 2. Chain -> inbound relation: sc_blueprint_chain found no blueprint but
	// the question was really about a commodity/item's blueprint usage.
	if st.ReplanCount < pol.MaxReplan && tryChainToRelation(st) {
		st.ReplanCount++
		st.RetryKind = "chain_to_relation"
		return true
	}
	// 3. Existing primary replan.
	if anyx.Bool(wr["replan_suggested"]) && st.ReplanCount < pol.MaxReplan {
		next := replanPrimary(st)
		if next == "" || next == st.Primary {
			st.Warnings = append(st.Warnings, "retry_exhausted: no reliable primary for replan")
			return false
		}
		st.Primary = next
		_, cleaned := router.ValidateRoute(st.Primary, st.Slots)
		st.Slots = cleaned
		st.ReplanCount++
		st.RetryKind = "replan"
		return true
	}
	// 4. Terminal/location kind fallback: a location-derived terminal lookup
	// that found nothing degrades to a broader location listing.
	if st.SlotRetryCount < pol.MaxSlotRetry && tryTerminalLocationFallback(st) {
		st.SlotRetryCount++
		st.RetryKind = "terminal_location_fallback"
		return true
	}
	// 5. Narrow-resolve fallback: drop a blueprint-only lookup to the item
	// slot so the broader resolve can match.
	if st.SlotRetryCount < pol.MaxSlotRetry && tryNarrowResolveFallback(st) {
		st.SlotRetryCount++
		st.RetryKind = "narrow_resolve_fallback"
		return true
	}
	if anyx.Bool(wr["slot_retry_suggested"]) && !anyx.Bool(wr["replan_suggested"]) &&
		st.SlotRetryCount < pol.MaxSlotRetry {
		changed := applySlotRetry(st)
		if !changed {
			st.Warnings = append(st.Warnings, "retry_exhausted: no new retrieval term for slot_retry")
			return false
		}
		st.SlotRetryCount++
		st.RetryKind = "slot_retry"
		return true
	}
	return false
}

// semanticRetryAvailable reports a Phase-3 semantic retry that is worth taking
// even when the worker's generic evidence signal says something was found
// (e.g. sc_blueprint_chain missed but sc_resolve_name still produced facts).
func semanticRetryAvailable(st *State) bool {
	if st == nil || st.Worker == nil {
		return false
	}
	pol := DefaultPolicy()
	if st.SlotRetryCount < pol.MaxSlotRetry {
		if st.Route != nil && st.Route.QueryShape == query.ShapeAttributeFilter &&
			(toolAttemptedEmpty(st, "sc_filter_entities") || toolAttemptedEmpty(st, "sc_locations")) {
			present := 0
			for _, key := range filterConstraintKeys {
				if slotPresent(st.Slots, key) {
					present++
				}
			}
			if present >= 2 {
				return true
			}
		}
		if toolAttemptedEmpty(st, "sc_terminal_prices") &&
			!slotPresent(st.Slots, "commodity") &&
			asString(st.Slots["location"]) != "" && asString(st.Slots["terminal"]) == "" {
			return true
		}
	}
	if st.ReplanCount < pol.MaxReplan && (st.Primary == "blueprint" || st.Primary == "crafting") &&
		toolAttemptedEmpty(st, "sc_blueprint_chain") && st.Route != nil &&
		(len(st.Route.EntitiesByKind["commodity"]) > 0 || len(st.Route.EntitiesByKind["item"]) > 0) {
		return true
	}
	return false
}

// filterRelaxOrder is the deterministic secondary-constraint order from the
// design doc: system -> max_price -> buyable_only -> career.
var filterRelaxOrder = []string{"system", "max_price", "buyable_only", "career"}

// filterConstraintKeys are all constraints counted when deciding whether a
// filter has "multiple constraints" worth relaxing.
var filterConstraintKeys = []string{
	"min_cargo_scu", "max_price", "buyable_only", "manufacturer", "career",
	"system", "location_type", "can_be_shared", "has_blueprint_reward",
}

func tryFilterRelaxation(st *State) bool {
	if st.Route == nil || st.Route.QueryShape != query.ShapeAttributeFilter {
		return false
	}
	if !toolAttemptedEmpty(st, "sc_filter_entities") && !toolAttemptedEmpty(st, "sc_locations") {
		return false
	}
	present := 0
	for _, key := range filterConstraintKeys {
		if slotPresent(st.Slots, key) {
			present++
		}
	}
	if present < 2 {
		return false
	}
	for _, key := range filterRelaxOrder {
		if !slotPresent(st.Slots, key) {
			continue
		}
		old := st.Slots[key]
		delete(st.Slots, key)
		st.Warnings = append(st.Warnings, "filter_relaxed: 本地无命中，已放宽 "+key+" 过滤（原值 "+formatAny(old)+"）后重试一次。")
		return true
	}
	return false
}

// tryChainToRelation converts a failed blueprint chain on a commodity/item into
// the inbound blueprint_requires relation lookup.
func tryChainToRelation(st *State) bool {
	if st.Primary != "blueprint" && st.Primary != "crafting" {
		return false
	}
	if !toolAttemptedEmpty(st, "sc_blueprint_chain") {
		return false
	}
	if st.Route == nil {
		return false
	}
	entity := firstEntityName(st.Route.EntitiesByKind["commodity"])
	if entity == "" {
		entity = firstEntityName(st.Route.EntitiesByKind["item"])
	}
	if entity == "" {
		return false
	}
	st.Slots["query_shape"] = string(query.ShapeRelationTraversal)
	st.Slots["rel_type"] = "blueprint_requires"
	st.Slots["direction"] = "inbound"
	st.Slots["entity"] = entity
	st.Slots["kind"] = "blueprint"
	delete(st.Slots, "blueprint")
	delete(st.Slots, "item")
	_, cleaned := router.ValidateRoute(st.Primary, st.Slots)
	st.Slots = cleaned
	st.Warnings = append(st.Warnings, "chain_to_relation: 蓝图链路未命中，改按 "+entity+" 反查 inbound blueprint_requires 关系后重试一次。")
	return true
}

// tryTerminalLocationFallback degrades a failed location-derived terminal price
// lookup to a location listing under the "other" playbook.
func tryTerminalLocationFallback(st *State) bool {
	if !toolAttemptedEmpty(st, "sc_terminal_prices") {
		return false
	}
	// A commodity price question already has sc_best_prices evidence; degrading
	// it to a location listing would hide the commodity answer.
	if slotPresent(st.Slots, "commodity") {
		return false
	}
	location := asString(st.Slots["location"])
	if location == "" || asString(st.Slots["terminal"]) != "" {
		return false
	}
	st.Primary = "other"
	st.Slots["query_shape"] = string(query.ShapeAttributeFilter)
	st.Slots["kind"] = "location"
	st.Slots["query"] = location
	delete(st.Slots, "rel_type")
	delete(st.Slots, "direction")
	delete(st.Slots, "entity")
	_, cleaned := router.ValidateRoute(st.Primary, st.Slots)
	st.Slots = cleaned
	st.Primary = "other"
	st.Warnings = append(st.Warnings, "terminal_prices_fallback: 地点 "+location+" 未命中终端报价，改为地点列表查询后重试一次。")
	return true
}

// tryNarrowResolveFallback broadens a failed blueprint-only resolve to the item
// slot, which resolves through the same dictionary/canonical fallback chain.
func tryNarrowResolveFallback(st *State) bool {
	if !toolAttemptedEmpty(st, "sc_resolve_name") {
		return false
	}
	blueprint := asString(st.Slots["blueprint"])
	if blueprint == "" {
		return false
	}
	delete(st.Slots, "blueprint")
	if asString(st.Slots["item"]) == "" {
		st.Slots["item"] = blueprint
	}
	st.Warnings = append(st.Warnings, "resolve_fallback: 蓝图窄查询未命中，改用更宽的 item/dictionary 解析后重试一次。")
	return true
}

// toolAttemptedEmpty reports whether the tool ran and every invocation was a
// failure or an empty/no_match payload.
func toolAttemptedEmpty(st *State, tool string) bool {
	if st.Worker == nil {
		return false
	}
	found := false
	for _, row := range anyx.Maps(st.Worker["call_results"]) {
		if asString(row["tool"]) != tool {
			continue
		}
		found = true
		if row["ok"] == true && dataNonEmpty(row["data"]) {
			if meta, ok := row["meta"].(map[string]any); !ok || asString(meta["why"]) != "no_match" {
				return false
			}
		}
	}
	return found
}

func dataNonEmpty(data any) bool {
	switch t := data.(type) {
	case nil:
		return false
	case []any:
		return len(t) > 0
	case []map[string]any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	case string:
		return strings.TrimSpace(t) != ""
	default:
		return true
	}
}

func formatAny(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func slotPresent(slots map[string]any, key string) bool {
	v, ok := slots[key]
	if !ok || v == nil {
		return false
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) != ""
	}
	return true
}

func firstEntityName(ents []map[string]any) string {
	for _, e := range ents {
		if name := asString(e["canonical_name"]); name != "" {
			return name
		}
	}
	return ""
}

func replanPrimary(st *State) string {
	if ans := st.Answer; ans != nil {
		if p := asString(ans["suggested_primary"]); p != "" {
			key, _ := router.ValidateRoute(p, st.Slots)
			if key != "" && key != st.Primary {
				return key
			}
		}
	}
	if next := replanFromConflict(st); next != "" && next != st.Primary {
		key, _ := router.ValidateRoute(next, st.Slots)
		return key
	}
	if st.PlanIntent != "" {
		next := query.SuggestedPrimary(query.ClassificationContext{
			Intent: st.PlanIntent, Question: st.Question,
		})
		if next != "" && next != st.Primary {
			key, _ := router.ValidateRoute(next, st.Slots)
			return key
		}
	}
	return ""
}

func replanFromConflict(st *State) string {
	q := st.Question
	switch st.Primary {
	case "ship_stats":
		if query.MissionMoneyContext(q) && !hasShipEvidence(st) {
			return "mission_money"
		}
		if query.MissionRepContext(q) {
			return "mission_rep"
		}
	case "mission_money":
		if query.MissionRepContext(q) {
			return "mission_rep"
		}
	case "other":
		lower := strings.ToLower(q)
		if strings.Contains(lower, "ccu") || strings.Contains(q, "融船") {
			return "pledge_meta"
		}
		if strings.Contains(lower, "invictus") || strings.Contains(q, "活动") {
			return "event_guide"
		}
		if strings.Contains(lower, "live") || strings.Contains(q, "补丁") {
			return "patch_live"
		}
	}
	return ""
}

func hasShipEvidence(st *State) bool {
	for _, ev := range st.Evidence {
		tool := asString(ev["tool"])
		if tool == "sc_resolve_name" {
			for _, row := range anyx.Maps(ev["data"]) {
				if asString(row["kind"]) == "ship" {
					return true
				}
			}
		}
		if tool == "sc_entity_facts" {
			if data, ok := ev["data"].(map[string]any); ok {
				if ent, ok := data["entity"].(map[string]any); ok && asString(ent["kind"]) == "ship" {
					return true
				}
			}
		}
	}
	return asString(st.Slots["ship"]) != ""
}

func applySlotRetry(st *State) bool {
	canon := canonicalFromEvidence(st.Evidence)
	if canon == "" {
		canon = searchTermFromState(st)
	}
	if canon == "" {
		return false
	}
	metaWords := map[string]struct{}{
		"开荒": {}, "赚钱": {}, "萌新": {}, "刷钱": {}, "怎么玩": {},
	}
	if _, bad := metaWords[strings.TrimSpace(canon)]; bad {
		return false
	}
	changed := false
	for _, key := range []string{"ship", "commodity", "faction", "item", "blueprint", "laser", "terminal"} {
		cur := asString(st.Slots[key])
		if cur == "" {
			continue
		}
		if cur != canon {
			st.Slots[key] = canon
			changed = true
		}
	}
	if !changed {
		// If no typed slot existed, put canonical into the most likely slot for primary.
		switch st.Primary {
		case "trade", "trade_route":
			if asString(st.Slots["commodity"]) != canon {
				st.Slots["commodity"] = canon
				changed = true
			}
		case "ship_stats", "ship_buy", "loadout", "mining":
			if asString(st.Slots["ship"]) != canon {
				st.Slots["ship"] = canon
				changed = true
			}
		case "mission_rep", "mission_money":
			if asString(st.Slots["faction"]) != canon {
				st.Slots["faction"] = canon
				changed = true
			}
		default:
			if asString(st.Slots["item"]) != canon {
				st.Slots["item"] = canon
				changed = true
			}
		}
	}
	_, cleaned := router.ValidateRoute(st.Primary, st.Slots)
	st.Slots = cleaned
	return changed
}

func routePlanToMap(question string, primary string, slots map[string]any, replanCount int) (map[string]any, error) {
	plan, err := router.ExpandDAG(question, primary, slots, replanCount)
	if err != nil {
		return nil, err
	}
	// worker.RunPlan asserts calls as []any (JSON shape); []map[string]any will not match.
	calls := make([]any, 0, len(plan.Calls))
	for _, c := range plan.Calls {
		calls = append(calls, c)
	}
	return map[string]any{
		"primary":      plan.Primary,
		"slots":        plan.Slots,
		"question":     plan.Question,
		"calls":        calls,
		"path":         plan.Path,
		"notes":        plan.Notes,
		"replan_count": plan.ReplanCount,
		"plan_intent":  plan.PlanIntent,
	}, nil
}
