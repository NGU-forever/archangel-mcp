package orchestrate

import (
	"context"
	"strings"
	"testing"
)

func TestEngineDualTrackCompare(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{
		Question: "卡拉克和短剑哪个更适合跑货",
		Entities: []string{"卡拉克", "短剑"},
		Intent:   "compare",
	})
	if res.Status != StatusCompleted {
		t.Fatalf("status=%s error=%+v", res.Status, res.Error)
	}
	if res.Primary != "ship_stats" {
		t.Fatalf("primary=%s want ship_stats", res.Primary)
	}
	if res.Trace.Mode != "dual_track" {
		t.Fatalf("mode=%s want dual_track", res.Trace.Mode)
	}
	if !hasAskEvidence(res, "sc_compare_entities") {
		t.Fatalf("missing compare evidence: %+v", res.Evidence)
	}
	joined := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(joined, "Anvil Carrack") || !strings.Contains(joined, "Aegis Gladius") {
		t.Fatalf("compare output missing ships: %q", joined)
	}
	if !strings.Contains(joined, "最大货舱") {
		t.Fatalf("compare output missing deterministic diff: %q", joined)
	}
}

func TestEngineDualTrackTradePlanUsesShipCargo(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{
		Question:    "开卡拉克揣 150 万在斯坦顿跑什么货最赚",
		Entities:    []string{"卡拉克"},
		Intent:      "trade_plan",
		Constraints: map[string]any{"max_budget": 1500000.0, "system": "stanton"},
	})
	if res.Status != StatusCompleted {
		t.Fatalf("status=%s error=%+v", res.Status, res.Error)
	}
	if res.Primary != "trade_route" {
		t.Fatalf("primary=%s want trade_route", res.Primary)
	}
	if !hasAskEvidence(res, "sc_trade_plan") {
		t.Fatalf("missing trade plan evidence: %+v", res.Evidence)
	}
	joined := res.AnswerDraft + " " + blocksText(res)
	if !strings.Contains(joined, "货舱 456 SCU") {
		t.Fatalf("ship cargo was not auto-fed: %q", joined)
	}
	if !strings.Contains(joined, "路线 1") {
		t.Fatalf("trade plan routes missing: %q", joined)
	}
}

func TestEngineDualTrackFilterMergesConstraints(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{
		Question:    "帮我筛船",
		Intent:      "filter",
		Constraints: map[string]any{"min_cargo_scu": 0.0, "exclude_manufacturer": "Anvil"},
	})
	if res.Status != StatusPartial && res.Status != StatusCompleted {
		t.Fatalf("status=%s", res.Status)
	}
	if !hasAskEvidence(res, "sc_filter_entities") {
		t.Fatalf("missing filter evidence: %+v", res.Evidence)
	}
	joined := res.AnswerDraft + " " + blocksText(res)
	if strings.Contains(joined, "Anvil Carrack") {
		t.Fatalf("exclude_manufacturer was not applied: %q", joined)
	}
}

func TestDualTrackFilterAndLookupMappings(t *testing.T) {
	if got := filterTrackKind(map[string]any{"item_type": "Shield", "size": 2}); got != "item" {
		t.Fatalf("filterTrackKind(item_type)=%q want item", got)
	}
	if got := filterTrackKind(map[string]any{"kind": "item"}); got != "item" {
		t.Fatalf("filterTrackKind(kind=item)=%q want item", got)
	}
	if got := filterTrackPrimary("item"); got != "other" {
		t.Fatalf("filterTrackPrimary(item)=%q want other", got)
	}
	if got := lookupTrackPrimary(map[string][]map[string]any{"faction": {{"canonical_name": "Bounty Hunters Guild"}}}); got != "mission_money" {
		t.Fatalf("lookupTrackPrimary(faction)=%q want mission_money", got)
	}
	if got := lookupTrackPrimary(map[string][]map[string]any{"terminal": {{"canonical_name": "TDD - Area18"}}}); got != "trade" {
		t.Fatalf("lookupTrackPrimary(terminal)=%q want trade", got)
	}
}
