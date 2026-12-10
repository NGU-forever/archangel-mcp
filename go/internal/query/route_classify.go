package query

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/router"
)

// QueryShape is the Stage 2 two-dimensional classification of a question.
type QueryShape string

const (
	// ShapeEntityLookup is a lookup around one resolved entity.
	ShapeEntityLookup QueryShape = "EntityLookup"
	// ShapeAttributeFilter is a zero-entity / list query with deterministic
	// constraints (cargo, price, manufacturer, craft time, location type, …).
	ShapeAttributeFilter QueryShape = "AttributeFilter"
	// ShapeRelationTraversal asks the relation graph in a direction, e.g.
	// commodity -> blueprints or location -> missions.
	ShapeRelationTraversal QueryShape = "RelationTraversal"
	// ShapeCompositeChain needs more than one hop (blueprint + materials +
	// prices, commodity + terminal price cross-query, mission mechanism).
	ShapeCompositeChain QueryShape = "CompositeChain"
	// ShapeDictionaryOrGuide only matched loc_dictionary (or is an operational
	// guide) and must not be stuffed into a ship/blueprint slot.
	ShapeDictionaryOrGuide QueryShape = "DictionaryOrGuide"
)

// RouteDecision is the single classification result consumed by orchestrate.
//
// Primary / Slots / Bypass are the ideal Phase 3 values. CompatPrimary /
// CompatSlots / CompatBypass reproduce the legacy classification exactly so
// Phase 2 can ship without regenerating characterization snapshots. Once the
// conditional DAG lands, orchestrate can switch to the ideal fields.
type RouteDecision struct {
	Primary        string
	QueryShape     QueryShape
	Slots          map[string]any
	EntitiesByKind map[string][]map[string]any
	Constraints    map[string]any
	RelCue         RelationCue
	Bypass         bool
	PlanIntent     string
	Confidence     string
	Reason         string
	IsChitchat     bool

	// Phase 2 compatibility fields (legacy orchestrate classification).
	CompatPrimary string
	CompatSlots   map[string]any
	CompatBypass  bool
}

var legacyComplexPrimaries = map[string]struct{}{
	"loadout":       {},
	"mining":        {},
	"mission_rep":   {},
	"mission_money": {},
	"earn_meta":     {},
	"trade_route":   {},
	"ship_buy":      {},
	"bug_tip":       {},
	"client_help":   {},
	"howto":         {},
	"pledge_meta":   {},
	"event_guide":   {},
	"patch_live":    {},
}

var legacyComplexIntents = map[string]struct{}{
	"loadout_calc": {}, "mining_calc": {}, "mission_list": {}, "mission_money": {},
	"earn_meta": {}, "howto": {}, "client_help": {}, "pledge_meta": {},
	"event_guide": {}, "ship_shop": {}, "trade_route": {},
}

// RouteClassify is the single source of truth for query classification.
// It keeps the legacy primary/slot mapping in the Compat* fields and exposes
// the richer QueryShape/EntitiesByKind/Constraints/RelCue classification.
func RouteClassify(db *sql.DB, question, explicitPrimary string, userSlots map[string]any) (RouteDecision, error) {
	q := strings.TrimSpace(question)
	plan, err := QueryPlan(db, q, "")
	if err != nil {
		return RouteDecision{}, err
	}
	intent := anyx.String(plan["intent"])
	planEnts := anyx.Maps(plan["entities"])
	ctx, err := buildExtractedContext(db, q, planEnts)
	if err != nil {
		return RouteDecision{}, err
	}

	explicit := strings.TrimSpace(explicitPrimary)

	compatPrimary, compatSlots := legacyPrimaryAndSlots(explicit, intent, plan, q, userSlots)
	compatBypass := legacyShouldBypass(compatPrimary, intent)

	shape := classifyQueryShape(ctx)
	filterKind := ""
	if shape == ShapeAttributeFilter {
		filterKind = deriveFilterKind(ctx)
	}

	primary := compatPrimary
	if explicit == "" {
		switch shape {
		case ShapeAttributeFilter:
			switch filterKind {
			case "ship":
				primary = "ship_stats"
			case "blueprint":
				primary = "blueprint"
			case "mission":
				primary = "mission_money"
			case "location":
				primary = "other"
			}
		case ShapeRelationTraversal:
			switch ctx.RelCue.RelType {
			case "blueprint_requires":
				primary = "blueprint"
			case "mission_location", "mission_spawns_ship":
				primary = "mission_money"
			}
		case ShapeEntityLookup:
			if primary == "other" && inferShipLookup(ctx) {
				primary = "ship_stats"
			}
		}
	}

	bypass := compatBypass
	switch shape {
	case ShapeAttributeFilter, ShapeRelationTraversal, ShapeCompositeChain, ShapeDictionaryOrGuide:
		// DictionaryOrGuide must reach sc_resolve_name + sc_search_docs so the
		// loc_dictionary fallback and docs evidence are both present.
		bypass = false
	}

	isChitchat := explicit == "" && genericIntent(intent) && len(planEnts) == 0 && ctx.IsChitchat

	decision := RouteDecision{
		Primary:        primary,
		QueryShape:     shape,
		Slots:          buildRouteSlots(compatSlots, ctx, shape, filterKind),
		EntitiesByKind: ctx.EntitiesByKind,
		Constraints:    ctx.Constraints,
		RelCue:         ctx.RelCue,
		Bypass:         bypass,
		PlanIntent:     intent,
		Confidence:     routeConfidence(shape, primary, ctx.Entities),
		Reason:         routeReason(shape, primary, ctx, filterKind),
		IsChitchat:     isChitchat,
		CompatPrimary:  compatPrimary,
		CompatSlots:    compatSlots,
		CompatBypass:   compatBypass,
	}
	return decision, nil
}

func genericIntent(intent string) bool {
	return intent == "facts" || intent == "other"
}

func legacyPrimaryAndSlots(explicit, intent string, plan map[string]any, question string, userSlots map[string]any) (string, map[string]any) {
	if explicit != "" {
		key, cleaned := router.ValidateRoute(explicit, userSlots)
		return key, cleaned
	}
	ents := anyx.Maps(plan["entities"])
	suggested := SuggestedPrimary(ClassificationContext{
		Intent: intent, Question: question, Entities: ents,
	})
	merged := mergeCompatSlots(userSlots, legacySlotsFromPlan(suggested, plan, question))
	_, cleaned := router.ValidateRoute(suggested, merged)
	return suggested, cleaned
}

// legacySlotsFromPlan mirrors the pre-Phase-2 orchestrate classifier so the
// characterization snapshot stays byte-for-byte stable.
func legacySlotsFromPlan(primary string, plan map[string]any, question string) map[string]any {
	out := map[string]any{}
	ents := anyx.Maps(plan["entities"])
	if len(ents) == 0 {
		return out
	}
	name := anyx.String(ents[0]["canonical_name"])
	kind := anyx.String(ents[0]["kind"])
	if name == "" {
		return out
	}
	switch primary {
	case "trade", "trade_route":
		if kind == "commodity" || kind == "" {
			out["commodity"] = name
		}
	case "ship_stats", "ship_buy", "loadout":
		if kind == "ship" || kind == "" {
			out["ship"] = name
		}
	case "mining":
		// Avoid「采矿」alias → ATLS GEO unless the user named that ship.
		if kind == "ship" {
			alias := strings.ToLower(anyx.String(ents[0]["zh"]))
			if alias == "采矿" || alias == "挖矿" {
				break
			}
			out["ship"] = name
		}
	case "mission_rep", "mission_money":
		// Prefer any faction hit, not only ents[0].
		for _, e := range ents {
			if anyx.String(e["kind"]) == "faction" {
				if n := anyx.String(e["canonical_name"]); n != "" {
					out["faction"] = n
					break
				}
			}
		}
		if out["faction"] == nil && kind == "mission" {
			out["activity"] = name
		}
	case "blueprint", "crafting":
		if kind == "blueprint" || kind == "item" {
			out["item"] = name
			out["blueprint"] = name
		}
	}
	_ = question
	return out
}

func mergeCompatSlots(user, inferred map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range inferred {
		out[k] = v
	}
	for k, v := range user {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		out[k] = v
	}
	return out
}

func legacyShouldBypass(primary, intent string) bool {
	if _, ok := legacyComplexPrimaries[primary]; ok {
		return false
	}
	if _, ok := legacyComplexIntents[intent]; ok {
		return false
	}
	return true
}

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
	if len(ctx.EntitiesByKind["blueprint"]) > 0 || strings.Contains(ctx.Question, "蓝图") {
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
