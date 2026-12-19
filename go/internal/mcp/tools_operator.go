package mcp

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/operators"
	"github.com/frankxiong/sc-search/internal/query"
)

func registerOperatorTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_operator",
		Description: "Deterministic heavy-lifting operators: op=compare (2-4 same-type ships/blueprints/commodities side-by-side matrix), op=trade_plan (cargo/budget/system/round-trip hauling routes), op=blueprint_chain (craft time, materials with market prices, and drop missions).",
		InputSchema: inputSchemaWithEnums[OperatorIn](map[string][]string{
			"op":   enumOperatorOps,
			"kind": enumCompareKinds,
		}),
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input OperatorIn) (*mcp.CallToolResult, map[string]any, error) {
		if d.db == nil {
			return d.requireDB()
		}
		switch strings.ToLower(strings.TrimSpace(input.Op)) {
		case "compare":
			return d.runCompareOp(input)
		case "trade_plan":
			return d.runTradePlanOp(input)
		case "blueprint_chain":
			return d.runBlueprintChainOp(input)
		default:
			return d.envResult(errEnv("op must be compare, trade_plan, or blueprint_chain"), true)
		}
	})
}

func (d serverDeps) runCompareOp(input OperatorIn) (*mcp.CallToolResult, map[string]any, error) {
	if len(input.Entities) < 2 {
		return d.envResult(errEnv("compare requires at least 2 entities"), true)
	}
	res, err := operators.CompareEntities(d.db, input.Kind, input.Entities)
	if err != nil {
		return d.envResult(errEnv(err.Error()), true)
	}
	cov := coverageComplete
	gapNote := ""
	if len(res.Missing) > 0 {
		cov = coveragePartial
		gapNote = "未命中实体: " + strings.Join(res.Missing, ", ")
	}
	meta := applyCoverage(d.db, map[string]any{
		"op":    "compare",
		"count": len(res.Resolved),
	}, CoverageOpts{
		Coverage:   cov,
		Domains:    []string{res.Kind},
		SearchTerm: strings.Join(input.Entities, " "),
		GapNote:    gapNote,
	})
	if slimmed, ok := slimPayload(res.Resolved).([]map[string]any); ok {
		res.Resolved = slimmed
	}
	return d.envResult(okEnv(res, meta), false)
}

func (d serverDeps) runTradePlanOp(input OperatorIn) (*mcp.CallToolResult, map[string]any, error) {
	var ship, commodity string
	for _, name := range input.Entities {
		matches, err := query.ResolveName(d.db, name)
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
	excludeIllegal := true
	if input.ExcludeIllegal != nil {
		excludeIllegal = *input.ExcludeIllegal
	}
	opts := operators.TradePlanOpts{
		Ship:           ship,
		Commodity:      commodity,
		CargoSCU:       input.CargoSCU,
		MaxBudget:      input.MaxBudget,
		OriginSystem:   input.System,
		SameSystemOnly: input.SameSystemOnly,
		ExcludeIllegal: excludeIllegal,
		AllowIllegal:   !excludeIllegal,
		RoundTrip:      input.RoundTrip,
		Limit:          input.Limit,
	}
	res, err := operators.PlanTradeRoutes(d.db, opts)
	if err != nil {
		return d.envResult(errEnv(err.Error()), true)
	}
	cov := coverageComplete
	if res.Stale {
		cov = coverageSnapshotStale
	}
	if len(res.Routes) == 0 {
		cov = coverageMissing
	}
	meta := query.AttachFreshness(d.db, map[string]any{
		"op":           "trade_plan",
		"source":       "uex",
		"game_version": res.GameVersion,
		"stale":        res.Stale,
		"count":        len(res.Routes),
	})
	meta = applyCoverage(d.db, meta, CoverageOpts{
		Coverage:   cov,
		Domains:    []string{"trade"},
		SearchTerm: anyx.First(commodity, ship),
		GapNote:    strings.Join(res.Missing, "; "),
	})
	return d.envResult(okEnv(res, meta), false)
}

func (d serverDeps) runBlueprintChainOp(input OperatorIn) (*mcp.CallToolResult, map[string]any, error) {
	bp := strings.TrimSpace(input.Blueprint)
	if bp == "" && len(input.Entities) > 0 {
		bp = strings.TrimSpace(input.Entities[0])
	}
	if bp == "" {
		return d.envResult(errEnv("blueprint is required for blueprint_chain"), true)
	}
	data, err := query.BlueprintChain(d.db, bp)
	if err != nil {
		return d.envResult(errEnv(err.Error()), true)
	}
	if data == nil {
		meta := applyCoverage(d.db, map[string]any{"op": "blueprint_chain"}, CoverageOpts{
			Coverage:   coverageMissing,
			Domains:    []string{"blueprint"},
			SearchTerm: bp,
			GapNote:    "本地未收录该蓝图",
		})
		return d.envResult(noMatchWithMeta("blueprint not found", map[string]any{}, meta), false)
	}
	cov := coverageComplete
	gapNote := ""
	if cost, ok := data["cost_summary"].(map[string]any); ok && anyx.Bool(cost["has_missing_price"]) {
		cov = coveragePartial
		gapNote = "部分制作材料在本地缺少市场买价，未计入 estimated_min_cost"
	}
	meta := applyCoverage(d.db, map[string]any{"op": "blueprint_chain"}, CoverageOpts{
		Coverage:   cov,
		Domains:    []string{"blueprint", "trade"},
		SearchTerm: bp,
		GapNote:    gapNote,
	})
	return d.envResult(okEnv(slimPayload(data), meta), false)
}
