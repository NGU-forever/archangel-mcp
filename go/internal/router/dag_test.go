package router

import (
	"testing"
)

func TestExpandDAGTrade(t *testing.T) {
	plan, err := ExpandDAG("黄金哪里卖", "trade", map[string]any{
		"commodity": "黄金",
		"side":      "sell",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Primary != "trade" {
		t.Fatalf("primary=%s", plan.Primary)
	}
	tools := map[string]bool{}
	for _, c := range plan.Calls {
		tools[c["tool"].(string)] = true
	}
	if !tools["sc_best_prices"] {
		t.Fatalf("expected sc_best_prices in %#v", plan.Calls)
	}
	if tools["sc_answer"] {
		t.Fatal("sc_answer should be skipped in worker DAG")
	}
	if tools["sc_terminal_prices"] {
		t.Fatal("terminal_prices should drop without terminal slot")
	}
}

func TestValidateRoutePreservesRoutingMetaSlots(t *testing.T) {
	key, slots := ValidateRoute("other", map[string]any{
		"query_shape":          "AttributeFilter",
		"kind":                 "ship",
		"min_cargo_scu":        100.0,
		"max_price":            3000000.0,
		"max_craft_seconds":    300.0,
		"buyable_only":         true,
		"manufacturer":         "Anvil",
		"career":               "Cargo",
		"location_type":        "terminal",
		"sort_by":              "cargo_scu",
		"rel_type":             "blueprint_requires",
		"direction":            "inbound",
		"entity":               "Gold",
		"location":             "Checkmate",
		"system":               "stanton",
		"can_be_shared":        true,
		"has_blueprint_reward": true,
		"bogus_slot":           "must-be-stripped",
	})
	if key != "other" {
		t.Fatalf("key=%s", key)
	}
	for _, want := range []string{
		"query_shape", "kind", "min_cargo_scu", "max_price", "max_craft_seconds",
		"buyable_only", "manufacturer", "career", "location_type", "sort_by",
		"rel_type", "direction", "entity", "location", "system",
		"can_be_shared", "has_blueprint_reward",
	} {
		if _, ok := slots[want]; !ok {
			t.Errorf("slot %q was stripped: %#v", want, slots)
		}
	}
	if _, ok := slots["bogus_slot"]; ok {
		t.Fatalf("unknown slot was preserved: %#v", slots)
	}
}

// callByID indexes DAG calls for order-independent assertions.
func callByID(plan RoutePlan, id string) map[string]any {
	for _, c := range plan.Calls {
		if c["id"] == id {
			return c
		}
	}
	return nil
}

func callTools(plan RoutePlan) []string {
	out := []string{}
	for _, c := range plan.Calls {
		if s, ok := c["tool"].(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func callArgs(t *testing.T, call map[string]any) map[string]any {
	t.Helper()
	if call == nil {
		t.Fatal("missing call")
	}
	args, ok := call["args"].(map[string]any)
	if !ok {
		t.Fatalf("call args missing: %#v", call)
	}
	return args
}

func callNeeds(t *testing.T, call map[string]any) []string {
	t.Helper()
	if call == nil {
		t.Fatal("missing call")
	}
	needs, ok := call["needs"].([]string)
	if !ok {
		t.Fatalf("call needs missing: %#v", call)
	}
	return needs
}

func TestExpandDAGMultiSlotPriceBindsIndependently(t *testing.T) {
	plan, err := ExpandDAG("黄金在 Area18 什么价", "trade", map[string]any{
		"commodity":   "Gold",
		"terminal":    "Area 18 TDD",
		"side":        "sell",
		"query_shape": "CompositeChain",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	rCommodity := callByID(plan, "r_commodity")
	rTerminal := callByID(plan, "r_terminal")
	if rCommodity == nil || rTerminal == nil {
		t.Fatalf("missing per-slot resolve nodes: %#v", plan.Calls)
	}
	if got := callArgs(t, rCommodity)["text"]; got != "Gold" {
		t.Fatalf("r_commodity text=%v", got)
	}
	if got := callArgs(t, rTerminal)["text"]; got != "Area 18 TDD" {
		t.Fatalf("r_terminal text=%v", got)
	}
	best := callByID(plan, "best_prices")
	term := callByID(plan, "term_prices")
	if got := callArgs(t, best)["commodity"]; got != "$r_commodity.canonical" {
		t.Fatalf("best_prices commodity=%v", got)
	}
	if got := callArgs(t, term)["terminal"]; got != "$r_terminal.canonical" {
		t.Fatalf("term_prices terminal=%v", got)
	}
	if got := callNeeds(t, best); len(got) != 1 || got[0] != "r_commodity" {
		t.Fatalf("best_prices needs=%v", got)
	}
	if got := callNeeds(t, term); len(got) != 1 || got[0] != "r_terminal" {
		t.Fatalf("term_prices needs=%v", got)
	}
	if callByID(plan, "r1") != nil {
		t.Fatal("multi-slot DAG must not fall back to the shared r1 node")
	}
}

func TestExpandDAGWhenPredicatesSelectShipNodes(t *testing.T) {
	withShip, err := ExpandDAG("卡拉克货舱多大", "ship_stats", map[string]any{
		"ship":        "Anvil Carrack",
		"query_shape": "EntityLookup",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if callByID(withShip, "facts") == nil || callByID(withShip, "filter") != nil {
		t.Fatalf("ship lookup nodes=%v", callTools(withShip))
	}
	if got := callArgs(t, callByID(withShip, "facts"))["name_or_id"]; got != "$r_ship.canonical" {
		t.Fatalf("facts name_or_id=%v", got)
	}

	filterOnly, err := ExpandDAG("100 SCU 以上的船", "ship_stats", map[string]any{
		"kind":          "ship",
		"min_cargo_scu": 100.0,
		"query_shape":   "AttributeFilter",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if callByID(filterOnly, "filter") == nil || callByID(filterOnly, "facts") != nil {
		t.Fatalf("filter nodes=%v", callTools(filterOnly))
	}
	if got := callArgs(t, callByID(filterOnly, "filter"))["min_cargo_scu"]; got != 100.0 {
		t.Fatalf("filter min_cargo_scu=%v", got)
	}
}

func TestExpandDAGInfersQueryShape(t *testing.T) {
	filter, err := ExpandDAG("", "ship_stats", map[string]any{"min_cargo_scu": 100.0}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := filter.Slots["query_shape"]; got != "AttributeFilter" {
		t.Fatalf("inferred shape=%v", got)
	}
	if callByID(filter, "filter") == nil {
		t.Fatalf("AttributeFilter did not activate filter node: %v", callTools(filter))
	}

	named, err := ExpandDAG("", "blueprint", map[string]any{
		"blueprint": "Test BP", "max_craft_seconds": 300.0,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := named.Slots["query_shape"]; got == "AttributeFilter" {
		t.Fatalf("named blueprint must not infer AttributeFilter: %v", got)
	}

	rel, err := ExpandDAG("", "blueprint", map[string]any{
		"entity": "Gold", "rel_type": "blueprint_requires", "direction": "inbound",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := rel.Slots["query_shape"]; got != "RelationTraversal" {
		t.Fatalf("inferred shape=%v", got)
	}
	if callByID(rel, "relations") == nil || callByID(rel, "chain") != nil {
		t.Fatalf("relation nodes=%v", callTools(rel))
	}
}

func TestExpandDAGArgsForNewTools(t *testing.T) {
	plan, err := ExpandDAG("", "other", map[string]any{
		"kind":              "blueprint",
		"max_craft_seconds": 300.0,
		"buyable_only":      true,
		"query_shape":       "AttributeFilter",
		"system":            "stanton",
		"location_type":     "terminal",
		"limit":             7,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	filter := callByID(plan, "filter")
	if filter == nil {
		t.Fatalf("missing filter node: %v", callTools(plan))
	}
	args := callArgs(t, filter)
	if got := args["kind"]; got != "blueprint" {
		t.Fatalf("kind=%v", got)
	}
	if got := args["max_price"]; got != 300.0 {
		t.Fatalf("max_craft_seconds must map to max_price for blueprints: %v", got)
	}
	if got := args["buyable_only"]; got != true {
		t.Fatalf("buyable_only=%v", got)
	}
	if got := args["limit"]; got != 7 {
		t.Fatalf("limit=%v", got)
	}

	locPlan, err := ExpandDAG("Stanton 有哪些交易终端", "other", map[string]any{
		"kind":          "location",
		"query_shape":   "AttributeFilter",
		"system":        "stanton",
		"location_type": "terminal",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	loc := callByID(locPlan, "locations")
	if loc == nil {
		t.Fatalf("missing locations node: %v", callTools(locPlan))
	}
	if got := callArgs(t, loc)["system"]; got != "stanton" {
		t.Fatalf("locations system=%v", got)
	}
	if got := callArgs(t, loc)["location_type"]; got != "terminal" {
		t.Fatalf("locations location_type=%v", got)
	}
}

func TestExpandDAGTerminalPricesFallsBackToLocation(t *testing.T) {
	plan, err := ExpandDAG("黄金在 Area18 什么价", "trade", map[string]any{
		"commodity":   "Gold",
		"location":    "Area 18 TDD",
		"query_shape": "CompositeChain",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	term := callByID(plan, "term_prices_location")
	if term == nil {
		t.Fatalf("missing location-derived terminal prices node: %v", callTools(plan))
	}
	if got := callArgs(t, term)["terminal"]; got != "$r_location.canonical" {
		t.Fatalf("terminal from location=%v", got)
	}
}

func TestExpandDAGLegacyToolsWithoutNodes(t *testing.T) {
	plan, err := ExpandDAG("Carrack 改装", "loadout", map[string]any{
		"ship": "Anvil Carrack",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if callByID(plan, "r1") == nil {
		t.Fatalf("legacy playbook must keep r1: %v", plan.Calls)
	}
	facts := callByID(plan, "facts")
	if facts != nil {
		// Node path only; the legacy path names calls c1..cN.
		t.Fatalf("legacy playbook unexpectedly used node ids: %v", plan.Calls)
	}
	found := false
	for _, c := range plan.Calls {
		if c["tool"] != "sc_entity_facts" {
			continue
		}
		found = true
		if got := callArgs(t, c)["name_or_id"]; got != "$r1.canonical" {
			t.Fatalf("legacy binding=%v", got)
		}
		if needs := callNeeds(t, c); len(needs) != 1 || needs[0] != "r1" {
			t.Fatalf("legacy needs=%v", needs)
		}
	}
	if !found {
		t.Fatalf("legacy entity_facts missing: %v", plan.Calls)
	}
}

func TestNodeWhenMatchesEntityKinds(t *testing.T) {
	when := map[string]any{"entity_kinds": []any{"location", "terminal"}}
	if !nodeWhenMatches(when, map[string]any{"kind": "location"}) {
		t.Fatal("slots.kind=location should match")
	}
	if nodeWhenMatches(when, map[string]any{"kind": "ship"}) {
		t.Fatal("slots.kind=ship must not match")
	}
	if !nodeWhenMatches(map[string]any{"missing_slots": []any{"ship"}}, map[string]any{"kind": "ship"}) {
		t.Fatal("missing ship should match")
	}
	if nodeWhenMatches(map[string]any{"missing_slots": []any{"ship"}}, map[string]any{"ship": "Anvil Carrack"}) {
		t.Fatal("present ship must not match missing_slots")
	}
}

func TestExpandDAGRelationArgsBindEntitySlot(t *testing.T) {
	plan, err := ExpandDAG("Bexalite 可以用来制造哪些蓝图", "blueprint", map[string]any{
		"entity":      "Bexalite",
		"entity_kind": "commodity",
		"rel_type":    "blueprint_requires",
		"direction":   "inbound",
		"query_shape": "RelationTraversal",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	rel := callByID(plan, "relations")
	if rel == nil {
		t.Fatalf("missing relations node: %v", callTools(plan))
	}
	args := callArgs(t, rel)
	if got := args["entity"]; got != "$r_entity.canonical" {
		t.Fatalf("relations entity=%v", got)
	}
	if got := args["rel_type"]; got != "blueprint_requires" {
		t.Fatalf("rel_type=%v", got)
	}
	if got := args["direction"]; got != "inbound" {
		t.Fatalf("direction=%v", got)
	}
	if got := args["entity_kind"]; got != "commodity" {
		t.Fatalf("entity_kind=%v", got)
	}
	resolve := callByID(plan, "r_entity")
	if resolve == nil {
		t.Fatalf("missing r_entity resolve: %v", plan.Calls)
	}
	if got := callArgs(t, resolve)["kind"]; got != "commodity" {
		t.Fatalf("resolve kind hint=%v", got)
	}
	if callByID(plan, "r_blueprint") != nil {
		t.Fatal("relation traversal must not resolve an empty blueprint slot")
	}
}

func TestExpandDAGBlueprintChainArgsBindSlot(t *testing.T) {
	plan, err := ExpandDAG("Test BP 蓝图配方", "blueprint", map[string]any{
		"blueprint":   "Test BP",
		"query_shape": "CompositeChain",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	chain := callByID(plan, "chain")
	if chain == nil {
		t.Fatalf("missing chain node: %v", callTools(plan))
	}
	if got := callArgs(t, chain)["blueprint"]; got != "$r_blueprint.canonical" {
		t.Fatalf("chain blueprint=%v", got)
	}
}

func TestExpandDAGLocationsArgsUseScope(t *testing.T) {
	plan, err := ExpandDAG("Area18 有哪些地点和交易终端", "other", map[string]any{
		"kind":        "location",
		"terminal":    "Area 18 TDD",
		"query_shape": "AttributeFilter",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	loc := callByID(plan, "locations")
	if loc == nil {
		t.Fatalf("missing locations node: %v", callTools(plan))
	}
	args := callArgs(t, loc)
	if got := args["query"]; got != "Area 18 TDD" {
		t.Fatalf("locations query=%v", got)
	}
	if _, ok := args["location_type"]; ok {
		t.Fatalf("mixed listing must not pin location_type: %v", args)
	}
}

func TestNodeWhenMatchesExcludeAndAny(t *testing.T) {
	when := map[string]any{
		"shapes":         []any{"CompositeChain", "EntityLookup"},
		"exclude_shapes": []any{"RelationTraversal"},
		"has_any_slots":  []any{"terminal", "location"},
	}
	if !nodeWhenMatches(when, map[string]any{"query_shape": "CompositeChain", "terminal": "Area 18 TDD"}) {
		t.Fatal("CompositeChain + terminal should match")
	}
	if nodeWhenMatches(when, map[string]any{"query_shape": "RelationTraversal", "terminal": "Area 18 TDD"}) {
		t.Fatal("exclude_shapes must reject RelationTraversal")
	}
	if nodeWhenMatches(when, map[string]any{"query_shape": "CompositeChain", "ship": "Anvil Carrack"}) {
		t.Fatal("has_any_slots must require one of terminal/location")
	}
}
