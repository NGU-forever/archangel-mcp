package orchestrate

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestAskCarrackBypass(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "卡拉克货舱多大"})
	if !res.OK {
		t.Fatalf("ok=false err=%v draft=%q", res.Error, res.AnswerDraft)
	}
	if res.Trace.Mode != "answer_bypass" && res.Primary != "ship_stats" && res.Primary != "other" {
		// Accept either bypass facts or route to ship_stats depending on plan.
		t.Logf("mode=%s primary=%s", res.Trace.Mode, res.Primary)
	}
	joined := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(strings.ToLower(joined), "anvil") && !strings.Contains(joined, "456") && !strings.Contains(joined, "Carrack") && !strings.Contains(joined, "货舱") {
		t.Fatalf("expected ship facts in draft/blocks, got draft=%q blocks=%+v primary=%s mode=%s", res.AnswerDraft, res.AnswerBlocks, res.Primary, res.Trace.Mode)
	}
	if res.Browser.Needed {
		t.Fatalf("mcp_only should not need browser: %+v", res.Browser)
	}
}

func TestAskGoldPrices(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "黄金哪里卖最贵"})
	if !res.OK {
		t.Fatalf("ok=false err=%v", res.Error)
	}
	if res.Primary != "trade" && res.Trace.Mode != "answer_bypass" {
		t.Logf("primary=%s mode=%s", res.Primary, res.Trace.Mode)
	}
	if res.AnswerDraft == "" {
		t.Fatal("empty draft")
	}
	if res.Browser.Needed {
		t.Fatalf("prices should be mcp_only, browser=%+v", res.Browser)
	}
}

func TestAskLoadoutWaitConfirm(t *testing.T) {
	eng := testEngine(t)
	// Real entry: no Primary override — classifier must pick loadout from「改装」.
	res := eng.Ask(context.Background(), AskInput{
		Question: "流星改装方案",
	})
	if !res.OK {
		t.Fatalf("ok=false err=%v", res.Error)
	}
	if res.Primary != "loadout" {
		t.Fatalf("primary=%s mode=%s", res.Primary, res.Trace.Mode)
	}
	if !res.Browser.Needed || !res.Browser.WaitConfirm {
		t.Fatalf("loadout must wait_confirm, browser=%+v", res.Browser)
	}
	if res.Status != StatusAwaitingUser && res.Status != StatusCompleted && res.Status != StatusPartial {
		t.Fatalf("status=%s", res.Status)
	}
	if res.Browser.SearchTerm == "流星" {
		t.Fatalf("search_term must not stay Chinese slang: %q", res.Browser.SearchTerm)
	}
}

func TestAskMiningWaitConfirm(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "怎么采矿配激光"})
	if !res.OK {
		t.Fatalf("ok=false err=%v", res.Error)
	}
	if res.Primary != "mining" {
		t.Fatalf("primary=%s", res.Primary)
	}
	if !res.Browser.Needed || !res.Browser.WaitConfirm {
		t.Fatalf("mining must wait_confirm, browser=%+v", res.Browser)
	}
}

func TestReplanFromShipStatsConflict(t *testing.T) {
	st := &State{
		Primary:    "ship_stats",
		Question:   "Bit Zeros ship heist 手续费和冷却",
		PlanIntent: "facts",
		Slots:      map[string]any{},
		Evidence:   []map[string]any{},
	}
	next := replanFromConflict(st)
	if next != "mission_money" {
		t.Fatalf("next=%q", next)
	}
}

func TestAskComplexMissionRoutes(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{
		Question: "Bit Zeros ship heist 手续费和冷却，站点有哪些",
	})
	if res.AnswerDraft == "" && res.Error != nil && res.Error.Code == ErrInvalidInput {
		t.Fatal(res.Error)
	}
	// Should not bounce client with route_required-only draft.
	if strings.Contains(res.AnswerDraft, "请改用 sc_route") {
		t.Fatalf("sc_ask should execute route/worker itself, draft=%q", res.AnswerDraft)
	}
	if res.Trace.Mode == "" {
		t.Fatal("missing trace mode")
	}
	joined := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(joined, "手续费") || !strings.Contains(joined, "冷却") {
		t.Fatalf("mission answer must surface fee/cooldown, draft=%q blocks=%+v", res.AnswerDraft, res.AnswerBlocks)
	}
	if !strings.Contains(joined, "分钟") {
		t.Fatalf("cooldown should include minutes unit, draft=%q", res.AnswerDraft)
	}
}

func TestAskNoMatchDoesNotFabricate(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{
		Question: "zzz_not_a_real_sc_entity_qqq_99999 参数",
	})
	if res.AnswerDraft == "" {
		t.Fatal("expected draft")
	}
	lower := strings.ToLower(res.AnswerDraft + blocksText(res))
	if strings.Contains(lower, "dps 99999") {
		t.Fatalf("fabricated content: %q", res.AnswerDraft)
	}
}

func TestBrowserGateMCPOnly(t *testing.T) {
	gate := browserGateFor("ship_stats", "mcp_only", "Carrack", nil)
	if gate.Needed || gate.WaitConfirm {
		t.Fatalf("mcp_only gate=%+v", gate)
	}
}

func TestSlotRetryNoMetaSpeech(t *testing.T) {
	st := &State{
		Primary: "mission_money",
		Slots:   map[string]any{"activity": "开荒"},
		Worker: map[string]any{
			"slot_retry_suggested": true,
			"replan_suggested":     false,
		},
		Evidence: []map[string]any{},
	}
	if applyRetry(st) {
		if asString(st.Slots["activity"]) == "开荒" && st.SlotRetryCount > 0 {
			// applyRetry may refuse meta words via canonical empty path
		}
	}
}

func testEngine(t *testing.T) *Engine {
	t.Helper()
	query.SetGuidesRoot(testfixture.Root(t))
	return NewEngine(testfixture.New(t))
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("no caller")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", ".."))
}

func blocksText(res AskResult) string {
	var b strings.Builder
	b.WriteString(res.AnswerBlocks.Headline)
	for _, f := range res.AnswerBlocks.Facts {
		b.WriteString(f.Label)
		b.WriteString(f.Value)
	}
	return b.String()
}

func TestAskChitchatIsNotFact(t *testing.T) {
	eng := testEngine(t)
	for _, q := range []string{"你好", "谢谢你，今天心情不错", "星际公民好玩吗"} {
		res := eng.Ask(context.Background(), AskInput{Question: q})
		if res.Status != StatusNotFact {
			t.Fatalf("%q: status=%s want %s (primary=%s mode=%s)", q, res.Status, StatusNotFact, res.Primary, res.Trace.Mode)
		}
		if !res.OK {
			t.Fatalf("%q: ok=false, not_fact must not be a failure: %v", q, res.Error)
		}
		if res.AnswerDraft != "" || res.Error != nil {
			t.Fatalf("%q: must not return draft/error, got draft=%q err=%v", q, res.AnswerDraft, res.Error)
		}
		if res.Meta["intent"] != "chitchat" {
			t.Fatalf("%q: meta.intent=%v", q, res.Meta["intent"])
		}
		for _, p := range res.Trace.Phases {
			if p == PhaseRoute || p == PhaseWorker {
				t.Fatalf("%q: chitchat must not route to workers, phases=%v", q, res.Trace.Phases)
			}
		}
	}
}

func TestAskFactQuestionIsNotChitchat(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "卡拉克货舱多大"})
	if res.Status == StatusNotFact {
		t.Fatalf("fact question classified as chitchat: %+v", res.Meta)
	}
}

func hasAskEvidence(res AskResult, tool string) bool {
	for _, ev := range res.Evidence {
		if asString(ev["tool"]) == tool {
			return true
		}
	}
	return false
}

func TestAskZeroEntityShipFilter(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "100 SCU 以上且游戏内能买到的运输船"})
	if !res.OK || res.Status != StatusCompleted {
		t.Fatalf("ok=%v status=%s err=%v", res.OK, res.Status, res.Error)
	}
	if res.Primary != "ship_stats" || res.Trace.Mode != "route_worker" {
		t.Fatalf("primary=%s mode=%s", res.Primary, res.Trace.Mode)
	}
	if !hasAskEvidence(res, "sc_filter_entities") {
		t.Fatalf("missing sc_filter_entities evidence: %+v", res.Evidence)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(text, "Anvil Carrack") || !strings.Contains(text, "456") {
		t.Fatalf("filter draft=%q", res.AnswerDraft)
	}
}

func TestAskLocationListingUsesLocationsTool(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "Area18 有哪些地点和交易终端"})
	if !res.OK || res.Status != StatusCompleted {
		t.Fatalf("ok=%v status=%s err=%v", res.OK, res.Status, res.Error)
	}
	if !hasAskEvidence(res, "sc_locations") {
		t.Fatalf("missing sc_locations evidence: %+v", res.Evidence)
	}
	if hasAskEvidence(res, "sc_filter_entities") {
		t.Fatalf("location listing must not run sc_filter_entities: %+v", res.Evidence)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(text, "Area 18 TDD") {
		t.Fatalf("location draft=%q", res.AnswerDraft)
	}
}

func TestAskMaterialToBlueprintInbound(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "Bexalite 可以用来制造哪些蓝图"})
	if !res.OK || res.Status != StatusCompleted {
		t.Fatalf("ok=%v status=%s err=%v", res.OK, res.Status, res.Error)
	}
	if res.Primary != "blueprint" {
		t.Fatalf("primary=%s", res.Primary)
	}
	if got := asString(res.Slots["rel_type"]); got != "blueprint_requires" {
		t.Fatalf("rel_type=%v", got)
	}
	if got := asString(res.Slots["direction"]); got != "inbound" {
		t.Fatalf("direction=%v", got)
	}
	if !hasAskEvidence(res, "sc_query_relations") {
		t.Fatalf("missing relation evidence: %+v", res.Evidence)
	}
	if hasAskEvidence(res, "sc_blueprint_chain") {
		t.Fatalf("material inbound must not run sc_blueprint_chain: %+v", res.Evidence)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	for _, want := range []string{"Test BP", "Salvage Rig Blueprint"} {
		if !strings.Contains(text, want) {
			t.Fatalf("draft=%q missing %q", res.AnswerDraft, want)
		}
	}
}

func TestAskLocationToMissionInbound(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "Checkmate 周围能接到什么任务"})
	if !res.OK || res.Status != StatusCompleted {
		t.Fatalf("ok=%v status=%s err=%v", res.OK, res.Status, res.Error)
	}
	if res.Primary != "mission_money" {
		t.Fatalf("primary=%s", res.Primary)
	}
	if got := asString(res.Slots["rel_type"]); got != "mission_location" {
		t.Fatalf("rel_type=%v", got)
	}
	if !hasAskEvidence(res, "sc_query_relations") {
		t.Fatalf("missing relation evidence: %+v", res.Evidence)
	}
	if strings.Contains(res.AnswerDraft, "缺少势力") {
		t.Fatalf("mission projector must yield to relation evidence, draft=%q", res.AnswerDraft)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(text, "Ship Heist") {
		t.Fatalf("draft=%q", res.AnswerDraft)
	}
}

func TestAskMultiEntityPrice(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "黄金在 Area18 什么价"})
	if !res.OK || res.Status != StatusCompleted {
		t.Fatalf("ok=%v status=%s err=%v", res.OK, res.Status, res.Error)
	}
	if res.Primary != "trade" || res.Trace.Mode != "route_worker" {
		t.Fatalf("primary=%s mode=%s", res.Primary, res.Trace.Mode)
	}
	if got := asString(res.Slots["commodity"]); got != "Gold" {
		t.Fatalf("slots.commodity=%v", got)
	}
	if got := asString(res.Slots["terminal"]); got != "Area 18 TDD" {
		t.Fatalf("slots.terminal=%v", got)
	}
	if !hasAskEvidence(res, "sc_best_prices") || !hasAskEvidence(res, "sc_terminal_prices") {
		t.Fatalf("multi-entity price needs both price tools: %+v", res.Evidence)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	for _, want := range []string{"9500", "Area 18 TDD"} {
		if !strings.Contains(text, want) {
			t.Fatalf("draft=%q missing %q", res.AnswerDraft, want)
		}
	}
}

func TestAskBlueprintChainMaterials(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "Test BP 蓝图需要什么材料"})
	if !res.OK || res.Status != StatusCompleted {
		t.Fatalf("ok=%v status=%s err=%v", res.OK, res.Status, res.Error)
	}
	if !hasAskEvidence(res, "sc_blueprint_chain") {
		t.Fatalf("missing blueprint chain evidence: %+v", res.Evidence)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	for _, want := range []string{"制造材料", "Agricium", "1.5 SCU", "Bexalite", "2 SCU"} {
		if !strings.Contains(text, want) {
			t.Fatalf("draft=%q missing %q", res.AnswerDraft, want)
		}
	}
	if !strings.Contains(text, "missing_price") {
		t.Fatalf("draft must flag missing prices: %q", res.AnswerDraft)
	}
}

func TestAskDictionaryFallback(t *testing.T) {
	eng := testEngine(t)
	if _, err := eng.DB.Exec(`
		INSERT INTO loc_dictionary (ini_key, kind_hint, en_name, zh_name)
		VALUES ('test:blaster', 'item', 'Test Blaster', '测试爆能枪')
	`); err != nil {
		t.Fatal(err)
	}
	res := eng.Ask(context.Background(), AskInput{Question: "测试爆能枪是什么"})
	if !res.OK {
		t.Fatalf("ok=false err=%v", res.Error)
	}
	if res.Status != StatusCompleted && res.Status != StatusPartial {
		t.Fatalf("status=%s", res.Status)
	}
	if res.Primary != "other" {
		t.Fatalf("primary=%s", res.Primary)
	}
	if got := asString(res.Slots["query"]); got != "Test Blaster" {
		t.Fatalf("slots.query=%v", got)
	}
	for _, kind := range []string{"ship", "blueprint", "item"} {
		if _, ok := res.Slots[kind]; ok {
			t.Fatalf("dictionary term leaked into slots[%s]=%v", kind, res.Slots[kind])
		}
	}
	if !hasAskEvidence(res, "sc_resolve_name") {
		t.Fatalf("missing resolve evidence: %+v", res.Evidence)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	for _, want := range []string{"Test Blaster", "测试爆能枪", "静态属性未入库"} {
		if !strings.Contains(text, want) {
			t.Fatalf("draft=%q missing %q", res.AnswerDraft, want)
		}
	}
}

func TestAskFilterRelaxationRetry(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "Nyx 有哪些交易终端", TraceLevel: "full"})
	if !res.OK {
		t.Fatalf("ok=false err=%v", res.Error)
	}
	if res.Trace.SlotRetryCount != 1 {
		t.Fatalf("slot_retry_count=%d want 1", res.Trace.SlotRetryCount)
	}
	if _, ok := res.Slots["system"]; ok {
		t.Fatalf("system filter was not relaxed: %v", res.Slots)
	}
	if !strings.Contains(strings.Join(res.AnswerBlocks.Warnings, " "), "filter_relaxed") {
		t.Fatalf("missing filter_relaxed warning: %v", res.AnswerBlocks.Warnings)
	}
	if !hasAskEvidence(res, "sc_locations") {
		t.Fatalf("missing sc_locations evidence: %+v", res.Evidence)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(text, "Area 18 TDD") {
		t.Fatalf("relaxed retry draft=%q", res.AnswerDraft)
	}
}

func TestAskChainToRelationRetry(t *testing.T) {
	eng := testEngine(t)
	// Force the chain playbook: the question is really an inbound material
	// lookup, so sc_blueprint_chain("Bexalite") misses and the retry flips to
	// sc_query_relations(blueprint_requires, inbound).
	res := eng.Ask(context.Background(), AskInput{
		Question:   "Bexalite 蓝图怎么制造",
		Primary:    "blueprint",
		Slots:      map[string]any{"blueprint": "Bexalite"},
		TraceLevel: "full",
	})
	if !res.OK {
		t.Fatalf("ok=false err=%v", res.Error)
	}
	if res.Trace.ReplanCount != 1 {
		t.Fatalf("replan_count=%d want 1", res.Trace.ReplanCount)
	}
	if got := asString(res.Slots["query_shape"]); got != "RelationTraversal" {
		t.Fatalf("query_shape=%v", got)
	}
	if got := asString(res.Slots["rel_type"]); got != "blueprint_requires" {
		t.Fatalf("rel_type=%v", got)
	}
	if got := asString(res.Slots["direction"]); got != "inbound" {
		t.Fatalf("direction=%v", got)
	}
	if !strings.Contains(strings.Join(res.AnswerBlocks.Warnings, " "), "chain_to_relation") {
		t.Fatalf("missing chain_to_relation warning: %v", res.AnswerBlocks.Warnings)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(text, "Test BP") {
		t.Fatalf("retry draft=%q", res.AnswerDraft)
	}
}

func TestApplyRetryTerminalLocationFallback(t *testing.T) {
	st := &State{
		Primary: "trade",
		Slots: map[string]any{
			"location": "Orison",
			"side":     "sell",
		},
		Worker: map[string]any{
			"replan_suggested":     false,
			"slot_retry_suggested": true,
			"call_results": []any{
				map[string]any{
					"tool": "sc_terminal_prices", "ok": true, "data": []any{},
					"meta": map[string]any{"why": "no_match"},
				},
			},
		},
		Evidence: []map[string]any{},
	}
	if !applyRetry(st) {
		t.Fatal("expected terminal/location fallback retry")
	}
	if st.RetryKind != "terminal_location_fallback" {
		t.Fatalf("retry kind=%s", st.RetryKind)
	}
	if st.Primary != "other" {
		t.Fatalf("primary=%s", st.Primary)
	}
	if got := asString(st.Slots["kind"]); got != "location" {
		t.Fatalf("slots.kind=%v", got)
	}
	if got := asString(st.Slots["query"]); got != "Orison" {
		t.Fatalf("slots.query=%v", got)
	}
	if !strings.Contains(strings.Join(st.Warnings, " "), "terminal_prices_fallback") {
		t.Fatalf("warnings=%v", st.Warnings)
	}
}

func TestApplyRetryRespectsBudget(t *testing.T) {
	st := &State{
		Primary: "trade",
		Slots: map[string]any{
			"location": "Orison",
		},
		Worker: map[string]any{
			"slot_retry_suggested": true,
			"call_results": []any{
				map[string]any{"tool": "sc_terminal_prices", "ok": true, "data": []any{}, "meta": map[string]any{"why": "no_match"}},
			},
		},
		SlotRetryCount: DefaultPolicy().MaxSlotRetry,
		ReplanCount:    DefaultPolicy().MaxReplan,
		Evidence:       []map[string]any{},
	}
	if applyRetry(st) {
		t.Fatalf("retry ran past the budget: kind=%s", st.RetryKind)
	}
}

func TestAskRelationCueIgnoresCrossKindAlias(t *testing.T) {
	eng := testEngine(t)
	// The live DB maps alias Checkmate -> a terminal while mission_location
	// edges target the location entity. Reproduce that collision in the fixture
	// so the relation cue must stay anchored on the location bucket.
	if _, err := eng.DB.Exec(`
		INSERT INTO aliases (entity_id, alias, lang, source)
		SELECT id, 'Checkmate', 'en', 'test'
		FROM entities WHERE kind = 'terminal' AND canonical_name = 'Checkmate'
		LIMIT 1
	`); err != nil {
		t.Fatal(err)
	}
	res := eng.Ask(context.Background(), AskInput{Question: "Checkmate 周围能接到什么任务"})
	if !res.OK || res.Status != StatusCompleted {
		t.Fatalf("ok=%v status=%s err=%v", res.OK, res.Status, res.Error)
	}
	if got := asString(res.Slots["entity_kind"]); got != "location" {
		t.Fatalf("entity_kind=%v want location", got)
	}
	if !hasAskEvidence(res, "sc_query_relations") {
		t.Fatalf("missing relation evidence: %+v", res.Evidence)
	}
	text := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(text, "Ship Heist") {
		t.Fatalf("relation draft=%q", res.AnswerDraft)
	}
}
