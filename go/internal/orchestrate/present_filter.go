package orchestrate

import (
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// projectFilter renders sc_filter_entities / sc_locations list results as
// structured facts (bounded to 8 rows) plus a Chinese summary draft.
func projectFilter(st *State) Projection {
	filterRows := evidenceByTool(st, "sc_filter_entities")
	locationRows := evidenceByTool(st, "sc_locations")
	if len(filterRows) == 0 && len(locationRows) == 0 {
		return Projection{}
	}

	facts := []FactBlock{}
	lines := []string{}
	seen := map[string]struct{}{}
	add := func(row map[string]any, describe func(map[string]any) string) {
		name := entityDisplayName(row)
		if name == "" {
			return
		}
		if _, dup := seen[name]; dup {
			return
		}
		seen[name] = struct{}{}
		desc := describe(row)
		facts = append(facts, FactBlock{Label: name, Value: desc})
		if desc != "" {
			lines = append(lines, name+"："+desc)
		} else {
			lines = append(lines, name)
		}
	}

	for _, row := range filterRows {
		if len(facts) >= 8 {
			break
		}
		add(row, filterRowDescription)
	}
	for _, row := range locationRows {
		if len(facts) >= 8 {
			break
		}
		add(row, locationRowDescription)
	}
	if len(facts) == 0 {
		return Projection{}
	}

	total := len(facts)
	if meta := evidenceMetaByTool(st, "sc_filter_entities"); meta != nil {
		if n := int(anyx.Int64(meta["count"])); n > total {
			total = n
		}
	}
	if meta := evidenceMetaByTool(st, "sc_locations"); meta != nil {
		if n := int(anyx.Int64(meta["count"])); n > total {
			total = n
		}
	}

	headline := facts[0].Label + " 等 " + formatNum(total) + " 条筛选结果"
	if total == 1 {
		headline = facts[0].Label
	}

	var b strings.Builder
	b.WriteString("筛选结果（" + formatNum(total) + " 条）：")
	for _, line := range lines {
		if line == "" {
			continue
		}
		b.WriteString("\n- ")
		b.WriteString(line)
	}
	if total > len(facts) {
		b.WriteString("\n（仅展示前 " + formatNum(len(facts)) + " 条，共 " + formatNum(total) + " 条。）")
	}

	return Projection{
		Headline: headline,
		Facts:    facts,
		Draft:    strings.TrimSpace(b.String()),
	}
}

// filterRowDescription keeps only fields present in the row so it never
// fabricates a missing attribute.
func filterRowDescription(row map[string]any) string {
	parts := []string{}
	if v := asString(row["manufacturer"]); v != "" {
		parts = append(parts, "厂商 "+v)
	}
	if row["cargo_scu"] != nil {
		if v := formatNum(row["cargo_scu"]); v != "" {
			parts = append(parts, "货舱 "+v+" SCU")
		}
	}
	if row["min_buy_price"] != nil {
		price := "最低买价 " + formatNum(row["min_buy_price"]) + " aUEC"
		if term := asString(row["min_buy_terminal"]); term != "" {
			price += " @ " + term
		}
		parts = append(parts, price)
	}
	if v := asString(row["career"]); v != "" {
		parts = append(parts, "职业 "+v)
	}
	if v := asString(row["foci"]); v != "" {
		parts = append(parts, "用途 "+v)
	}
	if v := asString(row["size"]); v != "" {
		parts = append(parts, "尺寸 "+v)
	} else if row["size"] != nil {
		if v := formatNum(row["size"]); v != "" {
			parts = append(parts, "尺寸 S"+v)
		}
	}
	if v := asString(row["item_type"]); v != "" {
		parts = append(parts, "类别 "+v)
	}
	if v := asString(row["grade"]); v != "" {
		parts = append(parts, "等级 "+v)
	}
	if v := asString(row["class"]); v != "" {
		parts = append(parts, "级别 "+v)
	}
	if v := asString(row["mission_type"]); v != "" {
		parts = append(parts, "任务类型 "+v)
	}
	if v := asString(row["contractor"]); v != "" {
		parts = append(parts, "势力 "+v)
	}
	if v := asString(row["systems"]); v != "" {
		parts = append(parts, "星系 "+v)
	}
	if v := asString(row["reputation_rank"]); v != "" {
		parts = append(parts, "声望 "+v)
	}
	if row["reward_uec"] != nil {
		if v := formatNum(row["reward_uec"]); v != "" {
			parts = append(parts, "报酬 "+v+" aUEC")
		}
	}
	if row["cost_uec"] != nil {
		if v := formatNum(row["cost_uec"]); v != "" {
			parts = append(parts, "手续费 "+v+" aUEC")
		}
	}
	if truthy(row["can_be_shared"]) {
		parts = append(parts, "可共享")
	}
	if truthy(row["has_blueprint_reward"]) {
		parts = append(parts, "有蓝图奖励")
	}
	if v := craftTimeText(row); v != "" {
		parts = append(parts, "制造时间 "+v)
	}
	if row["ingredient_count"] != nil {
		if v := formatNum(row["ingredient_count"]); v != "" {
			parts = append(parts, "材料 "+v+" 项")
		}
	}
	if row["mission_count"] != nil {
		if v := formatNum(row["mission_count"]); v != "" {
			parts = append(parts, "掉落任务 "+v)
		}
	}
	if v := asString(row["pool_name"]); v != "" {
		parts = append(parts, "获取池 "+v)
	}
	return joinNonEmpty(parts, " · ")
}

// locationRowDescription renders location_directory rows without inventing
// coordinates or counts that the query did not return.
func locationRowDescription(row map[string]any) string {
	parts := []string{}
	if v := asString(row["entity_kind"]); v != "" {
		parts = append(parts, "类型 "+v)
	}
	if v := asString(row["location_type"]); v != "" && v != asString(row["entity_kind"]) {
		parts = append(parts, "地点类型 "+v)
	}
	if v := asString(row["system"]); v != "" {
		parts = append(parts, "星系 "+v)
	}
	if v := asString(row["planet"]); v != "" {
		parts = append(parts, "行星 "+v)
	}
	if v := asString(row["moon"]); v != "" {
		parts = append(parts, "卫星 "+v)
	}
	if truthy(row["has_trade_prices"]) {
		parts = append(parts, "有交易报价")
	}
	if row["mission_count"] != nil {
		if v := formatNum(row["mission_count"]); v != "" {
			parts = append(parts, "任务 "+v)
		}
	}
	return joinNonEmpty(parts, " · ")
}
