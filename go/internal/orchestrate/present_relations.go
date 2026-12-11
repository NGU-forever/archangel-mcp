package orchestrate

import (
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// relationGroup is one rel_type + direction bucket.
type relationGroup struct {
	Label string
	Names []string
	Seen  map[string]struct{}
	Tag   string
}

// projectRelations groups sc_query_relations rows by rel_type + direction and
// renders them as human-readable buckets (e.g. "需要 Gold 的蓝图").
func projectRelations(st *State) Projection {
	rows := evidenceByTool(st, "sc_query_relations")
	if len(rows) == 0 {
		return Projection{}
	}
	anchor := relationAnchor(rows, st)

	order := []string{}
	groups := map[string]*relationGroup{}
	for _, row := range rows {
		relType := asString(row["rel_type"])
		direction := asString(row["direction"])
		key := relType + "|" + direction
		g := groups[key]
		if g == nil {
			g = &relationGroup{
				Label: relationGroupLabel(relType, direction, anchor),
				Seen:  map[string]struct{}{},
			}
			groups[key] = g
			order = append(order, key)
		}
		name := relationOtherName(row, direction)
		if name == "" {
			continue
		}
		if qty := formatNum(row["qty"]); qty != "" && relType == "blueprint_requires" {
			if direction == "outbound" {
				name += " ×" + qty
			} else {
				name += "（需 " + qty + "）"
			}
		}
		if _, dup := g.Seen[name]; dup {
			continue
		}
		g.Seen[name] = struct{}{}
		g.Names = append(g.Names, name)
		if g.Tag == "" {
			g.Tag = relationMetaTag(row)
		}
	}
	if len(order) == 0 {
		return Projection{}
	}

	facts := []FactBlock{}
	draftLines := []string{}
	for _, key := range order {
		if len(facts) >= 8 {
			break
		}
		g := groups[key]
		if len(g.Names) == 0 {
			continue
		}
		value := joinNonEmpty(g.Names, "、")
		if g.Tag != "" {
			value += "（" + g.Tag + "）"
		}
		facts = append(facts, FactBlock{Label: g.Label, Value: value})
		draftLines = append(draftLines, g.Label+"："+value)
	}
	if len(facts) == 0 {
		return Projection{}
	}

	headline := anchor + " 的关系"
	if anchor == "" {
		headline = "实体关系"
	}
	if n := len(rows); n > 0 {
		headline += "（" + formatNum(n) + " 条）"
	}

	var b strings.Builder
	b.WriteString(headline + "：")
	for _, line := range draftLines {
		b.WriteString("\n- ")
		b.WriteString(line)
	}

	return Projection{
		Headline: headline,
		Facts:    facts,
		Draft:    strings.TrimSpace(b.String()),
	}
}

// relationAnchor finds the entity the relations were queried for. The row's
// own direction and endpoints already encode it, so no extra state is needed.
func relationAnchor(rows []map[string]any, st *State) string {
	for _, row := range rows {
		if asString(row["direction"]) == "outbound" {
			if v := asString(row["from_name"]); v != "" {
				return v
			}
		}
		if v := asString(row["to_name"]); v != "" {
			return v
		}
	}
	for _, key := range []string{"entity", "item", "blueprint", "commodity", "faction", "location", "terminal"} {
		if v := asString(st.Slots[key]); v != "" {
			return v
		}
	}
	return ""
}

func relationOtherName(row map[string]any, direction string) string {
	from := anyx.First(asString(row["from_display"]), asString(row["from_name"]))
	to := anyx.First(asString(row["to_display"]), asString(row["to_name"]))
	if direction == "outbound" {
		return anyx.First(to, from)
	}
	return anyx.First(from, to)
}

func relationMetaTag(row map[string]any) string {
	meta := anyx.StringMap(row["meta"])
	if meta == nil {
		return ""
	}
	for _, key := range []string{"region_tag", "system", "region", "site_pool", "location"} {
		if v := asString(meta[key]); v != "" {
			return v
		}
	}
	return ""
}

func relationGroupLabel(relType, direction, anchor string) string {
	a := anchor
	if a == "" {
		a = "实体"
	}
	switch relType {
	case "blueprint_requires":
		if direction == "inbound" {
			return "需要 " + a + " 的蓝图"
		}
		return a + " 需要的材料"
	case "mission_location":
		if direction == "inbound" {
			return "在 " + a + " 可接的任务"
		}
		return a + " 的任务地点"
	case "mission_spawns_ship":
		if direction == "inbound" {
			return "会刷出 " + a + " 的任务"
		}
		return a + " 刷出的敌舰"
	case "mission_reward_item":
		if direction == "inbound" {
			return "奖励 " + a + " 的任务"
		}
		return a + " 的任务奖励"
	case "pool_contains_blueprint":
		if direction == "inbound" {
			return a + " 所属的蓝图池"
		}
		return a + " 池内的蓝图"
	case "mission_reward_blueprint_pool":
		if direction == "inbound" {
			return "奖励 " + a + " 的任务"
		}
		return a + " 关联的任务奖励池"
	default:
		label := relType
		if label == "" {
			label = "关系"
		}
		return label + "（" + direction + "）"
	}
}
