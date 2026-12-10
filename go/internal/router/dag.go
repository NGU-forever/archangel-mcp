package router

import (
	"strconv"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

var skipInWorker = map[string]struct{}{"sc_answer": {}}

var needsResolve = map[string]struct{}{
	"sc_entity_facts":    {},
	"sc_list_missions":   {},
	"sc_best_prices":     {},
	"sc_terminal_prices": {},
}

var resolveSlotKeys = []string{
	"faction", "ship", "commodity", "item", "blueprint", "laser", "terminal", "location", "query",
}

// sharedRoutingSlots are cross-playbook meta/filter slots produced by the
// Phase 2 RouteClassify layer plus the typed entity slots needed by Phase 3's
// multi-entity DAG nodes (e.g. sc_route(primary="other", slots={blueprint:...})).
// ValidateRoute must preserve them instead of silently stripping the richer
// routing context before the DAG can consume it.
var sharedRoutingSlots = map[string]struct{}{
	"query_shape": {}, "min_cargo_scu": {}, "max_price": {}, "max_craft_seconds": {},
	"buyable_only": {}, "manufacturer": {}, "career": {}, "system": {}, "side": {},
	"location_type": {}, "sort_by": {}, "rel_type": {}, "direction": {}, "entity": {},
	"location": {}, "kind": {}, "entity_kind": {}, "mission": {}, "wants_materials": {},
	"can_be_shared": {}, "has_blueprint_reward": {}, "limit": {},
	// Typed entity slots: multi-entity questions bind each slot independently
	// (ship/commodity/terminal/faction/blueprint/item/query).
	"ship": {}, "commodity": {}, "terminal": {}, "faction": {}, "blueprint": {},
	"item": {}, "activity": {}, "query": {}, "topic": {}, "event": {}, "goal": {},
	"rank": {}, "rank_keyword": {}, "laser": {}, "materials": {},
}

// RoutePlan is the sc_route data payload.
type RoutePlan struct {
	Primary     string           `json:"primary"`
	Slots       map[string]any   `json:"slots"`
	Question    string           `json:"question"`
	Calls       []map[string]any `json:"calls"`
	Path        string           `json:"path"`
	Notes       string           `json:"notes"`
	ReplanCount int              `json:"replan_count"`
	PlanIntent  any              `json:"plan_intent"`
}

func ValidateRoute(primary string, slots map[string]any) (string, map[string]any) {
	key := strings.TrimSpace(primary)
	pbs, _ := loadPlaybooks()
	if _, ok := pbs[key]; !ok {
		key = "other"
	}
	pb := pbs[key]
	allowed := map[string]struct{}{}
	if raw, ok := pb["slots"].([]any); ok {
		for _, s := range raw {
			if ss, ok := s.(string); ok {
				allowed[ss] = struct{}{}
			}
		}
	}
	cleaned := map[string]any{}
	for k, v := range slots {
		if _, ok := allowed[k]; !ok {
			if _, shared := sharedRoutingSlots[k]; !shared {
				continue
			}
		}
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok {
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			cleaned[k] = s
			continue
		}
		cleaned[k] = v
	}
	return key, cleaned
}

func ExpandDAG(question, primary string, slots map[string]any, replanCount int) (RoutePlan, error) {
	if slots == nil {
		slots = map[string]any{}
	}
	key, cleaned := ValidateRoute(primary, slots)
	if _, ok := cleaned["query_shape"]; !ok {
		if shape := inferQueryShape(cleaned); shape != "" {
			cleaned["query_shape"] = shape
		}
	}
	pb := playbookFor(key)
	if pb == nil {
		pb = playbookFor("other")
	}

	var calls []map[string]any
	if nodes := anyx.Maps(pb["nodes"]); len(nodes) > 0 {
		calls = expandNodeCalls(nodes, cleaned, question)
	} else {
		calls = expandLegacyCalls(pb, key, cleaned, question)
	}
	calls = postProcessCalls(calls, key, cleaned)

	if replanCount < 0 {
		replanCount = 0
	}
	return RoutePlan{
		Primary:     key,
		Slots:       cleaned,
		Question:    question,
		Calls:       calls,
		Path:        strOr(pb["path"], "mcp_only"),
		Notes:       strOr(pb["notes"], ""),
		ReplanCount: replanCount,
		PlanIntent:  pb["plan_intent"],
	}, nil
}

// inferQueryShape gives standalone sc_route callers (no query_shape slot) a
// deterministic default, matching RouteClassify's Shape names.
func inferQueryShape(slots map[string]any) string {
	if s := anyx.String(slots["query_shape"]); s != "" {
		return s
	}
	if anyx.String(slots["rel_type"]) != "" {
		return "RelationTraversal"
	}
	if anyx.String(slots["query"]) != "" && !hasAnyAnchorSlot(slots) {
		return "DictionaryOrGuide"
	}
	if anyx.String(slots["kind"]) == "blueprint" && slotPresent(slots, "max_craft_seconds") &&
		!slotPresent(slots, "blueprint") && !slotPresent(slots, "item") {
		return "AttributeFilter"
	}
	// A standalone zero-entity filter (cargo/price/manufacturer…) is an
	// AttributeFilter; a named entity keeps its lookup/chain shape.
	if hasFilterConstraintSlot(slots) && !hasAnyAnchorSlot(slots) {
		return "AttributeFilter"
	}
	return "EntityLookup"
}

// hasFilterConstraintSlot reports the deterministic filter constraints that
// mean "zero-entity / list query" even without a ship/blueprint anchor.
func hasFilterConstraintSlot(slots map[string]any) bool {
	for _, key := range []string{
		"min_cargo_scu", "max_price", "max_craft_seconds", "buyable_only",
		"manufacturer", "career", "can_be_shared", "has_blueprint_reward",
		"location_type", "sort_by",
	} {
		if slotPresent(slots, key) {
			return true
		}
	}
	return false
}

func hasAnyAnchorSlot(slots map[string]any) bool {
	for _, key := range []string{"ship", "commodity", "blueprint", "faction", "mission", "item"} {
		if slotPresent(slots, key) {
			return true
		}
	}
	return false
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

// expandNodeCalls evaluates playbook nodes against the routing slots. Resolve
// nodes (sc_resolve_name + slot) are collected into a slot→node map so every
// downstream tool can bind its own $r_<slot>.canonical independently.
func expandNodeCalls(nodes []map[string]any, slots map[string]any, question string) []map[string]any {
	active := map[string]bool{}
	for _, node := range nodes {
		id := anyx.String(node["id"])
		if id == "" {
			continue
		}
		if nodeWhenMatches(anyx.StringMap(node["when"]), slots) {
			active[id] = true
		}
	}
	// A node whose dependency was filtered out must not run either.
	for changed := true; changed; {
		changed = false
		for _, node := range nodes {
			id := anyx.String(node["id"])
			if !active[id] {
				continue
			}
			for _, need := range anyx.Strings(node["needs"]) {
				if !active[need] {
					delete(active, id)
					changed = true
					break
				}
			}
		}
	}

	// Drop orphan resolve nodes: a resolve only earns a worker call when an
	// active downstream node depends on it. Otherwise a location listing would
	// also resolve an unrelated terminal slot and add noise evidence.
	keep := map[string]bool{}
	for _, node := range nodes {
		id := anyx.String(node["id"])
		if id == "" || !active[id] || anyx.String(node["tool"]) == "sc_resolve_name" {
			continue
		}
		keep[id] = true
	}
	for changed := true; changed; {
		changed = false
		for _, node := range nodes {
			id := anyx.String(node["id"])
			if !keep[id] {
				continue
			}
			for _, need := range anyx.Strings(node["needs"]) {
				if active[need] && !keep[need] {
					keep[need] = true
					changed = true
				}
			}
		}
	}
	for _, node := range nodes {
		id := anyx.String(node["id"])
		if active[id] && !keep[id] {
			delete(active, id)
		}
	}

	resolveBySlot := map[string]string{}
	for _, node := range nodes {
		if anyx.String(node["tool"]) != "sc_resolve_name" {
			continue
		}
		id := anyx.String(node["id"])
		if id == "" || !active[id] {
			continue
		}
		if slot := anyx.String(node["slot"]); slot != "" {
			resolveBySlot[slot] = id
		}
	}

	calls := []map[string]any{}
	seq := 0
	for _, node := range nodes {
		id := anyx.String(node["id"])
		if id == "" || !active[id] {
			continue
		}
		seq++
		tool := anyx.String(node["tool"])
		if tool == "" {
			continue
		}
		if _, skip := skipInWorker[tool]; skip {
			continue
		}
		slot := anyx.String(node["slot"])
		args := argsFor(tool, slots, question, resolveBySlot, slot)
		needs := anyx.Strings(node["needs"])
		calls = append(calls, map[string]any{
			"id": id, "tool": tool, "args": args, "needs": needs,
		})
	}
	return calls
}

// nodeWhenMatches implements the bounded when predicate vocabulary. All keys
// are conjunctive; each list is disjunctive within itself.
func nodeWhenMatches(when map[string]any, slots map[string]any) bool {
	if len(when) == 0 {
		return true
	}
	shape := anyx.String(slots["query_shape"])
	if shapes := anyx.Strings(when["shapes"]); len(shapes) > 0 && !contains(shapes, shape) {
		return false
	}
	for _, excluded := range anyx.Strings(when["exclude_shapes"]) {
		if excluded == shape {
			return false
		}
	}
	for _, key := range anyx.Strings(when["has_slots"]) {
		if !slotPresent(slots, key) {
			return false
		}
	}
	if anySlots := anyx.Strings(when["has_any_slots"]); len(anySlots) > 0 {
		found := false
		for _, key := range anySlots {
			if slotPresent(slots, key) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for _, key := range anyx.Strings(when["missing_slots"]) {
		if slotPresent(slots, key) {
			return false
		}
	}
	if kinds := anyx.Strings(when["entity_kinds"]); len(kinds) > 0 && !entityKindMatches(kinds, slots) {
		return false
	}
	return true
}

// entityKindMatches checks the resolved primary kind plus the typed slots that
// are present. This lets one playbook hold e.g. a ship filter and a location
// listing node without an extra predicate type.
func entityKindMatches(want []string, slots map[string]any) bool {
	// An explicit kind wins over incidental typed slots. Live questions often
	// carry a fuzzy mission slot alongside the real location kind; honoring the
	// typed slot would fire the wrong node (e.g. a ship filter for a location
	// listing).
	explicit := anyx.String(slots["kind"])
	if explicit == "" {
		explicit = anyx.String(slots["entity_kind"])
	}
	if explicit != "" {
		return contains(want, explicit)
	}
	kinds := map[string]bool{}
	for _, key := range []string{"ship", "commodity", "terminal", "location", "faction", "blueprint", "item", "mission"} {
		if slotPresent(slots, key) {
			kinds[key] = true
		}
	}
	for _, k := range want {
		if kinds[k] {
			return true
		}
	}
	return false
}

// expandLegacyCalls is the pre-Phase-3 "tools" path: one shared r1 resolve and
// playbook-order tools. Playbooks without nodes keep working unchanged.
func expandLegacyCalls(pb map[string]any, key string, slots map[string]any, question string) []map[string]any {
	tools := filterTools(anyx.Strings(pb["tools"]), true)
	if len(tools) == 0 {
		tools = filterTools(anyx.Strings(pb["tools"]), false)
		if len(tools) == 0 {
			tools = []string{"sc_resolve_name"}
		}
	}

	hasResolve := contains(tools, "sc_resolve_name")
	if hasResolve && resolveText(slots, question) == "" {
		tools = remove(tools, "sc_resolve_name")
		hasResolve = false
	}
	if key == "trade" && slots["terminal"] == nil {
		tools = remove(tools, "sc_terminal_prices")
	}
	resolveBySlot := map[string]string{}
	if hasResolve {
		resolveBySlot["__default__"] = "r1"
	}

	calls := []map[string]any{}
	seq := 0
	for _, tool := range tools {
		seq++
		cid := "c" + strconv.Itoa(seq)
		if tool == "sc_resolve_name" {
			cid = "r1"
		}
		needs := []string{}
		if _, ok := needsResolve[tool]; ok && hasResolve && tool != "sc_resolve_name" {
			needs = []string{"r1"}
		}
		args := argsFor(tool, slots, question, resolveBySlot, "")
		calls = append(calls, map[string]any{
			"id": cid, "tool": tool, "args": args, "needs": needs,
		})
	}
	return calls
}

// postProcessCalls applies the cross-playbook safety rules that the DAG must
// keep regardless of whether it came from nodes or legacy tools.
func postProcessCalls(calls []map[string]any, key string, slots map[string]any) []map[string]any {
	out := make([]map[string]any, 0, len(calls))
	for _, c := range calls {
		tool := anyx.String(c["tool"])
		args, _ := c["args"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		switch tool {
		case "sc_answer":
			continue
		case "sc_list_missions":
			if args["faction"] == nil && (key == "mission_money" || key == "mission_rep") {
				continue
			}
			if args["faction"] == nil {
				c["needs"] = []string{}
			}
			if key == "mission_money" {
				args["prefer_fee"] = true
				if args["limit"] == nil {
					args["limit"] = 250
				}
			}
			if key == "earn_meta" && args["faction"] == nil && args["rank_keyword"] == nil && args["system"] == nil {
				continue
			}
		}
		c["args"] = args
		out = append(out, c)
	}
	return out
}

func filterTools(tools []string, skipAnswer bool) []string {
	out := []string{}
	for _, t := range tools {
		if skipAnswer {
			if _, skip := skipInWorker[t]; skip {
				continue
			}
		}
		out = append(out, t)
	}
	return out
}

func resolveText(slots map[string]any, question string) string {
	for _, key := range resolveSlotKeys {
		if v, ok := slots[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return strings.TrimSpace(question)
}

func slotText(slots map[string]any, slot, question string) string {
	if slot != "" {
		if v := anyx.String(slots[slot]); v != "" {
			return v
		}
	}
	return resolveText(slots, question)
}

// boundCanonical returns the resolve placeholder for the first active slot.
func boundCanonical(resolve map[string]string, slots ...string) string {
	for _, slot := range slots {
		if id := resolve[slot]; id != "" {
			return "$" + id + ".canonical"
		}
	}
	return ""
}

// boundDefault preserves the legacy single-r1 binding for playbooks that still
// use "tools" instead of "nodes".
func boundDefault(resolve map[string]string) string {
	if id := resolve["__default__"]; id != "" {
		return "$" + id + ".canonical"
	}
	return ""
}

func argsFor(tool string, slots map[string]any, question string, resolve map[string]string, slot string) map[string]any {
	switch tool {
	case "sc_resolve_name":
		args := map[string]any{"text": slotText(slots, slot, question)}
		// Per-slot resolves must stay on their kind. Exact aliases in the live
		// DB can point at an unrelated kind (alias Checkmate -> a terminal while
		// the mission graph targets the location); a kind hint avoids that.
		kind := ""
		switch slot {
		case "ship", "commodity", "terminal", "location", "faction", "blueprint", "item":
			kind = slot
		case "entity":
			kind = anyx.String(slots["entity_kind"])
		case "query":
			kind = ""
		default:
			kind = anyx.String(slots["kind"])
		}
		if kind != "" {
			args["kind"] = kind
		}
		return args
	case "sc_entity_facts":
		name := boundCanonical(resolve, "ship", "faction", "blueprint", "item", "entity")
		if name == "" {
			name = boundDefault(resolve)
		}
		if name == "" {
			name = anyx.FirstField(slots, "ship", "faction", "blueprint", "item", "entity")
		}
		if name == "" {
			name = resolveText(slots, question)
		}
		args := map[string]any{"name_or_id": name, "detail": "compact"}
		if v := anyx.String(slots["kind"]); v != "" {
			args["kind"] = v
		}
		return args
	case "sc_list_missions":
		args := map[string]any{}
		faction := boundCanonical(resolve, "faction")
		if faction == "" && slotPresent(slots, "faction") {
			faction = boundDefault(resolve)
		}
		if faction == "" {
			faction = anyx.String(slots["faction"])
		}
		if faction != "" {
			args["faction"] = faction
		}
		rank := missionRankKeyword(anyx.String(slots["rank"]), anyx.String(slots["rank_keyword"]), anyx.String(slots["activity"]))
		if rank != "" {
			args["rank_keyword"] = rank
		}
		if slots["system"] != nil {
			args["system"] = slots["system"]
		}
		if slots["limit"] != nil {
			args["limit"] = slots["limit"]
		}
		return args
	case "sc_best_prices":
		commodity := boundCanonical(resolve, "commodity")
		if commodity == "" {
			commodity = boundDefault(resolve)
		}
		if commodity == "" {
			commodity = anyx.String(slots["commodity"])
		}
		if commodity == "" {
			commodity = resolveText(slots, question)
		}
		side := anyx.String(slots["side"])
		if strings.TrimSpace(side) == "" {
			side = "sell"
		}
		args := map[string]any{
			"commodity": commodity,
			"side":      side,
		}
		if slots["system"] != nil {
			args["system"] = slots["system"]
		}
		if slots["limit"] != nil {
			args["limit"] = slots["limit"]
		}
		return args
	case "sc_terminal_prices":
		terminal := boundCanonical(resolve, "terminal", "location")
		if terminal == "" && slotPresent(slots, "terminal") {
			terminal = boundDefault(resolve)
		}
		if terminal == "" {
			terminal = anyx.FirstField(slots, "terminal", "location")
		}
		if terminal == "" {
			terminal = resolveText(slots, question)
		}
		args := map[string]any{"terminal": terminal}
		if slots["side"] != nil {
			args["side"] = slots["side"]
		}
		if slots["limit"] != nil {
			args["limit"] = slots["limit"]
		}
		return args
	case "sc_search_docs":
		q := ""
		for _, key := range []string{"query", "topic", "event", "activity", "goal", "entity", "location", "terminal"} {
			if v := anyx.String(slots[key]); v != "" {
				q = docsQuery(v, question)
				break
			}
		}
		if q == "" {
			q = docsQuery("", question)
		}
		args := map[string]any{"query": q}
		if slots["limit"] != nil {
			args["limit"] = slots["limit"]
		}
		return args
	case "sc_query_relations":
		entity := boundCanonical(resolve, "entity")
		if entity == "" {
			entity = boundCanonical(resolve, "location", "terminal", "commodity", "item", "faction", "mission", "blueprint")
		}
		if entity == "" {
			entity = boundDefault(resolve)
		}
		if entity == "" {
			entity = resolveText(slots, question)
		}
		args := map[string]any{"entity": entity}
		if v := anyx.String(slots["entity_kind"]); v != "" {
			args["entity_kind"] = v
		}
		if v := anyx.String(slots["rel_type"]); v != "" {
			args["rel_type"] = v
		}
		if v := anyx.String(slots["direction"]); v != "" {
			args["direction"] = v
		}
		if slots["system"] != nil {
			args["system"] = slots["system"]
		}
		if slots["limit"] != nil {
			args["limit"] = slots["limit"]
		}
		return args
	case "sc_filter_entities":
		kind := anyx.String(slots["kind"])
		if kind == "" {
			kind = "ship"
		}
		args := map[string]any{"kind": kind}
		for _, key := range []string{"manufacturer", "career", "system", "sort_by"} {
			if v := anyx.String(slots[key]); v != "" {
				args[key] = v
			}
		}
		for _, key := range []string{"min_cargo_scu", "max_price"} {
			if v, ok := slots[key]; ok && v != nil {
				args[key] = v
			}
		}
		if args["max_price"] == nil && kind == "blueprint" {
			if v, ok := slots["max_craft_seconds"]; ok && v != nil {
				args["max_price"] = v
			}
		}
		if b, ok := slots["buyable_only"].(bool); ok && b {
			args["buyable_only"] = true
		}
		if slots["limit"] != nil {
			args["limit"] = slots["limit"]
		}
		return args
	case "sc_locations":
		args := map[string]any{}
		if q := anyx.FirstField(slots, "location", "terminal", "query"); q != "" {
			args["query"] = q
		}
		for _, key := range []string{"system", "location_type"} {
			if v := anyx.String(slots[key]); v != "" {
				args[key] = v
			}
		}
		if slots["limit"] != nil {
			args["limit"] = slots["limit"]
		}
		return args
	case "sc_blueprint_chain":
		name := boundCanonical(resolve, "blueprint", "item")
		if name == "" {
			name = boundDefault(resolve)
		}
		if name == "" {
			name = anyx.FirstField(slots, "blueprint", "item")
		}
		if name == "" {
			name = resolveText(slots, question)
		}
		return map[string]any{"blueprint": name}
	case "sc_data_freshness":
		return map[string]any{}
	case "sc_query_plan":
		args := map[string]any{"question": question}
		hint := resolveText(slots, question)
		if hint != "" && hint != question {
			args["hint_entity"] = hint
		}
		return args
	default:
		return map[string]any{}
	}
}

func strOr(v any, fallback string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return fallback
}

func contains(xs []string, want string) bool {
	for _, x := range xs {
		if x == want {
			return true
		}
	}
	return false
}

func remove(xs []string, drop string) []string {
	out := []string{}
	for _, x := range xs {
		if x != drop {
			out = append(out, x)
		}
	}
	return out
}
