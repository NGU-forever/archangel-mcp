package orchestrate

import (
	"strconv"
	"strings"
	"testing"
)

func TestMissionProjectorCostCooldown(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "Bit Zeros ship heist 手续费和冷却",
		Slots:    map[string]any{"faction": "Bit Zeros"},
		Evidence: []map[string]any{
			{
				"tool": "sc_resolve_name",
				"data": []map[string]any{{"canonical_name": "Bit Zeros", "kind": "faction"}},
			},
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{
						"canonical_name": "BitZeros_BlackBoxRecovery_Nyx_Easy",
						"title":          "Getting To the Bottom of It",
						"contractor":     "Bit Zeros",
						"reward_uec":     39750,
						"cost_uec":       nil,
						"cooldown":       1,
						"systems":        "Nyx",
					},
					{
						"canonical_name":  "UnafilliatedCFP_Pyro_RegionA_E_1AsteroidBase_Criminals_ShipHeist",
						"title":           "轻松拾取",
						"contractor":      "Bit Zeros",
						"cost_uec":        13500,
						"cooldown":        45,
						"lifetime":        1,
						"systems":         "Pyro",
						"reputation_min":  800,
						"reputation_rank": "Jr. Contractor",
					},
					{
						"canonical_name": "UnafilliatedCFP_Pyro_RegionA_M_2steroidBase_Criminals_ShipHeist",
						"title":          "有好货",
						"contractor":     "Bit Zeros",
						"cost_uec":       33000,
						"cooldown":       45,
						"systems":        "Pyro",
					},
				},
			},
		},
		Meta: map[string]any{"as_of": "4.10.3"},
	}

	next := present(st)
	if next != PhaseDone && next != PhaseAwaitUser {
		t.Fatalf("phase=%s", next)
	}
	text := st.Draft + " " + st.Blocks.Headline
	for _, f := range st.Blocks.Facts {
		text += " " + f.Label + " " + f.Value
	}
	if !strings.Contains(text, "13500") {
		t.Fatalf("missing fee 13500 in %q facts=%+v", st.Draft, st.Blocks.Facts)
	}
	if !strings.Contains(text, "45") || !strings.Contains(text, "分钟") {
		t.Fatalf("missing cooldown minutes in %q facts=%+v", st.Draft, st.Blocks.Facts)
	}
	if strings.Contains(st.Draft, "实体: Bit Zeros") && !strings.Contains(st.Draft, "手续费") {
		t.Fatalf("should not fall back to entity-only draft: %q", st.Draft)
	}
	// Prefer ship-heist row over blackbox recovery without fee.
	if strings.Contains(text, "Getting To the Bottom of It") && !strings.Contains(text, "轻松拾取") && !strings.Contains(text, "有好货") {
		t.Fatalf("should rank ship heist above unrelated missions: %q", text)
	}
}

func TestMissionProjectorCostOnly(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "这个任务手续费多少",
		Slots:    map[string]any{"faction": "Bit Zeros"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{
						"title":    "轻松拾取",
						"cost_uec": 13500,
						"cooldown": 45,
						"systems":  "Pyro",
					},
				},
			},
		},
	}
	_ = present(st)
	text := st.Draft
	for _, f := range st.Blocks.Facts {
		text += " " + f.Label + " " + f.Value
	}
	if !strings.Contains(text, "13500") {
		t.Fatalf("expected fee, got %q", text)
	}
	// Asking only fee should still allow cooldown if present is fine; ensure no fabricated fields.
	if strings.Contains(text, "<nil>") {
		t.Fatalf("nil leak: %q", text)
	}
}

func TestMissionProjectorNoCrossMix(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "ship heist 手续费和冷却",
		Slots:    map[string]any{"faction": "Bit Zeros"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{"title": "A", "canonical_name": "ShipHeist_A", "cost_uec": 100, "cooldown": 10, "systems": "Pyro"},
					{"title": "B", "canonical_name": "ShipHeist_B", "cost_uec": 200, "cooldown": 20, "systems": "Pyro"},
				},
			},
		},
	}
	proj := missionProjector{}.Project(st)
	if !strings.Contains(proj.Draft, "100") {
		t.Fatalf("draft=%q", proj.Draft)
	}
	// First line should pair 100 with 10, not 100 with 20.
	first := strings.Split(proj.Draft, "\n")[0]
	if strings.Contains(first, "100") && strings.Contains(first, "20 分钟") {
		t.Fatalf("cross-mixed fields in first mission line: %q", first)
	}
}

func TestMissionProjectorFeeWithoutHeistKeyword(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "Bit Zeros 任务手续费多少",
		Slots:    map[string]any{"faction": "Bit Zeros"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{
						"title":          "Bad at Goodbyes",
						"canonical_name": "BitZeros_BlackBoxRecovery_Nyx_Super",
						"contractor":     "Bit Zeros",
						"reward_uec":     101000,
						"cost_uec":       nil,
						"cooldown":       1,
						"systems":        "Nyx",
					},
					{
						"title":          "轻松拾取",
						"canonical_name": "UnafilliatedCFP_Pyro_RegionA_E_1AsteroidBase_Criminals_ShipHeist",
						"contractor":     "Bit Zeros",
						"cost_uec":       13500,
						"cooldown":       45,
						"systems":        "Pyro",
					},
				},
			},
		},
	}
	_ = present(st)
	text := st.Draft + " " + st.Blocks.Headline
	for _, f := range st.Blocks.Facts {
		text += " " + f.Label + " " + f.Value
	}
	if !strings.Contains(text, "13500") {
		t.Fatalf("fee question without heist keyword must prefer cost rows, got %q facts=%+v", st.Draft, st.Blocks.Facts)
	}
	if strings.Contains(st.Draft, "Bad at Goodbyes") && !strings.Contains(st.Draft, "13500") {
		t.Fatalf("must not lead with no-fee title-only answer: %q", st.Draft)
	}
}

func TestMissionProjectorMissingFeeWarning(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "某势力任务手续费多少",
		Slots:    map[string]any{"faction": "Example"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{"title": "Only Reward", "reward_uec": 1000, "cooldown": 1, "systems": "Stanton"},
				},
			},
		},
	}
	proj := missionProjector{}.Project(st)
	joined := strings.Join(proj.Warnings, ";") + " " + strings.Join(proj.Missing, ";")
	if !strings.Contains(joined, "手续费") {
		t.Fatalf("expected missing fee warning, got warnings=%v missing=%v draft=%q", proj.Warnings, proj.Missing, proj.Draft)
	}
}

func TestMissionProjectorRequiresFaction(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "Zorblax 任务手续费多少",
		Slots:    map[string]any{},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{"title": "Adagio fee", "contractor": "Adagio Holdings", "cost_uec": 150, "cooldown": 1},
				},
			},
		},
	}
	proj := missionProjector{}.Project(st)
	if !strings.Contains(strings.Join(proj.Missing, ","), "faction") {
		t.Fatalf("expected faction missing, got %+v", proj)
	}
	if strings.Contains(proj.Draft, "150") {
		t.Fatalf("must not answer with unfiltered fees: %q", proj.Draft)
	}
}

func TestMissionProjectorFeeAndRewardTogether(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "Bit Zeros 任务手续费和报酬",
		Slots:    map[string]any{"faction": "Bit Zeros"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{"title": "轻松拾取", "cost_uec": 13500, "cooldown": 45, "reward_uec": nil, "systems": "Pyro"},
					{"title": "有好货", "cost_uec": 33000, "cooldown": 45, "reward_uec": nil, "systems": "Pyro"},
					{"title": "异种威胁", "cost_uec": 43000, "cooldown": 45, "reward_uec": nil, "systems": "Pyro"},
					{"title": "Bad at Goodbyes", "cost_uec": nil, "reward_uec": 101000, "systems": "Nyx"},
					{"title": "Data Transfer", "cost_uec": nil, "reward_uec": 33750, "systems": "Nyx"},
				},
			},
		},
	}
	proj := missionProjector{}.Project(st)
	if !strings.Contains(proj.Headline, "13500") || !strings.Contains(proj.Headline, "43000") {
		t.Fatalf("fee range missing in headline: %q", proj.Headline)
	}
	if !strings.Contains(proj.Headline, "33750") || !strings.Contains(proj.Headline, "101000") {
		t.Fatalf("reward range missing in headline: %q", proj.Headline)
	}
	joinedWarn := strings.Join(proj.Warnings, ";")
	if strings.Contains(joinedWarn, "奖励") {
		t.Fatalf("must not claim reward missing when pool has rewards: %v draft=%q", proj.Warnings, proj.Draft)
	}
	if !strings.Contains(proj.Draft, "手续费") || !strings.Contains(proj.Draft, "奖励") {
		t.Fatalf("draft should mention both ranges: %q", proj.Draft)
	}
}

func TestMissionProjectorRepHeadlineNotFee(t *testing.T) {
	st := &State{
		Primary:  "mission_rep",
		Question: "Bit Zeros 声望怎么刷",
		Slots:    map[string]any{"faction": "Bit Zeros"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{"title": "Heist", "cost_uec": 13500, "cooldown": 45, "reputation_rank": "Jr. Contractor", "reputation_min": 800},
					{"title": "BlackBox", "reward_uec": 101000, "cooldown": 1, "reputation_rank": "Head Contractor", "reputation_min": 38000},
				},
			},
		},
	}
	proj := missionProjector{}.Project(st)
	if strings.Contains(proj.Headline, "手续费") {
		t.Fatalf("rep question must not use fee headline: %q", proj.Headline)
	}
	if !strings.Contains(proj.Headline, "声望") && !strings.Contains(proj.Draft, "声望") {
		t.Fatalf("expected rep framing, headline=%q draft=%q", proj.Headline, proj.Draft)
	}
}

func TestMissionProjectorRewardHeadline(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "舒宾任务报酬多少",
		Slots:    map[string]any{"faction": "Shubin Interstellar"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{"title": "Low", "reward_uec": 203250, "systems": "Stanton"},
					{"title": "High", "reward_uec": 3071250, "systems": "Stanton"},
					{"title": "FeeOnly", "cost_uec": 150, "systems": "Stanton"},
				},
			},
		},
	}
	proj := missionProjector{}.Project(st)
	if !strings.Contains(proj.Headline, "203250") || !strings.Contains(proj.Headline, "3071250") {
		t.Fatalf("reward headline range missing: %q", proj.Headline)
	}
	if strings.Contains(proj.Headline, "手续费") {
		t.Fatalf("reward question should not use fee headline: %q", proj.Headline)
	}
}

func TestMissionProjectorFeeHeadlineUsesFullPool(t *testing.T) {
	rows := []map[string]any{}
	for _, fee := range []int{150, 250, 1000, 5000, 20000} {
		rows = append(rows, map[string]any{
			"title":    "Fee " + strconv.Itoa(fee),
			"cost_uec": fee,
			"cooldown": 1,
			"systems":  "Stanton",
		})
	}
	st := &State{
		Primary:  "mission_money",
		Question: "Example 任务手续费",
		Slots:    map[string]any{"faction": "Example"},
		Evidence: []map[string]any{{"tool": "sc_list_missions", "data": rows}},
	}
	proj := missionProjector{}.Project(st)
	if !strings.Contains(proj.Headline, "150") || !strings.Contains(proj.Headline, "20000") {
		t.Fatalf("headline must use full fee pool range, got %q", proj.Headline)
	}
}

func TestMissionProjectorAdagioFeePreference(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "Adagio Holdings 任务手续费",
		Slots:    map[string]any{"faction": "Adagio Holdings"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{
						"title":          "Adagio Holdings in Need of Salvagers",
						"canonical_name": "Adagio_Salvage_Intro",
						"contractor":     "Adagio Holdings",
						"reward_uec":     5000,
						"cost_uec":       nil,
						"cooldown":       1,
					},
					{
						"title":          "Paid Entry",
						"canonical_name": "Adaigo_Paid_Hard",
						"contractor":     "Adagio Holdings",
						"cost_uec":       15000,
						"cooldown":       30,
					},
				},
			},
		},
	}
	proj := missionProjector{}.Project(st)
	if !strings.Contains(proj.Draft, "15000") {
		t.Fatalf("should prefer fee row even when title lacks faction words, draft=%q", proj.Draft)
	}
}

func TestMissionProjectorFeeHeadlineAndPlaceholders(t *testing.T) {
	st := &State{
		Primary:  "mission_money",
		Question: "Bit Zeros 任务手续费",
		Slots:    map[string]any{"faction": "Bit Zeros"},
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{"title": "轻松拾取", "cost_uec": 13500, "cooldown": 45, "systems": "Pyro"},
					{"title": "有好货", "cost_uec": 33000, "cooldown": 45, "systems": "Pyro"},
					{"title": "Claim #[CLAIM]: [SHIP] Salvage Rights", "cost_uec": 20000, "cooldown": 30, "systems": "Stanton"},
				},
			},
		},
	}
	proj := missionProjector{}.Project(st)
	if !strings.Contains(proj.Headline, "13500") || !strings.Contains(proj.Headline, "33000") {
		t.Fatalf("headline should show fee range, got %q", proj.Headline)
	}
	if strings.HasPrefix(proj.Draft, "有好货") {
		t.Fatalf("should lead with lowest fee row, draft=%q", proj.Draft)
	}
	if strings.Contains(proj.Draft, "[CLAIM]") || strings.Contains(proj.Draft, "[SHIP]") {
		t.Fatalf("placeholders should be cleaned, draft=%q", proj.Draft)
	}
	if strings.Contains(proj.Draft, " : ") {
		t.Fatalf("stray colon spacing left in draft=%q", proj.Draft)
	}
	if !strings.Contains(proj.Draft, "Salvage Rights") {
		t.Fatalf("cleaned title should remain, draft=%q", proj.Draft)
	}
}

func TestFilterProjectorFacts(t *testing.T) {
	st := &State{
		Primary:  "ship_stats",
		Question: "货舱 100 SCU 以上能买到的船",
		Slots:    map[string]any{"min_cargo_scu": 100.0},
		Evidence: []map[string]any{
			{
				"tool": "sc_filter_entities",
				"data": []map[string]any{
					{
						"id": 1, "kind": "ship", "canonical_name": "Carrack", "display_zh": "卡拉克",
						"manufacturer": "Anvil Aerospace", "cargo_scu": 456.0,
						"min_buy_price": 25000000.0, "min_buy_terminal": "Area 18 TDD",
					},
					{
						"id": 2, "kind": "ship", "canonical_name": "Gladius",
						"manufacturer": "Aegis Dynamics", "cargo_scu": 0.0,
					},
				},
				"meta": map[string]any{"count": 2},
			},
		},
	}
	_ = present(st)
	text := st.Draft + " " + st.Blocks.Headline
	for _, f := range st.Blocks.Facts {
		text += " " + f.Label + " " + f.Value
	}
	for _, want := range []string{"Carrack", "卡拉克", "456 SCU", "25000000 aUEC", "Area 18 TDD", "筛选结果"} {
		if !strings.Contains(text, want) {
			t.Fatalf("filter projection missing %q: draft=%q facts=%+v", want, st.Draft, st.Blocks.Facts)
		}
	}
	if len(st.Blocks.Facts) != 2 {
		t.Fatalf("want 2 filter facts, got %d: %+v", len(st.Blocks.Facts), st.Blocks.Facts)
	}
}

func TestLocationsProjectorFacts(t *testing.T) {
	st := &State{
		Primary:  "other",
		Question: "Stanton 有哪些空间站",
		Evidence: []map[string]any{
			{
				"tool": "sc_locations",
				"data": []map[string]any{
					{
						"id": 7, "entity_kind": "location", "canonical_name": "Checkmate",
						"display_zh": "棋局站", "location_type": "Station", "system": "Pyro",
						"has_trade_prices": true, "mission_count": 12.0,
					},
				},
				"meta": map[string]any{"count": 1},
			},
		},
	}
	_ = present(st)
	text := st.Draft
	for _, f := range st.Blocks.Facts {
		text += " " + f.Label + " " + f.Value
	}
	for _, want := range []string{"Checkmate", "棋局站", "Station", "Pyro", "有交易报价", "任务 12"} {
		if !strings.Contains(text, want) {
			t.Fatalf("location projection missing %q: draft=%q facts=%+v", want, st.Draft, st.Blocks.Facts)
		}
	}
}

func TestRelationProjectorMaterialInbound(t *testing.T) {
	st := &State{
		Primary:  "blueprint",
		Question: "Gold 可以用来制造哪些蓝图",
		Evidence: []map[string]any{
			{
				"tool": "sc_query_relations",
				"data": []map[string]any{
					{"rel_type": "blueprint_requires", "direction": "inbound", "from_name": "Test BP", "to_name": "Gold", "qty": 1.5},
					{"rel_type": "blueprint_requires", "direction": "inbound", "from_name": "Salvage Rig Blueprint", "to_name": "Gold", "qty": 2.0},
				},
				"meta": map[string]any{"count": 2},
			},
		},
	}
	proj := projectRelations(st)
	if len(proj.Facts) != 1 {
		t.Fatalf("expected one grouped relation fact, got %+v", proj.Facts)
	}
	fact := proj.Facts[0]
	if !strings.Contains(fact.Label, "需要 Gold 的蓝图") {
		t.Fatalf("label=%q", fact.Label)
	}
	for _, want := range []string{"Test BP", "需 1.5", "Salvage Rig Blueprint"} {
		if !strings.Contains(fact.Value, want) {
			t.Fatalf("relation fact missing %q: %+v", want, fact)
		}
	}
	if !strings.Contains(proj.Draft, "2 条") {
		t.Fatalf("draft should keep relation count: %q", proj.Draft)
	}
}

func TestRelationProjectorMissionLocationInbound(t *testing.T) {
	st := &State{
		Primary:  "mission_rep",
		Question: "Checkmate 周围有什么任务",
		Evidence: []map[string]any{
			{
				"tool": "sc_query_relations",
				"data": []map[string]any{
					{
						"rel_type": "mission_location", "direction": "inbound",
						"from_name": "Bit Zeros Ship Heist", "to_name": "Checkmate",
						"meta": map[string]any{"region_tag": "Pyro"},
					},
				},
			},
		},
	}
	proj := projectRelations(st)
	if len(proj.Facts) != 1 {
		t.Fatalf("facts=%+v", proj.Facts)
	}
	fact := proj.Facts[0]
	if !strings.Contains(fact.Label, "在 Checkmate 可接的任务") {
		t.Fatalf("label=%q", fact.Label)
	}
	if !strings.Contains(fact.Value, "Bit Zeros Ship Heist") || !strings.Contains(fact.Value, "Pyro") {
		t.Fatalf("value=%q", fact.Value)
	}
}

func TestBlueprintProjectorChain(t *testing.T) {
	st := &State{
		Primary:  "blueprint",
		Question: "Test BP 蓝图怎么刷，做一把多少钱",
		Evidence: []map[string]any{
			{
				"tool": "sc_blueprint_chain",
				"data": map[string]any{
					"blueprint": map[string]any{
						"name": "Test BP", "display_zh": "测试蓝图",
						"output_name": "Test Item", "craft_time_seconds": 90.0,
						"pool_name": "Test Pool",
					},
					"obtain": map[string]any{
						"pool_name": "Test Pool",
						"missions": []map[string]any{
							{"canonical_name": "Test Mission", "contractor": "Bit Zeros", "reward_uec": 120000.0},
						},
					},
					"materials": []map[string]any{
						{"name": "Agricium", "qty": 1.5, "unit": "SCU", "best_buy_price": 7000.0, "best_buy_terminal": "Area 18 TDD"},
						{"name": "Bexalite", "qty": 2.0, "unit": "SCU", "missing_price": true},
						{"name": "Titanium", "qty": 4.0, "unit": "unit", "best_buy_price": 3500.0, "best_buy_terminal": "Checkmate", "price_stale": true},
					},
				},
				"meta": map[string]any{},
			},
		},
	}
	_ = present(st)
	byLabel := map[string]string{}
	for _, f := range st.Blocks.Facts {
		byLabel[f.Label] = f.Value
	}
	if !strings.Contains(byLabel["制造时间"], "1.5 分钟") {
		t.Fatalf("craft time not formatted: %+v", byLabel)
	}
	if byLabel["获取池"] != "Test Pool" {
		t.Fatalf("pool_name not projected: %+v", byLabel)
	}
	if !strings.Contains(byLabel["掉落任务"], "Test Mission") {
		t.Fatalf("obtain.missions not projected: %+v", byLabel)
	}
	if got := byLabel["材料 Agricium"]; !strings.Contains(got, "7000 aUEC") || !strings.Contains(got, "Area 18 TDD") {
		t.Fatalf("material price not projected: %q", got)
	}
	if got := byLabel["材料 Bexalite"]; !strings.Contains(got, "missing_price") || strings.Contains(got, "aUEC") {
		t.Fatalf("missing price must be explicit and must not fabricate a number: %q", got)
	}
	if got := byLabel["材料 Titanium"]; !strings.Contains(got, "3500 aUEC") || !strings.Contains(got, "快照可能过时") {
		t.Fatalf("stale price must be marked: %q", got)
	}
	warnings := strings.Join(st.Blocks.Warnings, ";")
	if !strings.Contains(warnings, "Bexalite") || !strings.Contains(warnings, "missing_price") {
		t.Fatalf("missing_price warning not propagated: %v", st.Blocks.Warnings)
	}
	if !strings.Contains(warnings, "Titanium") || !strings.Contains(warnings, "stale") {
		t.Fatalf("price_stale warning not propagated: %v", st.Blocks.Warnings)
	}
	if !strings.Contains(strings.Join(st.Blocks.Missing, ","), "Bexalite") {
		t.Fatalf("missing material not recorded: %+v", st.Blocks.Missing)
	}
}

func TestProjectorIgnoresNewToolsWhenAbsent(t *testing.T) {
	st := &State{
		Primary: "other",
		Evidence: []map[string]any{
			{"tool": "sc_entity_facts", "data": map[string]any{"facts": []any{}}},
		},
	}
	if _, has := projectFor(st); has {
		t.Fatal("legacy evidence must keep using evidenceFacts, not a data-tool projector")
	}
}

func TestEvidenceFactsIncludesTerminalPrices(t *testing.T) {
	st := &State{
		Primary: "trade",
		Evidence: []map[string]any{
			{
				"tool": "sc_terminal_prices",
				"data": []map[string]any{
					{"commodity": "Gold", "terminal": "Area 18 TDD", "side": "buy", "price": 7000.0},
					{"commodity": "Quantanium", "terminal": "Area 18 TDD", "side": "buy", "price": 6500.0},
				},
			},
		},
	}
	_ = present(st)
	text := ""
	for _, f := range st.Blocks.Facts {
		text += f.Label + " " + f.Value + "\n"
	}
	for _, want := range []string{"Area 18 TDD", "7000", "6500"} {
		if !strings.Contains(text, want) {
			t.Fatalf("terminal prices fact missing %q: %q", want, text)
		}
	}
	if len(st.Blocks.Facts) != 2 {
		t.Fatalf("want two terminal price quotes, got %+v", st.Blocks.Facts)
	}
}

func TestEvidenceFactsMissionFallback(t *testing.T) {
	st := &State{
		Primary: "earn_meta",
		Evidence: []map[string]any{
			{
				"tool": "sc_list_missions",
				"data": []map[string]any{
					{"title": "Ship Heist", "contractor": "Bit Zeros", "cost_uec": 13500.0, "cooldown": 45.0, "systems": "Pyro"},
				},
			},
		},
	}
	_ = present(st)
	text := ""
	for _, f := range st.Blocks.Facts {
		text += f.Label + " " + f.Value + "\n"
	}
	for _, want := range []string{"Ship Heist", "手续费 13500 aUEC", "冷却 45 分钟"} {
		if !strings.Contains(text, want) {
			t.Fatalf("mission fallback missing %q: %q", want, text)
		}
	}
}

// TestCapFactBlocksKeepsBlueprintMissionTail locks the v0.2 fix for the old
// facts[:8] truncation: the recipe head and late obtainable-task rows survive.
func TestCapFactBlocksKeepsBlueprintMissionTail(t *testing.T) {
	facts := []FactBlock{
		{Label: "蓝图", Value: "Salvage Rig Blueprint"},
		{Label: "制造时间", Value: "2 分钟"},
		{Label: "制造材料", Value: "共 20 项；参考成本 1,234,567 aUEC"},
	}
	for i := 0; i < 20; i++ {
		facts = append(facts, FactBlock{Label: "材料 M", Value: "1 SCU"})
	}
	facts = append(facts, FactBlock{Label: "掉落任务", Value: "Ship Heist（Bit Zeros）"})
	capped, truncated := capFactBlocks(facts, "blueprint")
	if !truncated {
		t.Fatal("expected truncation flag for >16 facts")
	}
	if len(capped) != factsBudget {
		t.Fatalf("capped=%d want %d", len(capped), factsBudget)
	}
	if capped[0].Label != "蓝图" || capped[1].Label != "制造时间" {
		t.Fatalf("blueprint head lost: %+v", capped[:2])
	}
	found := false
	for _, fact := range capped {
		if fact.Label == "掉落任务" && strings.Contains(fact.Value, "Ship Heist") {
			found = true
		}
	}
	if !found {
		t.Fatalf("late obtainable-mission fact dropped: %+v", capped)
	}
}
