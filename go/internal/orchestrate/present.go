package orchestrate

import (
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

func present(st *State) Phase {
	buildBlocks(st)
	buildDraft(st)
	st.Browser = browserGateFor(st.Primary, st.Path, searchTermFromState(st), st.Answer)
	st.FollowUps = followUps(st)

	if st.AskError != nil && st.Status == StatusFailed {
		return PhaseFailed
	}
	if st.Browser.Needed && st.Browser.WaitConfirm {
		st.Status = StatusAwaitingUser
		return PhaseAwaitUser
	}
	if st.Status == "" {
		st.Status = StatusCompleted
	}
	return PhaseDone
}

func buildBlocks(st *State) {
	blocks := answerBlocksWithTips(st)
	facts, hasProj := projectedFacts(st, &blocks)
	if !hasProj {
		facts = append(facts, evidenceFacts(st)...)
	}
	total := len(facts)
	facts, truncated := capFactBlocks(facts, st.Primary)
	if truncated {
		st.Meta["facts_truncated"] = true
		st.Meta["facts_total"] = total
	}
	blocks.Facts = facts
	setBlockHeadline(st, &blocks, facts)
	applyBlockOutcome(st, &blocks, facts)
	st.Blocks = blocks
	st.Missing = blocks.Missing
	st.Warnings = blocks.Warnings
}

// factsBudget replaces the old one-size-fits-all facts[:8]. The hard ceiling is
// still small enough for the brief payload, while blueprint answers keep the
// recipe/cost summary and at least five obtainable missions before tail rows.
const factsBudget = 16

func capFactBlocks(facts []FactBlock, primary string) ([]FactBlock, bool) {
	if len(facts) <= factsBudget {
		return facts, false
	}
	if primary != "blueprint" && primary != "crafting" {
		return facts[:factsBudget], true
	}
	out := make([]FactBlock, 0, factsBudget)
	used := make([]bool, len(facts))
	add := func(i int) bool {
		if used[i] || len(out) >= factsBudget {
			return false
		}
		used[i] = true
		out = append(out, facts[i])
		return true
	}
	// 1) Head facts: blueprint/time/pool/recipe cost summary.
	for i := 0; i < len(facts) && len(out) < 6; i++ {
		if isBlueprintHeadFact(facts[i]) {
			add(i)
		}
	}
	// 2) All obtainable-mission facts (up to the 5-row contract).
	missionAdded := 0
	for i := 0; i < len(facts) && missionAdded < 5; i++ {
		if isMissionFact(facts[i]) && add(i) {
			missionAdded++
		}
	}
	// 3) Fill the remaining budget in original order.
	for i := 0; i < len(facts) && len(out) < factsBudget; i++ {
		add(i)
	}
	return out, true
}

func isBlueprintHeadFact(f FactBlock) bool {
	label := f.Label
	return label == "蓝图" || label == "制造时间" || label == "获取池" ||
		label == "制造材料" || label == "材料成本" || strings.HasPrefix(label, "材料")
}

func isMissionFact(f FactBlock) bool {
	return f.Label == "掉落任务" || f.Label == "任务" || strings.HasPrefix(f.Label, "获取任务")
}

// newAnswerBlocks seeds the generic block envelope (version, warnings, sources).
func newAnswerBlocks(st *State) AnswerBlocks {
	blocks := AnswerBlocks{
		Version:  asString(st.Meta["as_of"]),
		Warnings: append([]string{}, st.Warnings...),
		Missing:  append([]string{}, st.Missing...),
	}
	if blocks.Version == "" && st.Answer != nil {
		blocks.Version = asString(st.Answer["live_game_version"])
	}
	if anyx.Bool(st.Meta["stale"]) {
		src := joinAny(st.Meta["stale_sources"])
		msg := "本地快照可能过时（stale）"
		if src != "" {
			msg += "，来源: " + src
		}
		if strings.Contains(strings.ToLower(src), "uex") {
			msg += "；价格可能落后 Live，仅作非当前 Live 报价参考"
		}
		msg += "；勿把旧 game_version 当成当前 Live。"
		blocks.Warnings = anyx.AppendUnique(blocks.Warnings, msg)
	}
	if srcs := joinAny(st.Meta["sources"]); srcs != "" {
		for _, s := range strings.Split(srcs, ", ") {
			if s != "" {
				blocks.Sources = anyx.AppendUnique(blocks.Sources, s)
			}
		}
	}
	return blocks
}

// projectedFacts uses a primary projector when one applies, otherwise the
// answer evidence fallback. It also records the projector draft on the state.
func projectedFacts(st *State, blocks *AnswerBlocks) ([]FactBlock, bool) {
	proj, hasProj := projectFor(st)
	facts := []FactBlock{}
	if hasProj {
		facts = append(facts, proj.Facts...)
		for _, m := range proj.Missing {
			blocks.Missing = anyx.AppendUnique(blocks.Missing, m)
		}
		for _, w := range proj.Warnings {
			blocks.Warnings = anyx.AppendUnique(blocks.Warnings, w)
		}
		if proj.Headline != "" {
			blocks.Headline = proj.Headline
		}
		st.projDraft = proj.Draft
		return facts, true
	}
	if st.Answer == nil {
		return facts, false
	}
	ev, ok := st.Answer["evidence"].(map[string]any)
	if !ok {
		return facts, false
	}
	for _, f := range anyx.Maps(ev["facts"]) {
		label := asString(f["key"])
		val := factValue(f)
		if label != "" && val != "" {
			facts = append(facts, FactBlock{Label: label, Value: val})
		}
	}
	for _, m := range asStringSlice(ev["missing"]) {
		blocks.Missing = anyx.AppendUnique(blocks.Missing, m)
	}
	return facts, false
}

// evidenceFacts projects facts from raw worker evidence when no projector applies.
func evidenceFacts(st *State) []FactBlock {
	facts := []FactBlock{}
	for _, ev := range st.Evidence {
		tool := asString(ev["tool"])
		switch tool {
		case "sc_resolve_name":
			rows := anyx.Maps(ev["data"])
			if len(rows) > 0 {
				name := asString(rows[0]["canonical_name"])
				kind := asString(rows[0]["kind"])
				if name != "" {
					// Dictionary-only hits must still show the bilingual pair;
					// the loc_dictionary fallback carries display_zh but no
					// canonical entity row.
					if kind == "dictionary_term" {
						if zh := asString(rows[0]["display_zh"]); zh != "" && zh != name {
							name = name + "（" + zh + "）"
						}
					}
					facts = append(facts, FactBlock{Label: "实体", Value: name})
				}
				if kind != "" {
					facts = append(facts, FactBlock{Label: "类型", Value: kind})
				}
				if kind == "dictionary_term" {
					if hint := asString(rows[0]["kind_hint"]); hint != "" {
						facts = append(facts, FactBlock{Label: "词典类型", Value: hint})
					}
					facts = append(facts, FactBlock{Label: "说明", Value: "仅命中本地化词典，静态属性未入库"})
				}
			}
		case "sc_entity_facts":
			if data, ok := ev["data"].(map[string]any); ok {
				facts = append(facts, factRows(data["facts"])...)
			}
		case "sc_best_prices", "sc_terminal_prices":
			facts = append(facts, priceFacts(ev["data"])...)
		case "sc_filter_entities":
			facts = append(facts, filterFallbackFacts(ev["data"])...)
		case "sc_locations":
			facts = append(facts, locationFallbackFacts(ev["data"])...)
		case "sc_query_relations":
			facts = append(facts, relationFallbackFacts(ev["data"])...)
		case "sc_blueprint_chain":
			facts = append(facts, blueprintFallbackFacts(ev["data"])...)
		case "sc_list_missions":
			facts = append(facts, missionFallbackFacts(ev["data"])...)
		}
	}
	return facts
}

// The *FallbackFacts helpers are safety nets for when no dedicated projector
// matched (for example sc_list_missions under a non-mission primary). They only
// echo fields that are present in the raw evidence.
func filterFallbackFacts(raw any) []FactBlock {
	facts := []FactBlock{}
	for i, row := range anyx.Maps(raw) {
		if i >= 5 {
			break
		}
		name := entityDisplayName(row)
		if name == "" {
			continue
		}
		facts = append(facts, FactBlock{Label: name, Value: filterRowDescription(row)})
	}
	return facts
}

func locationFallbackFacts(raw any) []FactBlock {
	facts := []FactBlock{}
	for i, row := range anyx.Maps(raw) {
		if i >= 5 {
			break
		}
		name := entityDisplayName(row)
		if name == "" {
			continue
		}
		facts = append(facts, FactBlock{Label: name, Value: locationRowDescription(row)})
	}
	return facts
}

func relationFallbackFacts(raw any) []FactBlock {
	facts := []FactBlock{}
	rows := anyx.Maps(raw)
	anchor := relationAnchor(rows, &State{})
	for i, row := range rows {
		if i >= 5 {
			break
		}
		name := relationOtherName(row, asString(row["direction"]))
		if name == "" {
			continue
		}
		label := relationGroupLabel(asString(row["rel_type"]), asString(row["direction"]), anchor)
		facts = append(facts, FactBlock{Label: label, Value: name})
	}
	return facts
}

func blueprintFallbackFacts(raw any) []FactBlock {
	data := anyx.StringMap(raw)
	if len(data) == 0 {
		return nil
	}
	bp := anyx.StringMap(data["blueprint"])
	obtain := anyx.StringMap(data["obtain"])
	facts := []FactBlock{}
	if name := anyx.FirstField(bp, "name", "output_name"); name != "" {
		facts = append(facts, FactBlock{Label: "蓝图", Value: name})
	}
	if v := craftTimeText(bp); v != "" {
		facts = append(facts, FactBlock{Label: "制造时间", Value: v})
	}
	pool := anyx.FirstField(bp, "pool_name")
	if pool == "" {
		pool = anyx.FirstField(obtain, "pool_name")
	}
	if pool != "" {
		facts = append(facts, FactBlock{Label: "获取池", Value: pool})
	}
	if missions := anyx.Maps(obtain["missions"]); len(missions) > 0 {
		facts = append(facts, FactBlock{Label: "掉落任务", Value: missionListText(missions)})
	}
	materials := anyx.Maps(data["materials"])
	for i, m := range materials {
		if i >= 3 {
			break
		}
		name := anyx.FirstField(m, "name", "canonical_name")
		if name == "" {
			continue
		}
		value, _, _ := materialValue(m)
		facts = append(facts, FactBlock{Label: "材料 " + name, Value: value})
	}
	return facts
}

func missionFallbackFacts(raw any) []FactBlock {
	facts := []FactBlock{}
	for i, row := range query.FoldMissionFamilies(anyx.Maps(raw)) {
		if i >= 5 {
			break
		}
		name := query.MissionDisplayTitle(row)
		if name == "" {
			continue
		}
		parts := []string{}
		if v := anyx.FirstField(row, "contractor"); v != "" {
			parts = append(parts, "势力 "+v)
		}
		if v := formatNum(row["cost_uec"]); v != "" {
			parts = append(parts, "手续费 "+v+" aUEC")
		}
		if v := formatNum(row["reward_uec"]); v != "" {
			parts = append(parts, "报酬 "+v+" aUEC")
		}
		if v := formatNum(row["cooldown"]); v != "" {
			parts = append(parts, "冷却 "+v+" 分钟")
		}
		if v := anyx.FirstField(row, "systems"); v != "" {
			parts = append(parts, "星系 "+v)
		}
		facts = append(facts, FactBlock{Label: "任务", Value: name + "：" + joinNonEmpty(parts, " · ")})
	}
	return facts
}

func factRows(raw any) []FactBlock {
	facts := []FactBlock{}
	for _, f := range anyx.Maps(raw) {
		label := asString(f["key"])
		val := factValue(f)
		if label != "" && val != "" {
			facts = append(facts, FactBlock{Label: label, Value: val})
		}
	}
	return facts
}

func priceFacts(raw any) []FactBlock {
	facts := []FactBlock{}
	rows := anyx.Maps(raw)
	for i, row := range rows {
		if i >= 3 {
			break
		}
		term := asString(row["terminal_name"])
		if term == "" {
			term = asString(row["terminal"])
		}
		price := fmt.Sprintf("%v", row["price"])
		if price == "<nil>" {
			price = fmt.Sprintf("%v", row["price_buy"])
			if price == "<nil>" {
				price = fmt.Sprintf("%v", row["price_sell"])
			}
		}
		if term != "" && price != "<nil>" {
			facts = append(facts, FactBlock{Label: "报价", Value: term + " " + price})
		}
	}
	return facts
}

// setBlockHeadline falls back from facts, to primary, to a generic title.
func setBlockHeadline(st *State, blocks *AnswerBlocks, facts []FactBlock) {
	if blocks.Headline != "" {
		return
	}
	if len(facts) > 0 {
		blocks.Headline = facts[0].Label + ": " + facts[0].Value
	} else if st.Primary != "" {
		blocks.Headline = "意图 " + st.Primary
	} else {
		blocks.Headline = "本地查询结果"
	}
}

// applyBlockOutcome appends no-match/failure warnings and updates the status.
func applyBlockOutcome(st *State, blocks *AnswerBlocks, facts []FactBlock) {
	emptyEvidence := anyx.Bool(st.Worker["evidence_empty"])
	if emptyEvidence && len(facts) == 0 {
		blocks.Missing = anyx.AppendUnique(blocks.Missing, "no_match")
		blocks.Warnings = anyx.AppendUnique(blocks.Warnings, "本地未命中可用证据，勿编造库外数字。")
		if st.Status == "" || st.Status == StatusCompleted {
			st.Status = StatusPartial
		}
	}
	if len(anyx.Maps(st.Worker["failed_calls"])) > 0 && len(facts) > 0 {
		st.Status = StatusPartial
		blocks.Warnings = anyx.AppendUnique(blocks.Warnings, "部分工具调用失败，结论仅基于可用证据。")
	}
	for _, m := range blocks.Missing {
		if m != "" && m != "use_sc_route" {
			blocks.Warnings = anyx.AppendUnique(blocks.Warnings, "本地未收录: "+m)
		}
	}
}
