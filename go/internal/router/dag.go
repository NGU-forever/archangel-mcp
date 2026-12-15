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
	"buyable_only": {}, "manufacturer": {}, "exclude_manufacturer": {}, "career": {},
	"system": {}, "side": {}, "exclude_illegal": {}, "round_trip": {}, "same_system_only": {},
	"max_budget": {}, "cargo_scu": {},
	"location_type": {}, "sort_by": {}, "rel_type": {}, "direction": {}, "entity": {},
	"item_type": {}, "size": {}, "grade": {}, "class": {},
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
	Nodes       []CallNode       `json:"-"`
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

	var calls []CallNode
	if nodes := anyx.Maps(pb["nodes"]); len(nodes) > 0 {
		calls = expandNodeCalls(nodes, cleaned, question)
	} else {
		calls = expandLegacyCalls(pb, key, cleaned, question)
	}
	calls = postProcessCalls(calls, key, cleaned)
	callMaps := make([]map[string]any, 0, len(calls))
	for _, n := range calls {
		callMaps = append(callMaps, n.ToMap())
	}

	if replanCount < 0 {
		replanCount = 0
	}
	return RoutePlan{
		Primary:     key,
		Slots:       cleaned,
		Question:    question,
		Calls:       callMaps,
		Nodes:       calls,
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
		"location_type", "sort_by", "item_type", "size", "grade", "class",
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
func expandNodeCalls(nodes []map[string]any, slots map[string]any, question string) []CallNode {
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

	calls := []CallNode{}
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
		calls = append(calls, CallNode{ID: id, Tool: tool, Args: args, Needs: needs})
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
func expandLegacyCalls(pb map[string]any, key string, slots map[string]any, question string) []CallNode {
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

	calls := []CallNode{}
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
		calls = append(calls, CallNode{ID: cid, Tool: tool, Args: args, Needs: needs})
	}
	return calls
}

// postProcessCalls applies the cross-playbook safety rules that the DAG must
// keep regardless of whether it came from nodes or legacy tools.
func postProcessCalls(calls []CallNode, key string, slots map[string]any) []CallNode {
	out := make([]CallNode, 0, len(calls))
	for _, c := range calls {
		tool := c.Tool
		args := c.Args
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
				c.Needs = []string{}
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
		c.Args = args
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
