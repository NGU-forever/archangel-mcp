package orchestrate

import (
	"database/sql"
	"regexp"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

// OperatorResult carries one fully deterministic operator answer so the state
// machine can skip route/worker entirely.
type OperatorResult struct {
	Kind    string
	Compare *query.CompareResult
	Trade   *query.TradePlanResult
}

// DualTrackInput is the normalized host fast-track payload.
type DualTrackInput struct {
	Entities    []string
	Intent      string
	Constraints map[string]any
}

var (
	tradeIntentRE  = regexp.MustCompile(`(?i)(跑商|跑货|跑一趟|贸易路线|最赚|赚钱|利润|trade\s*route|haul(?:ing)?|profit)`)
	compareCueRE   = regexp.MustCompile(`(?i)(对比|比较|哪个(?:更)?(?:大|小|强|好|高|快|便宜|贵|多|少|划算|能打|耐打)|谁(?:更)?(?:强|好|快|大|多|值得)|区别|差异|\bvs\b)`)
	compareTailRE  = regexp.MustCompile(`(?i)\s*(?:的)?(?:货舱和价格对比|性价比对比|拉货性价比对比|挖矿收益对比|拉货对比|收益对比|对比|比较|狗斗谁强|哪个.*|谁.*|区别|差异)\s*$`)
	compareSplitRE = regexp.MustCompile(`(?i)\s*(?:和|与|跟|以及|、|，|,|\bvs\b)\s*`)
	compareLeadRE  = regexp.MustCompile(`^(?:医疗船|货船|战斗机|矿船|打捞船|飞船)\s*`)
)

// ParseDualTrack normalizes the host fast-track payload and infers a compare /
// trade_plan intent when the structured fields make the goal unambiguous.
func ParseDualTrack(entities []string, intent string, constraints map[string]any, question string) DualTrackInput {
	dt := DualTrackInput{
		Entities:    cleanInputEntities(entities),
		Intent:      strings.ToLower(strings.TrimSpace(intent)),
		Constraints: map[string]any{},
	}
	for k, v := range constraints {
		if v != nil {
			dt.Constraints[strings.ToLower(strings.TrimSpace(k))] = v
		}
	}
	switch dt.Intent {
	case "lookup", "filter", "compare", "trade_plan", "blueprint_chain", "mission_lookup", "guide":
	case "trade", "trade_route", "hauling":
		dt.Intent = "trade_plan"
	default:
		dt.Intent = ""
	}
	if dt.Intent == "" {
		switch {
		case len(dt.Entities) >= 2:
			dt.Intent = "compare"
		case looksLikeTradePlan(question, dt.Constraints):
			dt.Intent = "trade_plan"
		case len(dt.Entities) == 1:
			dt.Intent = "lookup"
		default:
			if inferred := inferCompareEntities(question); len(inferred) >= 2 {
				dt.Entities = inferred
				dt.Intent = "compare"
			}
		}
	}
	return dt
}

func inferCompareEntities(question string) []string {
	q := strings.TrimSpace(question)
	if q == "" || !compareCueRE.MatchString(q) {
		return nil
	}
	trimmed := strings.TrimSpace(compareTailRE.ReplaceAllString(q, ""))
	if trimmed == "" {
		return nil
	}
	parts := compareSplitRE.Split(trimmed, -1)
	if len(parts) < 2 || len(parts) > 4 {
		return nil
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(compareLeadRE.ReplaceAllString(strings.TrimSpace(p), ""))
		if p != "" {
			out = append(out, p)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return cleanInputEntities(out)
}

func looksLikeTradePlan(question string, constraints map[string]any) bool {
	if !tradeIntentRE.MatchString(question) {
		return false
	}
	for _, key := range []string{"max_budget", "cargo_scu", "round_trip", "same_system_only"} {
		if _, ok := constraints[key]; ok {
			return true
		}
	}
	return false
}

// applyDualTrack returns (nextPhase, handled, error). A handled compare/trade
// plan jumps straight to presentation; a handled filter/lookup still runs the
// normal route+worker pipeline with host-supplied slots.
func applyDualTrack(db *sql.DB, st *State) (Phase, bool, error) {
	if st == nil {
		return PhaseClassify, false, nil
	}
	dt := ParseDualTrack(st.InputEntities, st.InputIntent, st.Constraints, st.Question)
	if dt.Intent == "" && len(dt.Entities) == 0 && len(dt.Constraints) == 0 {
		return PhaseClassify, false, nil
	}
	switch dt.Intent {
	case "compare":
		return applyCompareTrack(db, st, dt)
	case "trade_plan":
		return applyTradePlanTrack(db, st, dt)
	case "filter":
		return applyFilterTrack(db, st, dt)
	case "lookup", "blueprint_chain", "mission_lookup", "guide":
		return applyLookupTrack(db, st, dt)
	}
	return PhaseClassify, false, nil
}

func applyCompareTrack(db *sql.DB, st *State, dt DualTrackInput) (Phase, bool, error) {
	if len(dt.Entities) < 2 {
		return PhaseClassify, false, nil
	}
	res, err := query.CompareEntities(db, "", dt.Entities)
	if err != nil {
		return PhaseFailed, false, err
	}
	if len(res.Resolved) < 2 {
		if len(st.InputEntities) == 0 {
			return PhaseClassify, false, nil
		}
		return applyLookupTrack(db, st, dt)
	}
	st.Operator = &OperatorResult{Kind: "compare", Compare: res}
	st.Evidence = append(st.Evidence, map[string]any{
		"id": "compare-1", "tool": "sc_compare_entities", "ok": true, "data": res,
	})
	st.Primary = comparePrimary(res.Kind)
	st.Slots = map[string]any{
		"query_shape": string(query.ShapeEntityLookup),
		"entities":    strings.Join(dt.Entities, ", "),
	}
	st.Mode = "dual_track"
	st.Meta["operator"] = "compare"
	addResolvedBindings(st, res.Resolved, "dual_track")
	addOperatorMissing(st, res.Missing, res.Warnings)
	return PhasePresent, true, nil
}

func applyTradePlanTrack(db *sql.DB, st *State, dt DualTrackInput) (Phase, bool, error) {
	opts := query.TradePlanOpts{
		CargoSCU:       constraintFloat(dt.Constraints, "cargo_scu"),
		MaxBudget:      constraintFloat(dt.Constraints, "max_budget"),
		OriginSystem:   constraintString(dt.Constraints, "system"),
		SameSystemOnly: constraintBool(dt.Constraints, "same_system_only") || constraintBool(dt.Constraints, "same_system"),
		ExcludeIllegal: constraintBoolDefault(dt.Constraints, "exclude_illegal", true),
		AllowIllegal:   constraintBool(dt.Constraints, "allow_illegal") || constraintBool(dt.Constraints, "include_illegal"),
		RoundTrip:      constraintBool(dt.Constraints, "round_trip"),
		Limit:          int(constraintFloat(dt.Constraints, "limit")),
	}
	if opts.CargoSCU <= 0 {
		opts.CargoSCU = constraintFloat(dt.Constraints, "min_cargo_scu")
	}
	shipBinding, commodity := tradePlanEntities(db, dt.Entities)
	opts.Ship = shipBinding
	opts.Commodity = commodity
	res, err := query.PlanTradeRoutes(db, opts)
	if err != nil {
		return PhaseFailed, false, err
	}
	st.Operator = &OperatorResult{Kind: "trade_plan", Trade: res}
	st.Evidence = append(st.Evidence, map[string]any{
		"id": "trade-plan-1", "tool": "sc_trade_plan", "ok": true, "data": res,
	})
	st.Primary = "trade_route"
	st.Slots = cloneSlots(dt.Constraints)
	if res.Ship != "" {
		st.Slots["ship"] = res.Ship
	}
	if commodity != "" {
		st.Slots["commodity"] = commodity
	}
	st.Slots["query_shape"] = string(query.ShapeAttributeFilter)
	st.Mode = "dual_track"
	st.Meta["operator"] = "trade_plan"
	if res.GameVersion != "" {
		st.Meta["as_of"] = res.GameVersion
	}
	if res.Stale {
		st.Meta["stale"] = true
		st.Meta["stale_sources"] = []string{"uex"}
	}
	if res.Ship != "" {
		st.ExtraBindings = append(st.ExtraBindings, EntityBindingAudit{
			RawTerm: res.Ship, Kind: "ship", CanonicalName: res.Ship, MatchSource: "dual_track",
		})
	}
	addOperatorMissing(st, res.Missing, res.Warnings)
	return PhasePresent, true, nil
}

func tradePlanEntities(db *sql.DB, names []string) (ship, commodity string) {
	for _, name := range names {
		matches, err := query.ResolveName(db, name)
		if err != nil {
			continue
		}
		for _, m := range matches {
			switch anyx.String(m["kind"]) {
			case "ship":
				if ship == "" {
					ship = anyx.String(m["canonical_name"])
				}
			case "commodity":
				if commodity == "" {
					commodity = anyx.String(m["canonical_name"])
				}
			}
		}
	}
	return ship, commodity
}

func applyFilterTrack(db *sql.DB, st *State, dt DualTrackInput) (Phase, bool, error) {
	buckets, bindings, err := resolveDualEntities(db, dt.Entities)
	if err != nil {
		return PhaseFailed, false, err
	}
	slots := map[string]any{}
	for k, v := range dt.Constraints {
		slots[k] = v
	}
	if _, ok := slots["max_price"]; !ok {
		if budget, ok := slots["max_budget"]; ok {
			slots["max_price"] = budget
		}
	}
	for kind, rows := range buckets {
		if len(rows) > 0 {
			slots[kind] = anyx.String(rows[0]["canonical_name"])
		}
	}
	kind := filterTrackKind(dt.Constraints)
	slots["kind"] = kind
	slots["query_shape"] = string(query.ShapeAttributeFilter)
	primary := filterTrackPrimary(kind)
	decision := query.RouteDecision{
		Primary: primary, QueryShape: query.ShapeAttributeFilter,
		Slots: slots, EntitiesByKind: buckets,
		Constraints: dt.Constraints, Bypass: false,
		PlanIntent: "filter", Confidence: "high", Reason: "dual_track filter kind=" + kind,
	}
	st.Route = &decision
	st.Primary = primary
	st.PlanIntent = decision.PlanIntent
	st.Slots = cloneSlots(slots)
	st.Mode = "route_worker"
	st.ExtraBindings = append(st.ExtraBindings, bindings...)
	st.Meta["dual_track"] = "filter"
	return PhaseRoute, true, nil
}

func applyLookupTrack(db *sql.DB, st *State, dt DualTrackInput) (Phase, bool, error) {
	buckets, bindings, err := resolveDualEntities(db, dt.Entities)
	if err != nil {
		return PhaseFailed, false, err
	}
	if len(buckets) == 0 {
		return PhaseClassify, false, nil
	}
	slots := map[string]any{}
	for k, v := range dt.Constraints {
		slots[k] = v
	}
	for kind, rows := range buckets {
		if len(rows) > 0 {
			slots[kind] = anyx.String(rows[0]["canonical_name"])
		}
	}
	primary := lookupTrackPrimary(buckets)
	shape := query.ShapeEntityLookup
	if dt.Intent == "blueprint_chain" {
		primary = "blueprint"
		shape = query.ShapeCompositeChain
	}
	if dt.Intent == "mission_lookup" {
		primary = "mission_money"
		shape = query.ShapeCompositeChain
	}
	if dt.Intent == "guide" {
		primary = "howto"
		shape = query.ShapeDictionaryOrGuide
	}
	slots["query_shape"] = string(shape)
	decision := query.RouteDecision{
		Primary: primary, QueryShape: shape, Slots: slots, EntitiesByKind: buckets,
		Constraints: dt.Constraints, Bypass: false,
		PlanIntent: "facts", Confidence: "high", Reason: "dual_track lookup",
	}
	st.Route = &decision
	st.Primary = primary
	st.PlanIntent = decision.PlanIntent
	st.Slots = cloneSlots(slots)
	st.Mode = "route_worker"
	st.ExtraBindings = append(st.ExtraBindings, bindings...)
	st.Meta["dual_track"] = "lookup"
	return PhaseRoute, true, nil
}

func resolveDualEntities(db *sql.DB, names []string) (map[string][]map[string]any, []EntityBindingAudit, error) {
	buckets := map[string][]map[string]any{}
	bindings := []EntityBindingAudit{}
	for _, name := range names {
		matches, err := query.ResolveName(db, name)
		if err != nil {
			return nil, nil, err
		}
		binding := firstNonDictionary(matches)
		if binding == nil {
			continue
		}
		kind := anyx.String(binding["kind"])
		buckets[kind] = append(buckets[kind], binding)
		bindings = append(bindings, EntityBindingAudit{
			RawTerm: name, Kind: kind, CanonicalName: anyx.String(binding["canonical_name"]),
			MatchSource: "dual_track", AmbiguousCandidates: dualAmbiguousCandidates(matches, binding),
		})
	}
	return buckets, bindings, nil
}

func firstNonDictionary(matches []map[string]any) map[string]any {
	for _, m := range matches {
		if kind := anyx.String(m["kind"]); kind != "" && kind != "dictionary_term" {
			return m
		}
	}
	for _, m := range matches {
		if anyx.String(m["kind"]) == "dictionary_term" {
			return m
		}
	}
	return nil
}

func dualAmbiguousCandidates(matches []map[string]any, chosen map[string]any) []string {
	chosenName := anyx.String(chosen["canonical_name"])
	chosenKind := anyx.String(chosen["kind"])
	names := []string{}
	for _, m := range matches {
		if anyx.String(m["kind"]) != chosenKind {
			continue
		}
		name := anyx.String(m["canonical_name"])
		if name != "" && name != chosenName {
			names = append(names, name+" ("+chosenKind+")")
		}
	}
	if len(names) == 0 {
		return nil
	}
	if len(names) > 3 {
		names = names[:3]
	}
	return names
}

func comparePrimary(kind string) string {
	switch kind {
	case "ship":
		return "ship_stats"
	case "blueprint":
		return "blueprint"
	case "commodity":
		return "trade"
	default:
		return "other"
	}
}

func filterTrackKind(constraints map[string]any) string {
	switch strings.ToLower(constraintString(constraints, "kind")) {
	case "ship", "mission", "blueprint", "location", "item":
		return strings.ToLower(constraintString(constraints, "kind"))
	}
	if _, ok := constraints["location_type"]; ok {
		return "location"
	}
	if constraints["item_type"] != nil || constraints["size"] != nil || constraints["grade"] != nil || constraints["class"] != nil {
		return "item"
	}
	if constraints["max_craft_seconds"] != nil {
		return "blueprint"
	}
	if constraints["faction"] != nil || constraints["rank_keyword"] != nil || constraintBool(constraints, "can_be_shared") {
		return "mission"
	}
	return "ship"
}

func filterTrackPrimary(kind string) string {
	switch kind {
	case "location", "item":
		return "other"
	case "mission":
		return "mission_money"
	case "blueprint":
		return "blueprint"
	default:
		return "ship_stats"
	}
}

func lookupTrackPrimary(buckets map[string][]map[string]any) string {
	for _, kind := range []string{"blueprint", "ship", "faction", "commodity", "terminal", "item", "location"} {
		if len(buckets[kind]) == 0 {
			continue
		}
		switch kind {
		case "faction":
			return "mission_money"
		case "terminal":
			return "trade"
		default:
			return comparePrimary(kind)
		}
	}
	return "other"
}

func addResolvedBindings(st *State, resolved []map[string]any, source string) {
	for _, row := range resolved {
		st.ExtraBindings = append(st.ExtraBindings, EntityBindingAudit{
			RawTerm: anyx.First(asString(row["matched_alias"]), asString(row["canonical_name"])),
			Kind:    asString(row["kind"]), CanonicalName: asString(row["canonical_name"]),
			MatchSource: source,
		})
	}
}

func addOperatorMissing(st *State, missing, warnings []string) {
	for _, m := range missing {
		st.Missing = anyx.AppendUnique(st.Missing, m)
	}
	for _, w := range warnings {
		st.Warnings = anyx.AppendUnique(st.Warnings, w)
	}
}

func constraintString(m map[string]any, key string) string {
	return strings.TrimSpace(anyx.String(m[key]))
}

func constraintFloat(m map[string]any, key string) float64 {
	if v, ok := m[key]; ok {
		return anyx.Float(v)
	}
	return 0
}

func constraintBool(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok {
		return false
	}
	if anyx.Bool(v) {
		return true
	}
	s := strings.ToLower(strings.TrimSpace(anyx.String(v)))
	return s == "1" || s == "true" || s == "yes"
}

func constraintBoolDefault(m map[string]any, key string, fallback bool) bool {
	if _, ok := m[key]; !ok {
		return fallback
	}
	return constraintBool(m, key)
}
