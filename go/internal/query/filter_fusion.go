package query

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

var validSortByForKind = map[string][]string{
	"ship":      {"cargo_scu", "min_buy_price"},
	"mission":   {"reward_uec"},
	"blueprint": {"craft_time"},
	"item":      {"min_buy_price", "size"},
	"location":  nil,
}

func validateFilterSortBy(kind, sortBy string) error {
	s := strings.TrimSpace(sortBy)
	if s == "" {
		return nil
	}
	allowed := validSortByForKind[kind]
	for _, v := range allowed {
		if v == s {
			return nil
		}
	}
	if len(allowed) == 0 {
		return fmt.Errorf("sort_by=%q is not supported for kind=%q", s, kind)
	}
	return fmt.Errorf("invalid sort_by=%q for kind=%q: supported values are %s", s, kind, strings.Join(allowed, ", "))
}

// FilterEntitiesWithMeta is FilterEntities plus list metadata for the fused
// sc_filter_entities surface. kind=mission with faction/rank_keyword (or the
// query fallback) reuses ListMissionsOpts and returns total/truncated/limit,
// matching the former sc_list_missions behavior.
func FilterEntitiesWithMeta(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, map[string]any, error) {
	if p.Limit <= 0 {
		p.Limit = 20
	}
	if p.Limit > 100 {
		p.Limit = 100
	}
	kind := strings.ToLower(strings.TrimSpace(p.Kind))
	p.Kind = kind
	p.SortBy = strings.ToLower(strings.TrimSpace(p.SortBy))
	switch kind {
	case "ship", "mission", "blueprint", "location", "item":
	default:
		return nil, nil, fmt.Errorf("invalid kind=%q: must be one of ship, mission, blueprint, location, item", p.Kind)
	}
	if err := validateFilterSortBy(kind, p.SortBy); err != nil {
		return nil, nil, err
	}
	switch kind {
	case "ship":
		if hasRows(db, "ship_profiles") {
			rows, err := filterShipsFromProfiles(db, p)
			return rows, nil, err
		}
		rows, err := filterShipsFromFacts(db, p)
		return rows, nil, err
	case "mission":
		return filterMissionsFused(db, p)
	case "blueprint":
		if hasRows(db, "blueprint_profiles") {
			rows, err := filterBlueprintsFromProfiles(db, p)
			return rows, nil, err
		}
		rows, err := filterBlueprintsFromFacts(db, p)
		return rows, nil, err
	case "location":
		rows, err := filterLocations(db, p)
		return rows, nil, err
	case "item":
		if hasRows(db, "item_profiles") {
			rows, err := filterItemsFromProfiles(db, p)
			return rows, nil, err
		}
		rows, err := filterItemsFromFacts(db, p)
		return rows, nil, err
	}
	return nil, nil, fmt.Errorf("invalid kind=%q", p.Kind)
}

// filterMissionsFused routes faction/rank_keyword through ListMissionsOpts (the
// former sc_list_missions path) instead of duplicating its SQL. p.Query acts as
// a mission keyword fallback when rank_keyword is absent.
func filterMissionsFused(db *sql.DB, p FilterEntitiesParams) ([]map[string]any, map[string]any, error) {
	rank := strings.TrimSpace(p.RankKeyword)
	if rank == "" {
		rank = strings.TrimSpace(p.Query)
	}
	if strings.TrimSpace(p.Faction) == "" && rank == "" {
		if hasRows(db, "mission_profiles") {
			rows, err := filterMissionsFromProfiles(db, p)
			return rows, nil, err
		}
		rows, err := filterMissionsFromFacts(db, p)
		return rows, nil, err
	}
	fetchLimit := p.Limit
	if p.MaxPrice != nil && fetchLimit < 100 {
		// Pull a wider pool before the in-memory cost cap so cheap missions
		// outside the reward-ordered head are not silently dropped.
		fetchLimit = 100
	}
	list, err := ListMissionsOpts(db, p.Faction, rank, p.System, fetchLimit, false)
	if err != nil {
		return nil, nil, err
	}
	matched := applyMissionCostCap(list.Rows, p.MaxPrice)
	meta := map[string]any{"total": list.Total, "truncated": list.Truncated, "limit": p.Limit}
	if p.MaxPrice != nil {
		meta["total"] = len(matched)
		meta["truncated"] = list.Truncated || len(matched) > p.Limit
	}
	rows := matched
	if len(rows) > p.Limit {
		rows = rows[:p.Limit]
	}
	return rows, meta, nil
}

// applyMissionCostCap mirrors the old filter_missions cost_uec guard
// (IS NOT NULL AND cost_uec <= max_price) for fused faction/rank queries.
func applyMissionCostCap(rows []map[string]any, maxPrice *float64) []map[string]any {
	if maxPrice == nil {
		return rows
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		cost, ok := row["cost_uec"]
		if !ok || cost == nil || anyx.Float(cost) > *maxPrice {
			continue
		}
		out = append(out, row)
	}
	return out
}
