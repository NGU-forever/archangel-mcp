package query

import (
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// anchorEntityKinds are the kinds that name the subject of a question. A
// location/terminal bucket alone is filter scope, not an anchor: 「Stanton
// 有哪些交易终端」and 「Stanton 货舱 100 SCU 以上的船」must stay AttributeFilter
// even though "Stanton"/"Area18" resolve into EntitiesByKind["location"].
var anchorEntityKinds = []string{"ship", "commodity", "blueprint", "faction", "mission", "item"}

func hasQueryAnchor(ctx ExtractedContext) bool {
	for _, kind := range anchorEntityKinds {
		if len(ctx.EntitiesByKind[kind]) > 0 {
			return true
		}
	}
	return false
}

// hasLocationScope reports whether the only resolved entities are locations or
// terminals acting as a filter scope.
func hasLocationScope(ctx ExtractedContext) bool {
	return len(ctx.EntitiesByKind["location"]) > 0 || len(ctx.EntitiesByKind["terminal"]) > 0
}

// hasQueryAnchorForScope is hasQueryAnchor with one exception: on a mixed
// location/terminal listing, an incidental mission match (e.g. the live DB's
// alias Area18 -> Tutorial_Part1_Area18) is not a real question anchor. It only
// counts when the mission's canonical/zh name is actually mentioned verbatim.
func hasQueryAnchorForScope(ctx ExtractedContext) bool {
	for _, kind := range []string{"ship", "commodity", "blueprint", "faction", "item"} {
		if len(ctx.EntitiesByKind[kind]) > 0 {
			return true
		}
	}
	if len(ctx.EntitiesByKind["mission"]) == 0 {
		return false
	}
	if !hasLocationListingCue(ctx.Question, ctx.Constraints) {
		return true
	}
	return anyEntityMentioned(ctx.EntitiesByKind["mission"], ctx.Question)
}

func anyEntityMentioned(ents []map[string]any, question string) bool {
	lower := strings.ToLower(question)
	for _, e := range ents {
		for _, key := range []string{"canonical_name", "display_zh", "zh"} {
			name := strings.ToLower(strings.TrimSpace(anyx.String(e[key])))
			if name != "" && strings.Contains(lower, name) {
				return true
			}
		}
	}
	return false
}

// isMultiEntityPriceQuery is the commodity + terminal/location cross-query,
// e.g. 「黄金在 Area18 什么价」. It must remain CompositeChain so both
// sc_best_prices and sc_terminal_prices run.
func isMultiEntityPriceQuery(ctx ExtractedContext) bool {
	return len(ctx.EntitiesByKind["commodity"]) > 0 &&
		(len(ctx.EntitiesByKind["terminal"]) > 0 || len(ctx.EntitiesByKind["location"]) > 0)
}

func classifyQueryShape(ctx ExtractedContext) QueryShape {
	if !hasCanonicalBuckets(ctx.EntitiesByKind) && len(ctx.EntitiesByKind["dictionary_term"]) > 0 {
		return ShapeDictionaryOrGuide
	}
	if ctx.RelCue.Active {
		return ShapeRelationTraversal
	}
	// Item attribute filters ("S2 军用 A 级护盾有哪些") must stay a filter even
	// when a generic shortcode like S2 happened to bind one concrete item.
	if hasItemFilterConstraints(ctx.Constraints) && hasFilterConstraints(ctx.Constraints, ctx.Question) {
		return ShapeAttributeFilter
	}
	// Commodity + terminal/location is a price cross-query; check it before the
	// location-scope filter so it keeps its parallel sc_terminal_prices node.
	if isMultiEntityPriceQuery(ctx) {
		return ShapeCompositeChain
	}
	if !hasQueryAnchorForScope(ctx) &&
		(hasLocationScope(ctx) || hasLocationListingCue(ctx.Question, ctx.Constraints)) &&
		hasFilterConstraints(ctx.Constraints, ctx.Question) {
		return ShapeAttributeFilter
	}
	if isCompositeChain(ctx) {
		return ShapeCompositeChain
	}
	if !hasCanonicalBuckets(ctx.EntitiesByKind) && hasFilterConstraints(ctx.Constraints, ctx.Question) {
		return ShapeAttributeFilter
	}
	return ShapeEntityLookup
}

func isCompositeChain(ctx ExtractedContext) bool {
	kinds := 0
	for _, kind := range []string{"ship", "commodity", "terminal", "location", "faction", "blueprint", "item", "mission"} {
		if len(ctx.EntitiesByKind[kind]) > 0 {
			kinds++
		}
	}
	// location+terminal-only questions are listing scope (handled as
	// AttributeFilter above), not a multi-entity chain.
	if kinds >= 2 && !(!hasQueryAnchor(ctx) && onlyLocationScopeBuckets(ctx)) {
		return true
	}
	if len(ctx.EntitiesByKind["blueprint"]) > 0 && boolConstraint(ctx.Constraints, "wants_materials") {
		return true
	}
	if len(ctx.EntitiesByKind["commodity"]) > 0 && boolConstraint(ctx.Constraints, "wants_materials") {
		return true
	}
	if (len(ctx.EntitiesByKind["faction"]) > 0 || len(ctx.EntitiesByKind["mission"]) > 0) &&
		missionMoneyRE.MatchString(ctx.Question) {
		return true
	}
	return false
}

func onlyLocationScopeBuckets(ctx ExtractedContext) bool {
	for _, kind := range []string{"ship", "commodity", "blueprint", "faction", "mission", "item"} {
		if len(ctx.EntitiesByKind[kind]) > 0 {
			return false
		}
	}
	return len(ctx.EntitiesByKind["location"]) > 0 || len(ctx.EntitiesByKind["terminal"]) > 0
}

func hasFilterConstraints(constraints map[string]any, question string) bool {
	for _, key := range []string{
		"min_cargo_scu", "max_price", "max_craft_seconds", "buyable_only",
		"location_type", "can_be_shared", "has_blueprint_reward", "sort_by",
		"item_type", "size", "grade", "class",
	} {
		if _, ok := constraints[key]; ok {
			return true
		}
	}
	// A mixed 「地点和交易终端」listing has no location_type (so sc_locations can
	// return both), but is still an AttributeFilter listing request.
	if hasLocationListingCue(question, constraints) {
		return true
	}
	if !filterIntentRE.MatchString(question) {
		return false
	}
	for _, key := range []string{"manufacturer", "career", "system"} {
		if _, ok := constraints[key]; ok {
			return true
		}
	}
	return false
}

func boolConstraint(constraints map[string]any, key string) bool {
	v, ok := constraints[key]
	if !ok {
		return false
	}
	b, ok := v.(bool)
	return ok && b
}

func deriveFilterKind(ctx ExtractedContext) string {
	if _, ok := ctx.Constraints["location_type"]; ok {
		return "location"
	}
	if _, ok := ctx.Constraints["max_craft_seconds"]; ok {
		return "blueprint"
	}
	if strings.Contains(ctx.Question, "蓝图") || strings.Contains(strings.ToLower(ctx.Question), "blueprint") {
		return "blueprint"
	}
	// v0.2 Module 2 item filters must win over generic blueprint aliases (e.g.
	// FR-76 aliased as "护盾") and over the max_price ship path.
	if ctx.Constraints["item_type"] != nil || ctx.Constraints["size"] != nil ||
		ctx.Constraints["grade"] != nil || ctx.Constraints["class"] != nil {
		return "item"
	}
	if len(ctx.EntitiesByKind["blueprint"]) > 0 {
		return "blueprint"
	}
	if boolConstraint(ctx.Constraints, "can_be_shared") ||
		boolConstraint(ctx.Constraints, "has_blueprint_reward") ||
		strings.Contains(ctx.Question, "任务") {
		return "mission"
	}
	// Ship constraints must win over a location scope: 「Stanton 货舱 100 SCU
	// 以上的船」resolves Stanton into the location bucket but asks for ships.
	if len(ctx.EntitiesByKind["ship"]) > 0 ||
		ctx.Constraints["career"] != nil ||
		ctx.Constraints["manufacturer"] != nil ||
		ctx.Constraints["min_cargo_scu"] != nil ||
		ctx.Constraints["max_price"] != nil ||
		boolConstraint(ctx.Constraints, "buyable_only") ||
		strings.Contains(ctx.Question, "船") ||
		strings.Contains(ctx.Question, "飞船") {
		return "ship"
	}
	// Location/terminal scope listing (including a mixed 「地点和交易终端」list
	// whose location_type is deliberately empty) targets sc_locations.
	if hasLocationScope(ctx) || hasLocationListingCue(ctx.Question, ctx.Constraints) {
		return "location"
	}
	return ""
}

func inferShipLookup(ctx ExtractedContext) bool {
	// Only a resolved ship justifies promoting an otherwise generic lookup to
	// ship_stats. A bare career word (e.g. 「采矿船货舱多大」) must not, because
	// there is no ship entity to fetch facts for.
	return len(ctx.EntitiesByKind["ship"]) > 0
}

func buildRouteSlots(compat map[string]any, ctx ExtractedContext, shape QueryShape, filterKind string) map[string]any {
	out := copySlots(compat)
	if _, exists := out["query_shape"]; !exists {
		out["query_shape"] = string(shape)
	}
	for _, kind := range []string{"ship", "commodity", "terminal", "location", "faction", "blueprint", "item", "mission"} {
		name := firstEntityName(ctx.EntitiesByKind[kind])
		if name == "" {
			continue
		}
		if _, exists := out[kind]; !exists {
			out[kind] = name
		}
	}
	// Note: a mission bucket hit is kept in slots["mission"] but deliberately
	// not copied into slots["activity"]. "activity" feeds rank_keyword, and a
	// fuzzy mission title there would narrow a faction listing to one row.
	for key, value := range ctx.Constraints {
		if _, exists := out[key]; !exists {
			out[key] = value
		}
	}
	// DictionaryOrGuide gets a concrete query slot so sc_resolve_name and
	// sc_search_docs have something to look up without stuffing the term into
	// ship/blueprint slots.
	if shape == ShapeDictionaryOrGuide || len(ctx.EntitiesByKind["dictionary_term"]) > 0 {
		if _, exists := out["query"]; !exists {
			term := firstEntityName(ctx.EntitiesByKind["dictionary_term"])
			if term == "" {
				term = strings.TrimSpace(ctx.Question)
			}
			if term != "" {
				out["query"] = term
			}
		}
	}
	if ctx.RelCue.Active {
		out["rel_type"] = ctx.RelCue.RelType
		out["direction"] = ctx.RelCue.Direction
		if _, exists := out["entity_kind"]; !exists {
			out["entity_kind"] = ctx.RelCue.EntityKey
		}
		if src := firstEntityName(ctx.EntitiesByKind[ctx.RelCue.EntityKey]); src != "" {
			out["entity"] = src
		}
		switch ctx.RelCue.RelType {
		case "blueprint_requires":
			out["kind"] = "blueprint"
		case "mission_location":
			out["kind"] = "mission"
			if src := firstEntityName(ctx.EntitiesByKind["location"]); src != "" {
				out["location"] = src
			} else if src := firstEntityName(ctx.EntitiesByKind["terminal"]); src != "" {
				out["location"] = src
			}
		case "mission_spawns_ship":
			out["kind"] = "ship"
		}
	} else if shape == ShapeAttributeFilter && filterKind != "" {
		if _, exists := out["kind"]; !exists {
			out["kind"] = filterKind
		}
	}
	return out
}

func copySlots(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func firstEntityName(ents []map[string]any) string {
	for _, e := range ents {
		if name := anyx.String(e["canonical_name"]); name != "" {
			return name
		}
	}
	return ""
}

func routeConfidence(shape QueryShape, primary string, entities []map[string]any) string {
	switch shape {
	case ShapeAttributeFilter, ShapeRelationTraversal:
		return "high"
	case ShapeCompositeChain, ShapeDictionaryOrGuide:
		return "medium"
	default:
		if len(entities) > 0 || primary != "other" {
			return "high"
		}
		return "low"
	}
}

func routeReason(shape QueryShape, primary string, ctx ExtractedContext, filterKind string) string {
	base := fmt.Sprintf("shape=%s primary=%s", shape, primary)
	switch shape {
	case ShapeAttributeFilter:
		if filterKind != "" {
			return base + "; kind=" + filterKind
		}
	case ShapeRelationTraversal:
		if ctx.RelCue.Active {
			return base + "; rel=" + ctx.RelCue.RelType + "/" + ctx.RelCue.Direction
		}
	case ShapeCompositeChain:
		if hasCanonicalBuckets(ctx.EntitiesByKind) {
			return base + "; multi-entity"
		}
	}
	return base
}
