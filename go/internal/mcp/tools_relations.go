package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/query"
)

func registerQueryRelationsTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_query_relations",
		Description: "Query inbound/outbound entity relations (blueprint materials, mission locations/rewards, ship spawns). Optional location scopes edges to a planet subtree via ancestry_path.",
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input QueryRelationsIn) (*mcp.CallToolResult, map[string]any, error) {
		if d.db == nil {
			return d.requireDB()
		}
		limit := input.Limit
		if limit <= 0 {
			limit = 25
		}
		data, err := query.QueryRelationsByKindInLocation(d.db, input.Entity, input.EntityKind, input.RelType, input.Direction, input.System, input.Location, limit)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if len(data) == 0 {
			return d.envResult(noMatchEnv("no relations matched", []any{}), false)
		}
		return d.envResult(okEnv(data, map[string]any{"count": len(data)}), false)
	})
}

func registerFilterEntitiesTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_filter_entities",
		Description: "Filter ships/missions/blueprints/locations/items by attributes (cargo, manufacturer, price, career, system, name query, location_type, faction, rank_keyword, item_type/size/grade/class). Absorbs sc_locations and sc_list_missions.",
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input FilterEntitiesIn) (*mcp.CallToolResult, map[string]any, error) {
		if d.db == nil {
			return d.requireDB()
		}
		data, meta, err := query.FilterEntitiesWithMeta(d.db, query.FilterEntitiesParams{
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
			Limit:               input.Limit,
		})
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if len(data) == 0 {
			return d.envResult(noMatchEnv("no entities matched", []any{}), false)
		}
		if meta == nil {
			meta = map[string]any{}
		}
		meta["count"] = len(data)
		if input.Kind == "location" || input.Kind == "mission" {
			for key, val := range d.withFreshness(data) {
				if _, exists := meta[key]; !exists {
					meta[key] = val
				}
			}
		}
		return d.envResult(okEnv(data, meta), false)
	})
}

func registerBlueprintChainTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_blueprint_chain",
		Description: "One-shot blueprint chain: craft time, materials with market prices, and missions that drop the blueprint.",
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input BlueprintChainIn) (*mcp.CallToolResult, map[string]any, error) {
		if d.db == nil {
			return d.requireDB()
		}
		data, err := query.BlueprintChain(d.db, input.Blueprint)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if data == nil {
			return d.envResult(noMatchEnv("blueprint not found", map[string]any{}), false)
		}
		return d.envResult(okEnv(data, map[string]any{}), false)
	})
}
