package orchestrate

import (
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/query"
)

// operatorProjector renders the deterministic compare/trade-plan operator
// results produced by the dual-track fast path.
type operatorProjector struct{}

func (operatorProjector) Supports(string) bool { return true }

func (operatorProjector) Project(st *State) Projection {
	if st == nil || st.Operator == nil {
		return Projection{}
	}
	switch st.Operator.Kind {
	case "compare":
		return projectCompare(st.Operator.Compare)
	case "trade_plan":
		return projectTradePlan(st.Operator.Trade)
	default:
		return Projection{}
	}
}

func projectCompare(res *query.CompareResult) Projection {
	if res == nil || len(res.Rows) == 0 {
		return Projection{}
	}
	names := make([]string, 0, len(res.Rows))
	for _, row := range res.Rows {
		names = append(names, entityDisplayName(row))
	}
	headline := "对比: " + strings.Join(names, " / ")
	facts := []FactBlock{}
	for _, row := range res.Rows {
		value := compareRowText(row, res.Columns)
		if value == "" {
			continue
		}
		facts = append(facts, FactBlock{Label: entityDisplayName(row), Value: value})
	}
	for _, highlight := range res.DiffHighlights {
		facts = append(facts, FactBlock{Label: "差值高亮", Value: highlight})
	}
	var b strings.Builder
	b.WriteString(headline)
	for _, f := range facts {
		b.WriteString("\n- ")
		b.WriteString(f.Label)
		b.WriteString(": ")
		b.WriteString(f.Value)
	}
	return Projection{
		Headline: headline, Facts: facts, Draft: strings.TrimSpace(b.String()),
		Missing: res.Missing, Warnings: res.Warnings,
	}
}

func compareRowText(row map[string]any, columns []string) string {
	parts := []string{}
	for _, col := range columns {
		v, ok := row[col]
		if !ok || v == nil || v == "" {
			continue
		}
		parts = append(parts, col+" "+compareValueText(v))
	}
	if zh := asString(row["zh_name"]); zh != "" && !strings.Contains(asString(row["canonical_name"]), zh) {
		parts = append([]string{"中文名 " + zh}, parts...)
	}
	return strings.Join(parts, "；")
}

func compareValueText(v any) string {
	switch t := v.(type) {
	case float64:
		return trimNumber(t)
	case int64:
		return fmt.Sprintf("%d", t)
	case int:
		return fmt.Sprintf("%d", t)
	default:
		return asString(v)
	}
}

func trimNumber(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

func projectTradePlan(res *query.TradePlanResult) Projection {
	if res == nil {
		return Projection{}
	}
	headline := "跑商路线规划"
	if len(res.Routes) > 0 {
		headline = fmt.Sprintf("跑商路线 Top %d", len(res.Routes))
	}
	facts := []FactBlock{}
	param := tradeParamText(res)
	if param != "" {
		facts = append(facts, FactBlock{Label: "规划参数", Value: param})
	}
	lines := []string{}
	for i, route := range res.Routes {
		value := tradeRouteText(route, res.RoundTrip)
		facts = append(facts, FactBlock{Label: fmt.Sprintf("路线 %d", i+1), Value: value})
		lines = append(lines, value)
	}
	missing := append([]string{}, res.Missing...)
	if len(res.Routes) == 0 {
		missing = append(missing, "no_matching_trade_route")
	}
	var b strings.Builder
	b.WriteString(headline)
	for i, line := range lines {
		b.WriteString(fmt.Sprintf("\n%d. %s", i+1, line))
	}
	if param != "" {
		b.WriteString("\n")
		b.WriteString(param)
	}
	return Projection{
		Headline: headline, Facts: facts, Draft: strings.TrimSpace(b.String()),
		Missing: missing, Warnings: res.Warnings,
	}
}

func tradeParamText(res *query.TradePlanResult) string {
	parts := []string{}
	if res.Ship != "" {
		parts = append(parts, "飞船 "+res.Ship)
	}
	if res.CargoSCU > 0 {
		parts = append(parts, "货舱 "+trimNumber(res.CargoSCU)+" SCU")
	}
	if res.MaxBudget > 0 {
		parts = append(parts, "本金 "+trimNumber(res.MaxBudget)+" aUEC")
	} else {
		parts = append(parts, "本金 不限")
	}
	if res.OriginSystem != "" {
		parts = append(parts, "起点 "+res.OriginSystem)
	}
	if res.RoundTrip {
		parts = append(parts, "往返环线")
	}
	return strings.Join(parts, " · ")
}

func tradeRouteText(route query.TradeRoute, roundTrip bool) string {
	parts := []string{
		route.Commodity + "：" + route.BuyTerminal + " → " + route.SellTerminal,
		trimNumber(route.UnitsSCU) + " SCU",
		"投入 " + trimNumber(route.CapitalUsed) + " aUEC",
		"毛利 " + trimNumber(route.GrossProfit) + " aUEC",
		fmt.Sprintf("ROI %s%%", trimNumber(route.ROIPct)),
	}
	if route.StockLimitSCU > 0 {
		parts = append(parts, "终端库存参考 "+trimNumber(route.StockLimitSCU)+" SCU")
	}
	if roundTrip {
		if route.ReturnCommodity != "" {
			parts = append(parts, "返程 "+route.ReturnCommodity+"："+route.ReturnBuy+" → "+route.ReturnSell)
			parts = append(parts, "返程毛利 "+trimNumber(route.ReturnProfit)+" aUEC")
		}
		parts = append(parts, "环线总毛利 "+trimNumber(route.TotalLoopProfit)+" aUEC")
	}
	return strings.Join(parts, "；")
}
