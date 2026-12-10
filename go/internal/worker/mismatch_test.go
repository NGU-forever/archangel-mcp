package worker

import "testing"

func TestFamiliesPresentSkipsWeakAugment(t *testing.T) {
	rows := []map[string]any{
		{
			"tool": "sc_search_docs", "ok": true, "data": []any{},
			"meta": map[string]any{"why": "no_match"},
		},
		{
			"tool": "sc_answer", "ok": true,
			"data":            map[string]any{"answer_draft": "generic howto"},
			"augmented":       true,
			"evidence_weight": 0,
		},
	}
	present := familiesPresent(rows)
	if len(present) != 0 {
		t.Fatalf("weak augment must not populate families: %#v", present)
	}
	if !StrongFamilyMissing("howto", rows) {
		t.Fatal("howto with only weak answer should report strong family missing")
	}
}

func TestFamiliesPresentCountsResolveFactsAugment(t *testing.T) {
	rows := []map[string]any{
		{
			"tool": "sc_entity_facts", "ok": true,
			"data":            map[string]any{"entity": map[string]any{"kind": "ship"}},
			"augmented":       true,
			"evidence_weight": 1,
		},
	}
	if StrongFamilyMissing("ship_stats", rows) {
		t.Fatal("resolve→facts augment should satisfy ship_stats strong family")
	}
}

func TestAggregateCallMetaStale(t *testing.T) {
	rows := []map[string]any{
		{
			"tool": "sc_best_prices", "ok": true,
			"meta": map[string]any{"stale": true, "game_version": "3.24.2", "as_of": "4.10.3"},
		},
		{
			"tool": "sc_resolve_name", "ok": true,
			"meta": map[string]any{},
		},
	}
	meta := AggregateCallMeta(rows)
	if meta["stale"] != true {
		t.Fatalf("expected stale=true, got %#v", meta)
	}
	if meta["as_of"] != "4.10.3" {
		t.Fatalf("as_of=%v", meta["as_of"])
	}
	staleSources, _ := meta["stale_sources"].([]any)
	if len(staleSources) != 1 || staleSources[0] != "sc_best_prices" {
		t.Fatalf("stale_sources=%#v", meta["stale_sources"])
	}
}

func evidenceRow(tool string, data any) map[string]any {
	return map[string]any{"tool": tool, "ok": true, "data": data, "meta": map[string]any{}}
}

func TestToolFamilyCoversNewDataTools(t *testing.T) {
	want := map[string]string{
		"sc_query_relations": "relations",
		"sc_filter_entities": "filter",
		"sc_blueprint_chain": "blueprint_chain",
	}
	for tool, family := range want {
		if got := toolFamily[tool]; got != family {
			t.Errorf("toolFamily[%q] = %q, want %q", tool, got, family)
		}
	}
}

func TestStrongFamilyMissingAcceptsNewFamilies(t *testing.T) {
	cases := []struct {
		name    string
		primary string
		tool    string
		data    any
	}{
		{"ship_stats accepts filter", "ship_stats", "sc_filter_entities", []map[string]any{{"canonical_name": "Carrack"}}},
		{"ship_buy accepts filter", "ship_buy", "sc_filter_entities", []map[string]any{{"canonical_name": "Carrack"}}},
		{"mission_rep accepts relations", "mission_rep", "sc_query_relations", []map[string]any{{"rel_type": "mission_location"}}},
		{"mission_money accepts relations", "mission_money", "sc_query_relations", []map[string]any{{"rel_type": "mission_location"}}},
		{"blueprint accepts blueprint_chain", "blueprint", "sc_blueprint_chain", map[string]any{"blueprint": map[string]any{"name": "Test BP"}}},
		{"blueprint accepts relations", "blueprint", "sc_query_relations", []map[string]any{{"rel_type": "blueprint_requires"}}},
		{"crafting accepts blueprint_chain", "crafting", "sc_blueprint_chain", map[string]any{"blueprint": map[string]any{"name": "Test BP"}}},
		{"crafting accepts relations", "crafting", "sc_query_relations", []map[string]any{{"rel_type": "blueprint_requires"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows := []map[string]any{evidenceRow(c.tool, c.data)}
			if StrongFamilyMissing(c.primary, rows) {
				t.Fatalf("StrongFamilyMissing(%q) must accept %s", c.primary, c.tool)
			}
		})
	}
}

func TestStrongFamilyMissingStillRequiresEvidence(t *testing.T) {
	rows := []map[string]any{evidenceRow("sc_resolve_name", []map[string]any{{"canonical_name": "Test BP", "kind": "blueprint"}})}
	if !StrongFamilyMissing("blueprint", rows) {
		t.Fatal("resolve-only blueprint evidence must still report a missing strong family")
	}
}

func TestCheckMismatchAcceptsOtherNewFamilies(t *testing.T) {
	cases := []struct {
		name    string
		primary string
		tool    string
		data    any
	}{
		{"other accepts locations", "other", "sc_locations", []map[string]any{{"canonical_name": "Checkmate"}}},
		{"other accepts filter", "other", "sc_filter_entities", []map[string]any{{"canonical_name": "Carrack"}}},
		{"other accepts relations", "other", "sc_query_relations", []map[string]any{{"rel_type": "mission_location"}}},
		{"other accepts blueprint_chain", "other", "sc_blueprint_chain", map[string]any{"blueprint": map[string]any{"name": "Test BP"}}},
		{"ship_stats accepts filter", "ship_stats", "sc_filter_entities", []map[string]any{{"canonical_name": "Carrack"}}},
		{"mission_rep accepts relations", "mission_rep", "sc_query_relations", []map[string]any{{"rel_type": "mission_location"}}},
		{"blueprint accepts blueprint_chain", "blueprint", "sc_blueprint_chain", map[string]any{"blueprint": map[string]any{"name": "Test BP"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rows := []map[string]any{evidenceRow(c.tool, c.data)}
			if CheckMismatch(c.primary, rows) {
				t.Fatalf("CheckMismatch(%q) must accept %s", c.primary, c.tool)
			}
		})
	}
}

func TestCheckMismatchOtherStillRejectsUnknownFamily(t *testing.T) {
	// A family outside expected["other"] must still be flagged, otherwise the
	// "catch-all accepts everything" relaxation would hide real mismatches.
	rows := []map[string]any{evidenceRow("sc_data_freshness", []map[string]any{{"source": "uex"}})}
	if !CheckMismatch("other", rows) {
		t.Fatal("other should still mismatch on an unrelated family")
	}
}

func TestMaybeAugmentSkipsFactsWhenStructuredToolHasData(t *testing.T) {
	calls := []map[string]any{
		{"id": "r1", "tool": "sc_resolve_name"},
		{"id": "c2", "tool": "sc_blueprint_chain"},
	}
	results := map[string]map[string]any{
		"r1": evidenceRow("sc_resolve_name", []map[string]any{{"canonical_name": "Test BP", "kind": "blueprint"}}),
		"c2": evidenceRow("sc_blueprint_chain", map[string]any{"blueprint": map[string]any{"name": "Test BP"}}),
	}
	if extra := MaybeAugment(calls, results, "blueprint", "Test BP 蓝图材料"); len(extra) != 0 {
		t.Fatalf("structured tool data must suppress sc_entity_facts augment, got %#v", extra)
	}

	delete(results, "c2")
	extra := MaybeAugment(calls, results, "blueprint", "Test BP 蓝图材料")
	if len(extra) != 1 || extra[0]["tool"] != "sc_entity_facts" {
		t.Fatalf("resolve-only blueprint should still augment facts, got %#v", extra)
	}
}

func TestMaybeAugmentSkipsEmptyFallbackWhenStructuredToolHasData(t *testing.T) {
	calls := []map[string]any{
		{"id": "r1", "tool": "sc_resolve_name"},
		{"id": "c2", "tool": "sc_query_relations"},
	}
	results := map[string]map[string]any{
		"r1": evidenceRow("sc_resolve_name", []map[string]any{{"canonical_name": "Gold", "kind": "commodity"}}),
		"c2": evidenceRow("sc_query_relations", []map[string]any{{"rel_type": "blueprint_requires"}}),
	}
	if extra := MaybeAugment(calls, results, "howto", "Gold 能造什么"); len(extra) != 0 {
		t.Fatalf("structured tool data must suppress the empty-intent fallback, got %#v", extra)
	}

	delete(results, "c2")
	results["r1"] = map[string]any{"tool": "sc_resolve_name", "ok": true, "data": []map[string]any{}, "meta": map[string]any{}}
	extra := MaybeAugment(calls, results, "howto", "Gold 能造什么")
	if len(extra) == 0 {
		t.Fatal("empty-intent fallback should still run when no structured data is present")
	}
}
