package worker

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/frankxiong/sc-search/internal/query"
)

// NewNativeInvoker returns an Invoker that runs Go query tools only.
func NewNativeInvoker(db *sql.DB) Invoker {
	return func(ctx context.Context, tool string, args map[string]any) map[string]any {
		_ = ctx
		if db == nil {
			return map[string]any{"ok": false, "error": "database unavailable", "data": nil, "meta": map[string]any{}}
		}
		if env, ok := tryNative(db, tool, args); ok {
			return env
		}
		return map[string]any{"ok": false, "error": fmt.Sprintf("unsupported tool %s", tool), "data": nil, "meta": map[string]any{}}
	}
}

// nativeFn runs one Go query tool and returns its MCP envelope. The bool is
// always true; it mirrors tryNative's found/not-found contract.
type nativeFn func(db *sql.DB, args map[string]any) (map[string]any, bool)

// nativeTools is the registry of tools served without Python.
var nativeTools = map[string]nativeFn{
	"sc_resolve_name":    nativeResolveName,
	"sc_best_prices":     nativeBestPrices,
	"sc_terminal_prices": nativeTerminalPrices,
	"sc_data_freshness":  nativeDataFreshness,
	"sc_entity_facts":    nativeEntityFacts,
	"sc_list_missions":   nativeListMissions,
	"sc_locations":       nativeListLocations,
	"sc_search_docs":     nativeSearchDocs,
	"sc_query_relations": nativeQueryRelations,
	"sc_filter_entities": nativeFilterEntities,
	"sc_blueprint_chain": nativeBlueprintChain,
	"sc_intents":         nativeIntents,
	"sc_query_plan":      nativeQueryPlan,
	"sc_answer":          nativeAnswer,
}

// NativeToolNames returns the set of all tools registered in nativeTools.
func NativeToolNames() map[string]bool {
	out := make(map[string]bool, len(nativeTools))
	for name := range nativeTools {
		out[name] = true
	}
	return out
}

func tryNative(db *sql.DB, tool string, args map[string]any) (map[string]any, bool) {
	fn, ok := nativeTools[tool]
	if !ok {
		return nil, false
	}
	return fn(db, args)
}

func nativeResolveName(db *sql.DB, args map[string]any) (map[string]any, bool) {
	text, _ := args["text"].(string)
	kind, _ := args["kind"].(string)
	var data []map[string]any
	var err error
	if kind != "" {
		data, err = query.ResolveNameByKinds(db, text, []string{kind})
	} else {
		data, err = query.ResolveName(db, text)
	}
	if err != nil {
		return errEnv(err), true
	}
	return okEnv(data, map[string]any{}), true
}

func nativeBestPrices(db *sql.DB, args map[string]any) (map[string]any, bool) {
	commodity, _ := args["commodity"].(string)
	side, _ := args["side"].(string)
	if side == "" {
		side = "sell"
	}
	system, _ := args["system"].(string)
	limit := argInt(args["limit"], 10)
	data, err := query.BestPrices(db, commodity, side, system, limit)
	if err != nil {
		return errEnv(err), true
	}
	if len(data) == 0 {
		return noMatchEnv(fmt.Sprintf("no prices for commodity=%q side=%q", commodity, side), []any{}), true
	}
	meta := query.AttachFreshness(db, query.MetaFromRows(data))
	meta["source"] = "uex"
	return okEnv(data, meta), true
}

func nativeTerminalPrices(db *sql.DB, args map[string]any) (map[string]any, bool) {
	terminal, _ := args["terminal"].(string)
	side, _ := args["side"].(string)
	data, err := query.TerminalPrices(db, terminal, side)
	if err != nil {
		return errEnv(err), true
	}
	if len(data) == 0 {
		return noMatchEnv(fmt.Sprintf("no prices for terminal=%q", terminal), []any{}), true
	}
	meta := query.AttachFreshness(db, query.MetaFromRows(data))
	meta["source"] = "uex"
	return okEnv(data, meta), true
}

func nativeDataFreshness(db *sql.DB, args map[string]any) (map[string]any, bool) {
	source, _ := args["source"].(string)
	data, err := query.DataFreshness(db, source)
	if err != nil {
		return errEnv(err), true
	}
	annotated, meta := query.AnnotateFreshnessRows(db, data)
	return okEnv(annotated, meta), true
}

func nativeEntityFacts(db *sql.DB, args map[string]any) (map[string]any, bool) {
	name, _ := args["name_or_id"].(string)
	detail, _ := args["detail"].(string)
	if detail == "" {
		detail = "compact" // P0: default slim for LLM clients / worker
	}
	data, err := query.EntityFacts(db, name, detail)
	if err != nil {
		return errEnv(err), true
	}
	if data == nil {
		return noMatchEnv(fmt.Sprintf("entity not found: %q", name), map[string]any{}), true
	}
	meta := map[string]any{}
	if ent, ok := data["entity"].(map[string]any); ok {
		meta["game_version"] = ent["game_version"]
	}
	return okEnv(data, query.AttachFreshness(db, meta)), true
}

func nativeListMissions(db *sql.DB, args map[string]any) (map[string]any, bool) {
	faction, _ := args["faction"].(string)
	rank, _ := args["rank_keyword"].(string)
	system, _ := args["system"].(string)
	limit := argInt(args["limit"], query.DefaultMissionLimit)
	preferFee := argBool(args["prefer_fee"], false)
	list, err := query.ListMissionsOpts(db, faction, rank, system, limit, preferFee)
	if err != nil {
		return errEnv(err), true
	}
	if len(list.Rows) == 0 {
		return noMatchEnv("no missions matched", []any{}), true
	}
	meta := query.AttachFreshness(db, query.MetaFromRows(list.Rows))
	meta["total"] = list.Total
	meta["truncated"] = list.Truncated
	meta["limit"] = list.Limit
	return okEnv(list.Rows, meta), true
}

func nativeListLocations(db *sql.DB, args map[string]any) (map[string]any, bool) {
	q, _ := args["query"].(string)
	system, _ := args["system"].(string)
	locType, _ := args["location_type"].(string)
	limit := argInt(args["limit"], 20)
	data, err := query.ListLocations(db, q, system, locType, limit)
	if err != nil {
		return errEnv(err), true
	}
	if len(data) == 0 {
		return noMatchEnv("no locations matched", []any{}), true
	}
	return okEnv(data, query.AttachFreshness(db, query.MetaFromRows(data))), true
}

func nativeSearchDocs(db *sql.DB, args map[string]any) (map[string]any, bool) {
	q, _ := args["query"].(string)
	limit := argInt(args["limit"], 5)
	data, err := query.SearchDocs(db, q, limit)
	if err != nil {
		return errEnv(err), true
	}
	if len(data) == 0 {
		return noMatchEnv(fmt.Sprintf("no documents matched query=%q", q), []any{}), true
	}
	return okEnv(data, query.AttachFreshness(db, query.MetaFromRows(data))), true
}

func nativeQueryRelations(db *sql.DB, args map[string]any) (map[string]any, bool) {
	entity, _ := args["entity"].(string)
	kind, _ := args["entity_kind"].(string)
	relType, _ := args["rel_type"].(string)
	direction, _ := args["direction"].(string)
	system, _ := args["system"].(string)
	limit := argInt(args["limit"], 25)
	data, err := query.QueryRelationsByKind(db, entity, kind, relType, direction, system, limit)
	if err != nil {
		return errEnv(err), true
	}
	if len(data) == 0 {
		return noMatchEnv("no relations matched", []any{}), true
	}
	return okEnv(data, map[string]any{"count": len(data)}), true
}

func nativeFilterEntities(db *sql.DB, args map[string]any) (map[string]any, bool) {
	kind, _ := args["kind"].(string)
	manufacturer, _ := args["manufacturer"].(string)
	excludeManufacturer, _ := args["exclude_manufacturer"].(string)
	system, _ := args["system"].(string)
	career, _ := args["career"].(string)
	sortBy, _ := args["sort_by"].(string)
	data, err := query.FilterEntities(db, query.FilterEntitiesParams{
		Kind:                kind,
		Query:               argString(args["query"]),
		LocationType:        argString(args["location_type"]),
		Faction:             argString(args["faction"]),
		RankKeyword:         argString(args["rank_keyword"]),
		Manufacturer:        manufacturer,
		ExcludeManufacturer: excludeManufacturer,
		System:              system,
		Career:              career,
		MinCargoSCU:         argFloatPtr(args["min_cargo_scu"]),
		MaxPrice:            argFloatPtr(args["max_price"]),
		BuyableOnly:         argBool(args["buyable_only"], false),
		SortBy:              sortBy,
		ItemType:            argString(args["item_type"]),
		Size:                argIntPtr(args["size"]),
		Grade:               argString(args["grade"]),
		Class:               argString(args["class"]),
		Limit:               argInt(args["limit"], 20),
	})
	if err != nil {
		return errEnv(err), true
	}
	if len(data) == 0 {
		return noMatchEnv("no entities matched", []any{}), true
	}
	return okEnv(data, map[string]any{"count": len(data)}), true
}

func nativeBlueprintChain(db *sql.DB, args map[string]any) (map[string]any, bool) {
	name, _ := args["blueprint"].(string)
	if name == "" {
		name, _ = args["item"].(string)
	}
	data, err := query.BlueprintChain(db, name)
	if err != nil {
		return errEnv(err), true
	}
	if data == nil {
		return noMatchEnv("blueprint not found", map[string]any{}), true
	}
	return okEnv(data, map[string]any{}), true
}

func nativeIntents(db *sql.DB, args map[string]any) (map[string]any, bool) {
	data, err := query.IntentsCatalog()
	if err != nil {
		return errEnv(err), true
	}
	return okEnv(data, map[string]any{}), true
}

func nativeQueryPlan(db *sql.DB, args map[string]any) (map[string]any, bool) {
	question, _ := args["question"].(string)
	hint, _ := args["hint_entity"].(string)
	data, err := query.QueryPlan(db, question, hint)
	if err != nil {
		return errEnv(err), true
	}
	return okEnv(data, map[string]any{}), true
}

func nativeAnswer(db *sql.DB, args map[string]any) (map[string]any, bool) {
	question, _ := args["question"].(string)
	detail, _ := args["detail_level"].(string)
	if detail == "" {
		detail = "brief"
	}
	hint, _ := args["hint_entity"].(string)
	data, err := query.AnswerQuestion(db, question, detail, hint)
	if err != nil {
		return errEnv(err), true
	}
	meta := map[string]any{}
	if gv, ok := data["live_game_version"]; ok {
		meta["game_version"] = gv
	}
	return okEnv(data, query.AttachFreshness(db, meta)), true
}

func okEnv(data any, meta map[string]any) map[string]any {
	if meta == nil {
		meta = map[string]any{}
	}
	return map[string]any{"ok": true, "data": data, "meta": meta}
}

func errEnv(err error) map[string]any {
	return map[string]any{"ok": false, "error": err.Error(), "data": nil, "meta": map[string]any{}}
}

func noMatchEnv(message string, data any) map[string]any {
	return map[string]any{
		"ok": true, "data": data,
		"meta": map[string]any{"why": "no_match", "message": message},
	}
}

func argInt(v any, fallback int) int {
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	default:
		return fallback
	}
}

func argFloatPtr(v any) *float64 {
	switch t := v.(type) {
	case float64:
		return &t
	case int:
		f := float64(t)
		return &f
	case int64:
		f := float64(t)
		return &f
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err == nil {
			return &f
		}
	}
	return nil
}

func argBool(v any, fallback bool) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "1", "true", "yes", "y":
			return true
		case "0", "false", "no", "n":
			return false
		}
		return fallback
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	default:
		return fallback
	}
}

func argString(v any) string {
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

func argIntPtr(v any) *int {
	switch t := v.(type) {
	case int:
		return &t
	case int64:
		n := int(t)
		return &n
	case float64:
		n := int(t)
		return &n
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(t))
		if err == nil {
			return &n
		}
	}
	return nil
}
