package orchestrate

import (
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

// projectBlueprint renders the sc_blueprint_chain bundle: craft time, pool,
// dropping missions, and per-material market buy prices. It never derives a
// price from anything other than the row's own best_buy_price and surfaces
// price_stale / missing_price explicitly.
func projectBlueprint(st *State) Projection {
	data := anyx.StringMap(evidenceDataByTool(st, "sc_blueprint_chain"))
	if len(data) == 0 {
		return Projection{}
	}
	bp := anyx.StringMap(data["blueprint"])
	if bp == nil {
		bp = map[string]any{}
	}
	obtain := anyx.StringMap(data["obtain"])
	if obtain == nil {
		obtain = map[string]any{}
	}
	materials := anyx.Maps(data["materials"])
	missions := anyx.Maps(obtain["missions"])

	name := anyx.FirstField(bp, "name", "output_name")
	zh := anyx.FirstField(bp, "display_zh", "output_zh")
	output := anyx.FirstField(bp, "output_name")
	outputZh := anyx.FirstField(bp, "output_zh")
	poolName := anyx.FirstField(bp, "pool_name")
	if poolName == "" {
		poolName = anyx.FirstField(obtain, "pool_name")
	}
	craftTime := craftTimeText(bp)

	warnings := []string{}
	missing := []string{}
	facts := []FactBlock{}
	draft := []string{}

	headline := name
	if headline == "" {
		headline = "蓝图链路"
	} else {
		headline += " 蓝图链路"
	}

	blueprintValue := name
	if blueprintValue == "" {
		blueprintValue = zh
	} else if zh != "" && zh != name {
		blueprintValue += "（" + zh + "）"
	}
	if blueprintValue != "" {
		if output != "" && output != name {
			blueprintValue += " → 产物 " + output
			if outputZh != "" && outputZh != output {
				blueprintValue += "（" + outputZh + "）"
			}
		}
		facts = append(facts, FactBlock{Label: "蓝图", Value: blueprintValue})
	}
	if craftTime != "" {
		facts = append(facts, FactBlock{Label: "制造时间", Value: craftTime})
	}
	if poolName != "" {
		facts = append(facts, FactBlock{Label: "获取池", Value: poolName})
	}

	if len(missions) > 0 {
		facts = append(facts, FactBlock{Label: "掉落任务", Value: missionListText(missions)})
		draft = append(draft, "掉落任务："+missionListText(missions))
	} else if poolName != "" {
		warnings = append(warnings, "本地未收录该蓝图池的任务清单，勿编造具体掉落任务。")
	}

	if len(materials) > 0 {
		mp := renderBlueprintMaterials(data, materials)
		facts = append(mp.headFacts, facts...)
		facts = append(facts, mp.rowFacts...)
		draft = append(mp.headDraft, draft...)
		draft = append(draft, mp.rowDrafts...)
		missing = append(missing, mp.missing...)
		warnings = append(warnings, mp.warnings...)
	}

	if len(facts) == 0 {
		return Projection{}
	}

	var b strings.Builder
	b.WriteString(headline + "：")
	if craftTime != "" {
		b.WriteString("制造时间 " + craftTime + "。")
	}
	if poolName != "" {
		b.WriteString("获取池 " + poolName + "。")
	}
	for _, line := range draft {
		b.WriteString("\n- ")
		b.WriteString(line)
	}

	return Projection{
		Headline: headline,
		Facts:    facts,
		Draft:    strings.TrimSpace(b.String()),
		Missing:  anyx.Unique(missing),
		Warnings: anyx.Unique(warnings),
	}
}

// blueprintMaterialView is the split rendering of the recipe block so
// projectBlueprint stays under the function-size budget.
type blueprintMaterialView struct {
	headFacts []FactBlock
	rowFacts  []FactBlock
	headDraft []string
	rowDrafts []string
	missing   []string
	warnings  []string
}

func renderBlueprintMaterials(data map[string]any, materials []map[string]any) blueprintMaterialView {
	view := blueprintMaterialView{}
	head := []string{}
	if summary := materialSummary(materials); summary != "" {
		head = append(head, summary)
	}
	costText, costWarnings := blueprintCostText(blueprintCostSummary(data, materials))
	if costText != "" {
		head = append(head, costText)
	}
	if len(head) > 0 {
		value := joinNonEmpty(head, "；")
		view.headFacts = append(view.headFacts, FactBlock{Label: "制造材料", Value: value})
		view.headDraft = append(view.headDraft, "制造材料："+value)
	}
	view.warnings = append(view.warnings, costWarnings...)
	for _, m := range materials {
		name := anyx.FirstField(m, "name", "canonical_name")
		if name == "" {
			continue
		}
		value, isMissing, isStale := materialValue(m)
		view.rowFacts = append(view.rowFacts, FactBlock{Label: "材料 " + name, Value: value})
		view.rowDrafts = append(view.rowDrafts, materialDraftLine(name, m, value))
		if isMissing {
			view.missing = append(view.missing, name)
			view.warnings = append(view.warnings, "材料 "+name+" 未收录买价（missing_price），勿编造价格。")
		}
		if isStale {
			view.warnings = append(view.warnings, "材料 "+name+" 的价格快照可能过时（stale），勿当成当前 Live 价格。")
		}
	}
	return view
}

// blueprintCostSummary prefers the deterministic chain field and recomputes it
// only for legacy/hand-built evidence that predates cost_summary.
func blueprintCostSummary(data map[string]any, materials []map[string]any) map[string]any {
	if cs := anyx.StringMap(data["cost_summary"]); len(cs) > 0 {
		return cs
	}
	return query.ComputeBlueprintCostSummary(materials)
}

// blueprintCostText renders the reference cost plus explicit incompleteness.
func blueprintCostText(cost map[string]any) (string, []string) {
	if len(cost) == 0 {
		return "", nil
	}
	total := anyx.Float(cost["estimated_min_cost"])
	priced := anyx.Int64(cost["priced_materials"])
	totalMaterials := anyx.Int64(cost["total_materials"])
	unpriced := anyx.Strings(cost["unpriced_materials"])
	missing := anyx.Bool(cost["has_missing_price"]) || len(unpriced) > 0
	text := "参考材料总成本无法估算（0/" + formatNum(totalMaterials) + " 种材料有报价）"
	if priced > 0 {
		text = "参考材料总成本 " + formatNum(total) + " aUEC（按 " + formatNum(priced) + "/" +
			formatNum(totalMaterials) + " 种有报价材料最低买价估算）"
	}
	warnings := []string{}
	if missing {
		if len(unpriced) > 0 {
			text += "；缺价 " + formatNum(len(unpriced)) + " 项未计入"
		} else {
			text += "；存在缺价材料未计入"
		}
		names := anyx.First(joinNonEmpty(unpriced, "、"), "部分材料")
		warnings = append(warnings, "材料总成本不完整："+names+
			" 缺买价，未计入 estimated_min_cost，勿当成完整造价。")
	}
	if anyx.Bool(cost["stale"]) {
		text += "；含过时报价，需按当前 Live 校准"
		warnings = append(warnings, "材料总成本含过时报价（stale），需按当前 Live 外部校准。")
	}
	return text, warnings
}

// materialSummary renders the compact recipe line, e.g.
// 「Agricium ×1.5 SCU、Bexalite ×2 SCU」or「Titanium ×4」for counted items.
func materialSummary(materials []map[string]any) string {
	parts := []string{}
	for _, m := range materials {
		name := anyx.FirstField(m, "name", "canonical_name")
		if name == "" {
			continue
		}
		qty := formatNum(m["qty"])
		if qty == "" {
			parts = append(parts, name)
			continue
		}
		unit := asString(m["unit"])
		if unit == "" || unit == "count" {
			parts = append(parts, name+" ×"+qty)
			continue
		}
		parts = append(parts, name+" ×"+qty+" "+unit)
	}
	return joinNonEmpty(parts, "、")
}

// materialValue renders one material row. It returns whether the price is
// missing and whether the stored price is stale compared with Live.
func materialValue(m map[string]any) (value string, missing, stale bool) {
	parts := []string{}
	qty := formatNum(m["qty"])
	unit := asString(m["unit"])
	if unit == "" {
		unit = "SCU"
	}
	if qty != "" {
		if unit == "count" {
			parts = append(parts, "×"+qty)
		} else {
			parts = append(parts, qty+" "+unit)
		}
	}
	if v := asString(m["ingredient_kind"]); v != "" && v != "resource" {
		parts = append(parts, "类型 "+v)
	}

	if m["best_buy_price"] != nil && !truthy(m["missing_price"]) {
		price := "最低买价 " + formatNum(m["best_buy_price"]) + " aUEC"
		if term := asString(m["best_buy_terminal"]); term != "" {
			price += " @ " + term
		}
		if truthy(m["price_stale"]) {
			stale = true
			price += "（快照可能过时）"
		}
		parts = append(parts, price)
	} else {
		missing = true
		parts = append(parts, "未收录买价（missing_price）")
	}
	return joinNonEmpty(parts, " · "), missing, stale
}

func materialDraftLine(name string, m map[string]any, value string) string {
	line := "材料 " + name
	if value != "" {
		line += "：" + value
	}
	return line
}

// missionListText joins the obtain.missions rows without adding made-up data.
func missionListText(missions []map[string]any) string {
	parts := []string{}
	for i, m := range missions {
		if i >= 5 {
			parts = append(parts, "等 "+formatNum(len(missions))+" 个任务")
			break
		}
		name := anyx.FirstField(m, "title", "canonical_name", "debug_name", "name")
		if name == "" {
			continue
		}
		detail := []string{}
		if v := anyx.FirstField(m, "contractor"); v != "" {
			detail = append(detail, v)
		}
		if m["reward_uec"] != nil {
			if v := formatNum(m["reward_uec"]); v != "" {
				detail = append(detail, "报酬 "+v+" aUEC")
			}
		}
		if len(detail) > 0 {
			name += "（" + joinNonEmpty(detail, " · ") + "）"
		}
		parts = append(parts, name)
	}
	return joinNonEmpty(parts, "、")
}

// craftTimeText prefers the stored label and otherwise converts seconds.
func craftTimeText(row map[string]any) string {
	if v := asString(row["craft_time_label"]); v != "" {
		return v
	}
	seconds := anyx.Float(row["craft_time_seconds"])
	if seconds <= 0 {
		return ""
	}
	if seconds < 60 {
		return formatNum(seconds) + " 秒"
	}
	minutes := seconds / 60
	return formatNum(minutes) + " 分钟"
}
