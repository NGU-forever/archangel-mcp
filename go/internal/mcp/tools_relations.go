package mcp

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/query"
)

func registerRelationTools(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_query_relations",
		Description: "Query inbound/outbound entity relations (blueprint materials, mission locations/rewards, ship spawns) from the local DB.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input QueryRelationsIn) (*mcp.CallToolResult, map[string]any, error) {
		if d.db == nil {
			return d.requireDB()
		}
		limit := input.Limit
		if limit <= 0 {
			limit = 25
		}
		data, err := query.QueryRelationsByKind(d.db, input.Entity, input.EntityKind, input.RelType, input.Direction, input.System, limit)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if len(data) == 0 {
			return d.envResult(noMatchEnv("no relations matched", []any{}), false)
		}
		return d.envResult(okEnv(data, map[string]any{"count": len(data)}), false)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_filter_entities",
		Description: "Filter ships/missions/blueprints/locations by attributes (cargo, manufacturer, price, career, system).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input FilterEntitiesIn) (*mcp.CallToolResult, map[string]any, error) {
		if d.db == nil {
			return d.requireDB()
		}
		data, err := query.FilterEntities(d.db, query.FilterEntitiesParams{
			Kind:         input.Kind,
			Manufacturer: input.Manufacturer,
			System:       input.System,
			Career:       input.Career,
			MinCargoSCU:  input.MinCargoSCU,
			MaxPrice:     input.MaxPrice,
			BuyableOnly:  input.BuyableOnly,
			SortBy:       input.SortBy,
			Limit:        input.Limit,
		})
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if len(data) == 0 {
			return d.envResult(noMatchEnv("no entities matched", []any{}), false)
		}
		return d.envResult(okEnv(data, map[string]any{"count": len(data)}), false)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_blueprint_chain",
		Description: "One-shot blueprint chain: craft time, materials with market prices, and missions that drop the blueprint.",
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
