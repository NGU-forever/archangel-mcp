package query_test

import (
	"strings"
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
)

func TestMissionDisplayTitleNeverLeadsWithDebugName(t *testing.T) {
	row := map[string]any{
		"title":      "Junior Hauler Needed for Small Shipment",
		"title_zh":   "小型运输：招募初级货运飞行员",
		"debug_name": "CleanAir_Bulk_Hauling_Small_Stanton",
	}
	title := query.MissionDisplayTitle(row)
	if strings.Contains(title, "CleanAir_Bulk") {
		t.Fatalf("display title leaked debug_name: %q", title)
	}
	if !strings.Contains(title, "Junior Hauler") || !strings.Contains(title, "初级货运") {
		t.Fatalf("display title lost bilingual parts: %q", title)
	}
	withDebug := query.MissionDisplayTitleWithDebug(row, true)
	if !strings.Contains(withDebug, "CleanAir_Bulk_Hauling_Small_Stanton") {
		t.Fatalf("explicit debug mode must append debug_name: %q", withDebug)
	}

	debugOnly := map[string]any{"debug_name": "Adagio_RG_FPSSalvage_Pyro_S1Components"}
	got := query.MissionDisplayTitle(debugOnly)
	if strings.Contains(got, "Adagio_RG") {
		t.Fatalf("debug-only row still surfaced debug_name: %q", got)
	}
	if got != "未命名任务" {
		t.Fatalf("debug-only title=%q want 未命名任务", got)
	}
}

func TestFoldMissionFamiliesCollapsesTemplateVariants(t *testing.T) {
	base := map[string]any{
		"title": "Junior Hauler Needed for Small Shipment", "title_zh": "小型运输",
		"debug_name": "CleanAir_Bulk_Hauling_Small", "contractor": "Red Wind Linehaul",
		"reputation_rank": "Junior", "reward_uec": 30000.0, "cost_uec": 2500.0, "illegal": 0,
	}
	rows := []map[string]any{}
	for i := 0; i < 12; i++ {
		row := map[string]any{}
		for k, v := range base {
			row[k] = v
		}
		row["locations"] = []any{"Station " + string(rune('A'+i)), "Area 18"}
		rows = append(rows, row)
	}
	folded := query.FoldMissionFamilies(rows)
	if len(folded) != 1 {
		t.Fatalf("folded rows=%d want 1: %+v", len(folded), folded)
	}
	got := folded[0]
	if got["variant_count"] != 12 {
		t.Fatalf("variant_count=%v want 12", got["variant_count"])
	}
	locs, _ := got["sample_locations"].([]string)
	if len(locs) != 3 {
		t.Fatalf("sample_locations=%v want 3", got["sample_locations"])
	}
	for _, loc := range locs {
		if loc == "" {
			t.Fatalf("empty sample location: %v", locs)
		}
	}
	display, _ := got["display_title"].(string)
	if strings.Contains(display, "CleanAir_Bulk") || strings.Contains(display, "_") {
		t.Fatalf("folded display title leaked debug_name: %q", display)
	}
}

func TestFoldMissionFamiliesKeepsDistinctFamilies(t *testing.T) {
	mk := func(reward float64, system string) map[string]any {
		return map[string]any{
			"title": "Certification Required", "contractor": "Bit Zeros",
			"reputation_rank": "Junior", "reward_uec": reward, "cost_uec": 1000.0,
			"illegal": 0, "systems": system,
		}
	}
	rows := []map[string]any{
		mk(10000, "Pyro"), mk(10000, "Pyro"), mk(20000, "Pyro"),
		{"title": "Ship Heist", "contractor": "Bit Zeros", "reward_uec": 120000.0},
	}
	folded := query.FoldMissionFamilies(rows)
	if len(folded) != 3 {
		t.Fatalf("folded=%d want 3 (2 reward families + 1 single): %+v", len(folded), folded)
	}
	if folded[0]["variant_count"] != 2 {
		t.Fatalf("first family variant_count=%v want 2", folded[0]["variant_count"])
	}
	if _, has := folded[2]["variant_count"]; has {
		t.Fatalf("single-row family must not carry variant_count: %+v", folded[2])
	}
}

func TestFoldMissionFamiliesEmptyInput(t *testing.T) {
	if got := query.FoldMissionFamilies(nil); len(got) != 0 {
		t.Fatalf("nil input produced %+v", got)
	}
}
