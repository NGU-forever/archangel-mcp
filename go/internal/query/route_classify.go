package query

import (
	"database/sql"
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
