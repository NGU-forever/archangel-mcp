package router

import (
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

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
		return argsForResolveName(slots, question, slot)
	case "sc_entity_facts":
		return argsForEntityFacts(slots, question, resolve)
	case "sc_list_missions":
		return argsForListMissions(slots, resolve)
	case "sc_best_prices":
		return argsForBestPrices(slots, question, resolve)
	case "sc_terminal_prices":
		return argsForTerminalPrices(slots, question, resolve)
	case "sc_search_docs":
		return argsForSearchDocs(slots, question)
	case "sc_query_relations":
		return argsForQueryRelations(slots, question, resolve)
	case "sc_filter_entities":
		return argsForFilterEntities(slots)
	case "sc_locations":
		return argsForLocations(slots)
	case "sc_blueprint_chain":
		return argsForBlueprintChain(slots, question, resolve)
	case "sc_data_freshness":
		return map[string]any{}
	case "sc_query_plan":
		return argsForQueryPlan(slots, question)
	default:
		return map[string]any{}
	}
}

func argsForResolveName(slots map[string]any, question, slot string) map[string]any {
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
}

func argsForEntityFacts(slots map[string]any, question string, resolve map[string]string) map[string]any {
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
}

func argsForListMissions(slots map[string]any, resolve map[string]string) map[string]any {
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
	copyOptionalSlots(args, slots, "system", "limit")
	return args
}

func argsForBestPrices(slots map[string]any, question string, resolve map[string]string) map[string]any {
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
	copyOptionalSlots(args, slots, "system", "limit")
	return args
}

func argsForTerminalPrices(slots map[string]any, question string, resolve map[string]string) map[string]any {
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
	copyOptionalSlots(args, slots, "side", "limit")
	return args
}

func argsForSearchDocs(slots map[string]any, question string) map[string]any {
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
	copyOptionalSlots(args, slots, "limit")
	return args
}

func argsForQueryRelations(slots map[string]any, question string, resolve map[string]string) map[string]any {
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
	for _, key := range []string{"entity_kind", "rel_type", "direction"} {
		if v := anyx.String(slots[key]); v != "" {
			args[key] = v
		}
	}
	copyOptionalSlots(args, slots, "system", "limit")
	return args
}

func argsForFilterEntities(slots map[string]any) map[string]any {
	kind := anyx.String(slots["kind"])
	if kind == "" {
		kind = "ship"
	}
	args := map[string]any{"kind": kind}
	for _, key := range []string{"manufacturer", "exclude_manufacturer", "career", "system", "sort_by"} {
		if v := anyx.String(slots[key]); v != "" {
			args[key] = v
		}
	}
	copyOptionalSlots(args, slots, "min_cargo_scu", "max_price", "item_type", "size", "grade", "class")
	if args["max_price"] == nil && kind == "blueprint" {
		copyOptionalSlots(args, slots, "max_craft_seconds")
		if v, ok := args["max_craft_seconds"]; ok {
			args["max_price"] = v
			delete(args, "max_craft_seconds")
		}
	}
	if b, ok := slots["buyable_only"].(bool); ok && b {
		args["buyable_only"] = true
	}
	copyOptionalSlots(args, slots, "limit")
	return args
}

func argsForLocations(slots map[string]any) map[string]any {
	args := map[string]any{}
	if q := anyx.FirstField(slots, "location", "terminal", "query"); q != "" {
		args["query"] = q
	}
	for _, key := range []string{"system", "location_type"} {
		if v := anyx.String(slots[key]); v != "" {
			args[key] = v
		}
	}
	copyOptionalSlots(args, slots, "limit")
	return args
}

func argsForBlueprintChain(slots map[string]any, question string, resolve map[string]string) map[string]any {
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
}

func argsForQueryPlan(slots map[string]any, question string) map[string]any {
	args := map[string]any{"question": question}
	hint := resolveText(slots, question)
	if hint != "" && hint != question {
		args["hint_entity"] = hint
	}
	return args
}

func copyOptionalSlots(dst, src map[string]any, keys ...string) {
	for _, key := range keys {
		if v, ok := src[key]; ok && v != nil {
			dst[key] = v
		}
	}
}
