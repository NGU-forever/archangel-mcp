package orchestrate

import (
	"database/sql"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

// tradeProjector renders the deterministic CalcTradeProfit output attached by
// attachTradeProfit. It only activates for trade primaries with a profit result,
// so plain price questions keep their existing answer-bypass path.
type tradeProjector struct{}

func (tradeProjector) Supports(primary string) bool {
	return primary == "trade" || primary == "trade_route"
}

func (tradeProjector) Project(st *State) Projection {
	if st == nil || len(st.TradeProfit) == 0 {
		return Projection{}
	}
	return projectTrade(st)
}

// attachTradeProfit runs the calculator before presentation when the trade
// question carries a cargo/budget slot. Slots are consumed as min_cargo_scu
// (cargo capacity) and max_price (capital budget).
func attachTradeProfit(db *sql.DB, st *State) {
	if db == nil || st == nil || (st.Primary != "trade" && st.Primary != "trade_route") {
		return
	}
	hasCargo := slotPresent(st.Slots, "min_cargo_scu")
	hasBudget := slotPresent(st.Slots, "max_price")
	if !hasCargo && !hasBudget {
		return
	}
	commodity := asString(st.Slots["commodity"])
	if commodity == "" && !slotPresent(st.Slots, "ship") {
		commodity = searchTermFromState(st)
	}
	if commodity == "" {
		return
	}
	profit, err := query.CalcTradeProfit(db, commodity, asString(st.Slots["system"]),
		anyx.Float(st.Slots["min_cargo_scu"]), anyx.Float(st.Slots["max_price"]))
	if err != nil || len(profit) == 0 {
		return
	}
	st.TradeProfit = profit
}

func projectTrade(st *State) Projection {
	tp := st.TradeProfit
	commodity := anyx.First(asString(tp["commodity"]), "该商品")
	status := asString(tp["status"])
	if status != "ok" && status != "unprofitable" {
		msg := anyx.First(asString(tp["message"]), "本地报价不足，无法计算跑商利润。")
		return Projection{
			Headline: commodity + " 跑商利润测算",
			Facts:    []FactBlock{{Label: "跑商利润", Value: msg}},
			Draft:    commodity + " 跑商利润：" + msg,
			Warnings: []string{"trade_profit: " + msg},
		}
	}
	units := anyx.Float(tp["units_scu"])
	gross := anyx.Float(tp["gross_profit_auec"])
	perSCU := anyx.Float(tp["profit_per_scu"])
	facts := []FactBlock{
		{Label: "单趟毛利", Value: formatNum(gross) + " aUEC（" + formatNum(units) +
			" SCU，单位利润 " + formatNum(perSCU) + " aUEC/SCU）"},
		{Label: "买入终端", Value: formatNum(tp["buy_price"]) + " aUEC @ " +
			anyx.First(asString(tp["buy_terminal"]), "未知终端")},
		{Label: "卖出终端", Value: formatNum(tp["sell_price"]) + " aUEC @ " +
			anyx.First(asString(tp["sell_terminal"]), "未知终端")},
		{Label: "投入与收入", Value: "投入 " + formatNum(tp["capital_auec"]) + " aUEC，收入 " +
			formatNum(tp["revenue_auec"]) + " aUEC"},
	}
	draft := []string{
		"买入 " + formatNum(tp["buy_price"]) + " aUEC @ " + anyx.First(asString(tp["buy_terminal"]), "未知终端"),
		"卖出 " + formatNum(tp["sell_price"]) + " aUEC @ " + anyx.First(asString(tp["sell_terminal"]), "未知终端"),
		"按 " + formatNum(units) + " SCU 计算，投入 " + formatNum(tp["capital_auec"]) +
			" aUEC，毛收入 " + formatNum(tp["revenue_auec"]) + " aUEC，单趟毛利 " +
			formatNum(gross) + " aUEC。",
	}
	warnings := []string{}
	if anyx.Bool(tp["stale"]) {
		warnings = append(warnings, "trade_profit: 买卖价快照与 Live "+anyx.First(asString(tp["game_version"]), "当前版本")+
			" 不一致（stale），需外部校准后再按当前 Live 报价决策。")
	}
	if anyx.Bool(tp["unconstrained"]) {
		warnings = append(warnings, "trade_profit: 未提供货舱/预算，按 1 SCU 基准计算；请提供 cargo_scu 或 max_budget 获取整船利润。")
	}
	if status == "unprofitable" {
		warnings = append(warnings, "trade_profit: 买入价不低于卖出价，单趟毛利为负，勿当作可盈利路线。")
	}
	if anyx.Bool(tp["budget_limited"]) {
		draft = append(draft, "预算受限：已按 max_budget 截断可购数量。")
	}
	if anyx.Bool(tp["cargo_limited"]) {
		draft = append(draft, "货舱受限：已按 cargo_scu 截断可购数量。")
	}
	headline := commodity + " 单趟跑商利润"
	var b strings.Builder
	b.WriteString(headline + "：")
	for i, line := range draft {
		if i > 0 {
			b.WriteString("\n- ")
		}
		b.WriteString(line)
	}
	return Projection{
		Headline: headline,
		Facts:    facts,
		Draft:    b.String(),
		Warnings: warnings,
	}
}
