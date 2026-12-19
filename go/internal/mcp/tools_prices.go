package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/query"
)

func registerBestPricesTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_best_prices",
		Description: "Best buy/sell prices for a commodity across terminals (local UEX snapshot). Pass terminal (with or without commodity) to list that terminal's shelf prices or cross-check one commodity there. Optional cargo_scu/max_budget add meta.trade_profit.",
		InputSchema: inputSchemaWithEnums[BestPricesIn](map[string][]string{
			"side": enumPriceSides,
		}),
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input BestPricesIn) (*mcp.CallToolResult, map[string]any, error) {
		if d.db == nil {
			return d.requireDB()
		}
		commodity := strings.TrimSpace(input.Commodity)
		terminal := strings.TrimSpace(input.Terminal)
		if commodity == "" && terminal == "" {
			return d.envResult(errEnv("commodity or terminal is required"), true)
		}
		switch {
		case terminal != "" && commodity == "":
			return bestPricesTerminalOnly(d, input)
		case terminal != "":
			return bestPricesCross(d, input)
		default:
			return bestPricesCommodity(d, input)
		}
	})
}

// bestPricesCommodity keeps the original commodity-only behavior.
func bestPricesCommodity(d serverDeps, input BestPricesIn) (*mcp.CallToolResult, map[string]any, error) {
	commodity := strings.TrimSpace(input.Commodity)
	side := input.Side
	if side == "" {
		side = "sell"
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 8
	}
	var data []map[string]any
	var err error
	if strings.TrimSpace(input.Location) != "" {
		data, err = query.BestPricesInLocation(d.db, commodity, side, input.Location, limit)
	} else {
		data, err = query.BestPrices(d.db, commodity, side, input.System, limit)
	}
	if err != nil {
		return d.envResult(errEnv(err.Error()), true)
	}
	meta := d.withFreshness(data)
	meta["source"] = "uex"
	d.attachTradeProfit(meta, commodity, input.System, input.CargoSCU, input.MaxBudget)
	if len(data) == 0 {
		meta = applyCoverage(d.db, meta, CoverageOpts{
			Coverage:   coverageMissing,
			Domains:    []string{"trade"},
			SearchTerm: commodity,
			GapNote:    "本地快照无该商品报价",
		})
		msg := fmt.Sprintf("no prices for commodity=%q side=%q", commodity, side)
		return d.envResult(noMatchPriceEnv(msg, meta), false)
	}
	meta = applyCoverage(d.db, meta, CoverageOpts{
		Coverage:   coverageComplete,
		Domains:    []string{"trade"},
		SearchTerm: commodity,
	})
	return d.envResult(okEnv(slimPayload(data), meta), false)
}

// bestPricesTerminalOnly absorbs sc_terminal_prices: side stays empty by
// default so both buy and sell rows are listed.
func bestPricesTerminalOnly(d serverDeps, input BestPricesIn) (*mcp.CallToolResult, map[string]any, error) {
	terminal := strings.TrimSpace(input.Terminal)
	var data []map[string]any
	var err error
	if strings.TrimSpace(input.Location) != "" {
		data, err = query.TerminalPricesInLocation(d.db, input.Location, input.Side)
	} else {
		data, err = query.TerminalPrices(d.db, terminal, input.Side)
	}
	if err != nil {
		return d.envResult(errEnv(err.Error()), true)
	}
	if len(data) == 0 {
		meta := applyCoverage(d.db, map[string]any{}, CoverageOpts{
			Coverage:   coverageMissing,
			Domains:    []string{"trade"},
			SearchTerm: terminal,
			GapNote:    "本地快照无该终端报价",
		})
		return d.envResult(noMatchWithMeta(fmt.Sprintf("no prices for terminal=%q", terminal), []any{}, meta), false)
	}
	meta := d.withFreshness(data)
	meta["source"] = "uex"
	meta = applyCoverage(d.db, meta, CoverageOpts{
		Coverage:   coverageComplete,
		Domains:    []string{"trade"},
		SearchTerm: terminal,
	})
	return d.envResult(okEnv(slimPayload(data), meta), false)
}

// bestPricesCross answers "what does commodity X cost at terminal Y" by
// resolving the commodity to canonical names, then filtering terminal rows.
func bestPricesCross(d serverDeps, input BestPricesIn) (*mcp.CallToolResult, map[string]any, error) {
	terminal := strings.TrimSpace(input.Terminal)
	commodity := strings.TrimSpace(input.Commodity)
	var data []map[string]any
	var err error
	if strings.TrimSpace(input.Location) != "" {
		data, err = query.TerminalPricesInLocation(d.db, input.Location, input.Side)
	} else {
		data, err = query.TerminalPrices(d.db, terminal, input.Side)
	}
	if err != nil {
		return d.envResult(errEnv(err.Error()), true)
	}
	names, err := d.commodityNames(commodity)
	if err != nil {
		return d.envResult(errEnv(err.Error()), true)
	}
	filtered := filterPricesByCommodity(data, names)
	limit := input.Limit
	if limit <= 0 {
		limit = 8
	}
	if len(filtered) > limit {
		filtered = filtered[:limit]
	}
	meta := d.withFreshness(filtered)
	meta["source"] = "uex"
	d.attachTradeProfit(meta, commodity, input.System, input.CargoSCU, input.MaxBudget)
	if len(filtered) == 0 {
		meta = applyCoverage(d.db, meta, CoverageOpts{
			Coverage:   coverageMissing,
			Domains:    []string{"trade"},
			SearchTerm: commodity + " " + terminal,
		})
		msg := fmt.Sprintf("no prices for commodity=%q at terminal=%q", commodity, terminal)
		return d.envResult(noMatchPriceEnv(msg, meta), false)
	}
	meta = applyCoverage(d.db, meta, CoverageOpts{
		Coverage:   coverageComplete,
		Domains:    []string{"trade"},
		SearchTerm: commodity,
	})
	return d.envResult(okEnv(slimPayload(filtered), meta), false)
}

func (d serverDeps) commodityNames(commodity string) (map[string]bool, error) {
	matches, err := query.ResolveName(d.db, commodity)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, m := range matches {
		kind, _ := m["kind"].(string)
		name, _ := m["canonical_name"].(string)
		if kind == "commodity" && name != "" {
			names[name] = true
		}
	}
	return names, nil
}

func filterPricesByCommodity(rows []map[string]any, names map[string]bool) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		name, _ := row["commodity"].(string)
		if names[name] {
			out = append(out, row)
		}
	}
	return out
}

// attachTradeProfit adds meta.trade_profit/trade_profit_error when the caller
// supplied cargo_scu or max_budget.
func (d serverDeps) attachTradeProfit(meta map[string]any, commodity, system string, cargoSCU, maxBudget float64) {
	if cargoSCU <= 0 && maxBudget <= 0 {
		return
	}
	profit, err := query.CalcTradeProfit(d.db, commodity, system, cargoSCU, maxBudget)
	if err != nil {
		meta["trade_profit_error"] = err.Error()
		return
	}
	meta["trade_profit"] = profit
}

// noMatchPriceEnv keeps trade_profit fields on the no-match envelope so callers
// still see why a route calculation could not be attached to rows.
func noMatchPriceEnv(message string, meta map[string]any) map[string]any {
	return noMatchWithMeta(message, nil, meta)
}
