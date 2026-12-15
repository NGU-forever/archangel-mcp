package worker

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

func TestWavesSkipsNodeWhenUpstreamFailed(t *testing.T) {
	var downstreamCalls int32
	handlers := func(ctx context.Context, tool string, args map[string]any) map[string]any {
		if tool == "sc_resolve_name" {
			return map[string]any{
				"ok": false, "error": "boom", "data": nil,
				"meta": map[string]any{},
			}
		}
		atomic.AddInt32(&downstreamCalls, 1)
		return map[string]any{
			"ok": true, "data": map[string]any{"entity": "x"},
			"meta": map[string]any{},
		}
	}
	calls := []map[string]any{
		{"id": "r1", "tool": "sc_resolve_name", "args": map[string]any{"text": "Carrack"}, "needs": []string{}},
		{"id": "c2", "tool": "sc_entity_facts", "args": map[string]any{"name_or_id": "$r1.canonical"}, "needs": []string{"r1"}},
	}
	ordered, results := waves(context.Background(), calls, handlers)
	if got := atomic.LoadInt32(&downstreamCalls); got != 0 {
		t.Fatalf("downstream handler called %d times, want 0", got)
	}
	if len(ordered) != 2 {
		t.Fatalf("ordered len=%d, want 2", len(ordered))
	}
	row := results["c2"]
	if row == nil {
		t.Fatal("missing skipped row for c2")
	}
	if row["ok"] != false || row["skipped"] != true {
		t.Fatalf("expected skipped failure row, got %#v", row)
	}
	if row["error"] != "upstream_failed" {
		t.Fatalf("error=%v, want upstream_failed", row["error"])
	}
	meta, _ := row["meta"].(map[string]any)
	if meta["why"] != "upstream_failed" || meta["failed_need"] != "r1" {
		t.Fatalf("meta=%#v", meta)
	}
	if results["r1"]["skipped"] == true {
		t.Fatal("the failing upstream row must not be marked skipped")
	}
}

func TestWavesSkipsNodeWhenUpstreamResolveEmpty(t *testing.T) {
	var factsCalls, leaked int32
	handlers := func(ctx context.Context, tool string, args map[string]any) map[string]any {
		if tool == "sc_resolve_name" {
			return map[string]any{
				"ok": true, "data": []any{},
				"meta": map[string]any{"why": "no_match"},
			}
		}
		atomic.AddInt32(&factsCalls, 1)
		if s, _ := args["name_or_id"].(string); strings.Contains(s, "$") || strings.Contains(s, ".canonical") {
			atomic.AddInt32(&leaked, 1)
		}
		return map[string]any{
			"ok": true, "data": map[string]any{"entity": "x"},
			"meta": map[string]any{},
		}
	}
	calls := []map[string]any{
		{"id": "r1", "tool": "sc_resolve_name", "args": map[string]any{"text": "Ghost"}, "needs": []string{}},
		{"id": "facts", "tool": "sc_entity_facts", "args": map[string]any{"name_or_id": "$r1.canonical"}, "needs": []string{"r1"}},
	}
	_, results := waves(context.Background(), calls, handlers)
	if got := atomic.LoadInt32(&factsCalls); got != 0 {
		t.Fatalf("facts handler called %d times, want 0", got)
	}
	if got := atomic.LoadInt32(&leaked); got != 0 {
		t.Fatalf("raw placeholder leaked downstream %d times", got)
	}
	row := results["facts"]
	if row == nil {
		t.Fatal("missing skipped row for facts")
	}
	if row["skipped"] != true || row["error"] != "upstream_empty" {
		t.Fatalf("row=%#v, want skipped upstream_empty", row)
	}
	meta, _ := row["meta"].(map[string]any)
	if meta["why"] != "upstream_empty" || meta["failed_need"] != "r1" {
		t.Fatalf("meta=%#v", meta)
	}
}

func TestWavesCascadeABCShortCircuits(t *testing.T) {
	var bCalls, cCalls int32
	handlers := func(ctx context.Context, tool string, args map[string]any) map[string]any {
		switch tool {
		case "sc_resolve_name":
			return map[string]any{
				"ok": false, "error": "boom", "data": nil,
				"meta": map[string]any{},
			}
		case "sc_entity_facts":
			atomic.AddInt32(&bCalls, 1)
		case "sc_query_relations":
			atomic.AddInt32(&cCalls, 1)
		}
		return map[string]any{
			"ok": true, "data": map[string]any{"x": 1},
			"meta": map[string]any{},
		}
	}
	calls := []map[string]any{
		{"id": "a", "tool": "sc_resolve_name", "args": map[string]any{"text": "Carrack"}, "needs": []string{}},
		{"id": "b", "tool": "sc_entity_facts", "args": map[string]any{"name_or_id": "$a.canonical"}, "needs": []string{"a"}},
		{"id": "c", "tool": "sc_query_relations", "args": map[string]any{"entity": "$b.canonical"}, "needs": []string{"b"}},
	}
	ordered, results := waves(context.Background(), calls, handlers)
	if got := atomic.LoadInt32(&bCalls); got != 0 {
		t.Fatalf("B handler called %d times, want 0", got)
	}
	if got := atomic.LoadInt32(&cCalls); got != 0 {
		t.Fatalf("C handler called %d times, want 0", got)
	}
	if len(ordered) != 3 {
		t.Fatalf("ordered len=%d, want 3", len(ordered))
	}
	for _, id := range []string{"b", "c"} {
		row := results[id]
		if row["skipped"] != true || row["ok"] != false {
			t.Fatalf("%s row=%#v, want skipped failure", id, row)
		}
	}
	if meta, _ := results["b"]["meta"].(map[string]any); meta["failed_need"] != "a" {
		t.Fatalf("B failed_need=%v, want a", meta["failed_need"])
	}
	if meta, _ := results["c"]["meta"].(map[string]any); meta["failed_need"] != "b" {
		t.Fatalf("C failed_need=%v, want b", meta["failed_need"])
	}
}

func TestCollectFailedCallsAndAggregateMetaIgnoreSkipped(t *testing.T) {
	rows := []map[string]any{
		{
			"id": "skip", "tool": "sc_entity_facts", "ok": false, "skipped": true,
			"error": "upstream_failed", "data": nil,
			"meta": map[string]any{
				"why": "upstream_failed", "failed_need": "r1",
				"stale": true, "source": "uex", "game_version": "3.24.2",
			},
		},
		{
			"id": "bad", "tool": "sc_best_prices", "args": map[string]any{"commodity": "Gold"},
			"ok": false, "error": "boom", "data": nil, "meta": map[string]any{},
		},
		{
			"id": "ok", "tool": "sc_answer", "ok": true,
			"data": map[string]any{"answer_draft": "ok"}, "meta": map[string]any{},
		},
	}
	failed := CollectFailedCalls(rows)
	if len(failed) != 1 || failed[0]["tool"] != "sc_best_prices" {
		t.Fatalf("failed=%#v, want only the real sc_best_prices failure", failed)
	}
	meta := AggregateCallMeta(rows)
	if meta["stale"] != false {
		t.Fatalf("stale=%v, want false (skipped row must be ignored)", meta["stale"])
	}
	if staleSources, _ := meta["stale_sources"].([]any); len(staleSources) != 0 {
		t.Fatalf("stale_sources=%#v, want empty", meta["stale_sources"])
	}
	if versions, _ := meta["game_versions"].([]any); len(versions) != 0 {
		t.Fatalf("game_versions=%#v, want empty", meta["game_versions"])
	}
	sources := map[string]bool{}
	for _, s := range meta["sources"].([]any) {
		if str, ok := s.(string); ok {
			sources[str] = true
		}
	}
	if sources["sc_entity_facts"] {
		t.Fatalf("sources=%#v must not include skipped tool", meta["sources"])
	}
	if !sources["sc_best_prices"] || !sources["sc_answer"] {
		t.Fatalf("sources=%#v missing real calls", meta["sources"])
	}
}
