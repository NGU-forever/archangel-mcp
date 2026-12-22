package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/query"
)

func registerQueryRelationsTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_query_relations",
		Description: "Query inbound/outbound entity relations (blueprint materials, mission locations/factions/rep/rewards, ship spawns, refinery bonuses). Optional location scopes edges to a planet subtree via ancestry_path.",
		InputSchema: inputSchemaWithEnums[QueryRelationsIn](map[string][]string{
			"entity_kind": enumEntityKinds,
			"rel_type":    enumRelationTypes,
			"direction":   enumDirections,
		}),
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input QueryRelationsIn) (*mcp.CallToolResult, map[string]any, error) {
		sqlDB, release := d.acquireDB()
		defer release()
		if sqlDB == nil {
			return d.requireDB()
		}
		limit := input.Limit
		if limit <= 0 {
			limit = 15
		}
		data, err := query.QueryRelationsByKindInLocation(sqlDB, input.Entity, input.EntityKind, input.RelType, input.Direction, input.System, input.Location, limit)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if len(data) == 0 {
			meta := applyCoverage(sqlDB, map[string]any{"count": 0}, CoverageOpts{
				Coverage:   coverageMissing,
				Domains:    []string{input.EntityKind},
				SearchTerm: input.Entity,
				GapNote:    "本地关系图谱无匹配边",
			})
			return d.envResult(noMatchWithMeta("no relations matched", []any{}, meta), false)
		}
		meta := applyCoverage(sqlDB, map[string]any{"count": len(data)}, CoverageOpts{
			Coverage:   coverageComplete,
			Domains:    []string{input.EntityKind},
			SearchTerm: input.Entity,
		})
		return d.envResult(okEnv(slimPayload(data), meta), false)
	})
}

func registerFilterEntitiesTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_filter_entities",
		Description: "Filter ships/missions/blueprints/locations/items by attributes (cargo, manufacturer, price, career, system, name query, location_type, faction, rank_keyword, item_type/size/grade/class).",
		InputSchema: inputSchemaWithEnums[FilterEntitiesIn](map[string][]string{
			"kind":      enumFilterKinds,
			"sort_by":   enumSortBy,
			"item_type": enumItemTypes,
			"grade":     enumItemGrades,
			"class":     enumItemClasses,
		}),
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input FilterEntitiesIn) (*mcp.CallToolResult, map[string]any, error) {
		sqlDB, release := d.acquireDB()
		defer release()
		if sqlDB == nil {
			return d.requireDB()
		}
		limit := input.Limit
		if limit <= 0 {
			limit = 10
		}
		if limit > 30 {
			limit = 30
		}
		data, meta, err := query.FilterEntitiesWithMeta(sqlDB, query.FilterEntitiesParams{
			Kind:                input.Kind,
			Query:               input.Query,
			LocationType:        input.LocationType,
			Faction:             input.Faction,
			RankKeyword:         input.RankKeyword,
			Manufacturer:        input.Manufacturer,
			ExcludeManufacturer: input.ExcludeManufacturer,
			System:              input.System,
			Career:              input.Career,
			MinCargoSCU:         input.MinCargoSCU,
			MaxPrice:            input.MaxPrice,
			BuyableOnly:         input.BuyableOnly,
			SortBy:              input.SortBy,
			ItemType:            input.ItemType,
			Size:                input.Size,
			Grade:               input.Grade,
			Class:               input.Class,
			Limit:               limit,
		})
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if meta == nil {
			meta = map[string]any{}
		}
		cov := coverageComplete
		gapNote := ""
		if input.Kind == "item" {
			var itemCount int
			_ = sqlDB.QueryRow(`SELECT COUNT(*) FROM item_profiles`).Scan(&itemCount)
			if itemCount < 200 {
				cov = coveragePartial
				gapNote = "item_profiles 本地仅部分收录（不含完整舰船武器库），请勿将此列表视为游戏全集"
			}
		}
		if len(data) == 0 {
			meta = applyCoverage(sqlDB, meta, CoverageOpts{
				Coverage:   coverageMissing,
				Domains:    []string{input.Kind},
				SearchTerm: input.Query,
				GapNote:    gapNote,
			})
			return d.envResult(noMatchWithMeta("no entities matched", []any{}, meta), false)
		}
		meta["count"] = len(data)
		if input.Kind == "location" || input.Kind == "mission" {
			for key, val := range d.withFreshness(sqlDB, data) {
				if _, exists := meta[key]; !exists {
					meta[key] = val
				}
			}
		}
		meta = applyCoverage(sqlDB, meta, CoverageOpts{
			Coverage:   cov,
			Domains:    []string{input.Kind},
			SearchTerm: input.Query,
			GapNote:    gapNote,
		})
		return d.envResult(okEnv(slimPayload(data), meta), false)
	})
}
