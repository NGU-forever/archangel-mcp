package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/orchestrate"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestAskMarkdownOmitsAuditAlertsWhenVerified(t *testing.T) {
	res := orchestrate.AskResult{
		OK: true, Status: orchestrate.StatusCompleted, Primary: "ship_stats",
		AnswerBlocks: orchestrate.AnswerBlocks{
			Headline: "Anvil Carrack（铁砧 卡拉克）",
			Facts: []orchestrate.FactBlock{
				{Label: "货舱", Value: "456 SCU"},
				{Label: "买价", Value: "26,657,500 aUEC"},
			},
		},
		Audit: &orchestrate.AuditReport{VerificationOK: true},
	}
	md, meta := buildAskMarkdown(res)
	if strings.Contains(md, "AUDIT_ALERTS") {
		t.Fatalf("verified answer must not pay audit tokens:\n%s", md)
	}
	if !strings.Contains(md, "| 属性 | 数值 / 内容 |") || !strings.Contains(md, "456 SCU") {
		t.Fatalf("markdown table missing:\n%s", md)
	}
	if meta["verification_ok"] != true || meta["primary"] != "ship_stats" {
		t.Fatalf("structured meta=%v", meta)
	}
}

func TestAskMarkdownNotFactIsSingleLine(t *testing.T) {
	res := orchestrate.AskResult{OK: true, Status: orchestrate.StatusNotFact, Primary: "chitchat"}
	md, _ := buildAskMarkdown(res)
	if md != notFactMarkdown {
		t.Fatalf("not_fact markdown=%q", md)
	}
	if strings.Contains(md, "\n") {
		t.Fatalf("not_fact must be a single line: %q", md)
	}
}

func TestAskMarkdownEmitsAlertsWhenUnverified(t *testing.T) {
	res := orchestrate.AskResult{
		OK: true, Status: orchestrate.StatusCompleted, Primary: "trade",
		AnswerBlocks: orchestrate.AnswerBlocks{
			Headline: "Gold 行情", Facts: []orchestrate.FactBlock{{Label: "买价", Value: "7000"}},
		},
		Audit: &orchestrate.AuditReport{
			VerificationOK: false,
			FilterAudit:    orchestrate.FilterAudit{RelaxedOrDropped: []string{"system"}},
			ClaimGaps:      []string{"commodity Gold: 本地无买卖报价"},
			FreshnessGate:  orchestrate.FreshnessAudit{Stale: true, GameVersion: "3.24.2", NeedsLiveVerify: true, StaleSources: []string{"uex"}},
			VerifySources:  []orchestrate.VerifySourceHint{{SiteName: "UEX Corp", URL: "https://uexcorp.space", SearchTerm: "Gold"}},
		},
	}
	md, meta := buildAskMarkdown(res)
	for _, want := range []string{"AUDIT_ALERTS", "filter_relaxed", "claim_gap", "stale_price", "UEX Corp"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
	if meta["verification_ok"] != false {
		t.Fatalf("structured meta=%v", meta)
	}
}

// TestAskMarkdownKeepsBlueprintMissionTail locks the anti-truncation contract:
// a mission row well past the old facts[:8] window must still render.
func TestAskMarkdownKeepsBlueprintMissionTail(t *testing.T) {
	facts := []orchestrate.FactBlock{
		{Label: "蓝图", Value: "Salvage Rig Blueprint"},
		{Label: "制造时间", Value: "2 分钟"},
		{Label: "制造材料", Value: "共 12 项；参考成本 1,234,567 aUEC"},
	}
	for i := 0; i < 10; i++ {
		facts = append(facts, orchestrate.FactBlock{Label: "材料 M", Value: "1 SCU"})
	}
	facts = append(facts, orchestrate.FactBlock{Label: "掉落任务", Value: "Ship Heist（Bit Zeros）"})
	res := orchestrate.AskResult{
		OK: true, Status: orchestrate.StatusCompleted, Primary: "blueprint",
		AnswerBlocks: orchestrate.AnswerBlocks{Headline: "Salvage Rig Blueprint", Facts: facts},
		Audit:        &orchestrate.AuditReport{VerificationOK: true},
	}
	md, _ := buildAskMarkdown(res)
	if !strings.Contains(md, "Ship Heist（Bit Zeros）") {
		t.Fatalf("blueprint mission tail truncated:\n%s", md)
	}
}

func TestAskMarkdownPayloadAtLeastHalfSmallerThanJSON(t *testing.T) {
	res := orchestrate.AskResult{
		OK: true, Status: orchestrate.StatusCompleted, Primary: "ship_stats",
		Path:  "mcp_only",
		Slots: map[string]any{"ship": "Anvil Carrack", "query_shape": "EntityLookup"},
		AnswerDraft: "卡拉克是 Anvil Aerospace 的大型探索船，货舱 456 SCU。" +
			"买价 26,657,500 aUEC，位于 Astro Armada - Area18。" +
			"该船还可用于货运、勘探与远征。",
		AnswerBlocks: orchestrate.AnswerBlocks{
			Headline: "Anvil Carrack（铁砧 卡拉克）",
			Facts: []orchestrate.FactBlock{
				{Label: "厂商", Value: "Anvil Aerospace (ANVL)"},
				{Label: "尺寸", Value: "Large"},
				{Label: "定位", Value: "Exploration / Expedition"},
				{Label: "货舱", Value: "456 SCU"},
				{Label: "质量", Value: "4,397,858 kg"},
				{Label: "最低买价", Value: "26,657,500 aUEC @ Astro Armada - Area18"},
				{Label: "购点", Value: "共 2 个购点"},
			},
		},
		Evidence: []map[string]any{
			{"tool": "sc_entity_facts", "ok": true, "data": map[string]any{
				"entity": map[string]any{"canonical_name": "Anvil Carrack", "kind": "ship"},
				"facts": []map[string]any{
					{"key": "cargo_scu", "value_num": 456.0, "source": "scw"},
					{"key": "mass", "value_num": 4397858.0, "source": "scw"},
					{"key": "size", "value_text": "Large", "source": "scw"},
					{"key": "career", "value_text": "Exploration", "source": "scw"},
					{"key": "foci", "value_text": "Exploration, Cargo", "source": "scw"},
					{"key": "buy_shop_count", "value_num": 2.0, "source": "uex"},
				},
			}},
			{"tool": "sc_best_prices", "ok": true, "data": []map[string]any{
				{"terminal": "Astro Armada - Area18", "price": 26657500.0, "side": "buy"},
			}},
		},
		Meta:  map[string]any{"as_of": "4.10.3-live.13220821"},
		Audit: &orchestrate.AuditReport{VerificationOK: true},
	}
	md, _ := buildAskMarkdown(res)
	body := buildAskBody(res, "brief", "none")
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(md)*2 > len(raw) {
		t.Fatalf("markdown=%d bytes, JSON brief=%d bytes; want >=50%% smaller", len(md), len(raw))
	}
}

func TestAskToolDefaultsToMarkdown(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectDefaultServer(t, testfixture.New(t))
	res, _ := callTool(t, session, "sc_ask", map[string]any{"question": "卡拉克货舱多大"})
	text := toolText(t, res)
	if !strings.HasPrefix(text, "### ") {
		t.Fatalf("default sc_ask must return Markdown, got %q", text)
	}
	if strings.Contains(text, "AUDIT_ALERTS") && strings.Contains(text, "verification_ok") {
		t.Fatalf("unexpected audit noise: %q", text)
	}
	// format=json keeps the legacy envelope for HTTP/back-compat hosts.
	_, env := callTool(t, session, "sc_ask", map[string]any{"question": "卡拉克货舱多大", "format": "json"})
	if _, ok := env["data"].(map[string]any); !ok {
		t.Fatalf("json format must return the legacy envelope: %v", env)
	}
}

func TestAskToolDualTrackCompare(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	session := connectDefaultServer(t, testfixture.New(t))
	_, env := callTool(t, session, "sc_ask", map[string]any{
		"question": "卡拉克和短剑对比", "entities": []string{"卡拉克", "短剑"}, "format": "json",
	})
	data, _ := env["data"].(map[string]any)
	if data["primary"] != "ship_stats" {
		t.Fatalf("primary=%v want ship_stats", data["primary"])
	}
	draft, _ := data["answer_draft"].(string)
	if !strings.Contains(draft, "Anvil Carrack") || !strings.Contains(draft, "Aegis Gladius") {
		t.Fatalf("compare draft missing entities: %q", draft)
	}
	found := false
	for _, ev := range anyxMaps(data["evidence"]) {
		if ev["tool"] == "sc_compare_entities" {
			found = true
		}
	}
	if !found {
		t.Fatalf("compare evidence missing: %v", data["evidence"])
	}
}

func toolText(t *testing.T, res *sdk.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatal("tool result has no content")
	}
	text, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content type %T", res.Content[0])
	}
	return text.Text
}

func anyxMaps(v any) []map[string]any {
	switch t := v.(type) {
	case []map[string]any:
		return t
	case []any:
		out := make([]map[string]any, 0, len(t))
		for _, item := range t {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}
