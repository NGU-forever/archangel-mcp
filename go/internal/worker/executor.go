package worker

import (
	"context"
	"sort"
	"sync"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/router"
)

// Invoker runs a named MCP-style tool and returns the parsed envelope map.
type Invoker func(ctx context.Context, tool string, args map[string]any) map[string]any

func invoke(handlers Invoker, ctx context.Context, tool string, args map[string]any) map[string]any {
	if handlers == nil {
		return map[string]any{"ok": false, "error": "no invoker", "data": nil, "meta": map[string]any{}}
	}
	parsed := handlers(ctx, tool, args)
	if parsed == nil {
		return map[string]any{"ok": false, "error": "nil tool response", "data": nil, "meta": map[string]any{}}
	}
	return parsed
}

// waves keeps the legacy map-based signature for existing callers and tests.
func waves(ctx context.Context, calls []map[string]any, handlers Invoker) ([]map[string]any, map[string]map[string]any) {
	nodes := make([]router.CallNode, 0, len(calls))
	for _, c := range calls {
		nodes = append(nodes, router.CallNodeFromMap(c))
	}
	ordered, byID := wavesTyped(ctx, nodes, handlers)
	return callResultsToMaps(ordered), callResultsByIDToMaps(byID)
}

// wavesTyped executes a typed DAG wave-by-wave with dependency binding and
// short-circuiting on upstream failure/empty results.
func wavesTyped(ctx context.Context, calls []router.CallNode, handlers Invoker) ([]CallResult, map[string]CallResult) {
	pending := map[string]router.CallNode{}
	callOrder := map[string]int{}
	for _, c := range calls {
		if c.ID == "" {
			continue
		}
		if _, seen := callOrder[c.ID]; !seen {
			callOrder[c.ID] = len(callOrder)
		}
		pending[c.ID] = c
	}
	results := map[string]CallResult{}
	ordered := []CallResult{}

	for len(pending) > 0 {
		ready := []string{}
		for cid, c := range pending {
			if needsSatisfied(c.Needs, results) {
				ready = append(ready, cid)
			}
		}
		// Preserve the plan's call order so parallel waves produce deterministic
		// evidence/fact ordering instead of map/goroutine completion order.
		sort.Slice(ready, func(i, j int) bool { return callOrder[ready[i]] < callOrder[ready[j]] })
		if len(ready) == 0 {
			stuck := make([]string, 0, len(pending))
			for cid := range pending {
				stuck = append(stuck, cid)
			}
			sort.Slice(stuck, func(i, j int) bool { return callOrder[stuck[i]] < callOrder[stuck[j]] })
			for _, cid := range stuck {
				c := pending[cid]
				row := CallResult{
					ID: cid, Tool: c.Tool, Args: c.Args, OK: false,
					Error: "unsatisfied needs", Data: nil, Meta: map[string]any{},
				}
				results[cid] = row
				ordered = append(ordered, row)
			}
			break
		}

		type pair struct {
			cid string
			row CallResult
		}
		ch := make(chan pair, len(ready))
		var wg sync.WaitGroup
		for _, cid := range ready {
			wg.Add(1)
			go func(cid string) {
				defer wg.Done()
				c := pending[cid]
				args := c.Args
				if args == nil {
					args = map[string]any{}
				}
				outcome := bindArgsChecked(args, c.Needs, results)
				if outcome.SkipReason != "" {
					row := CallResult{
						ID: cid, Tool: c.Tool, Args: outcome.Args, OK: false,
						Skipped: true, Error: outcome.SkipReason, Data: nil,
						Meta: map[string]any{
							"why":         outcome.SkipReason,
							"failed_need": outcome.FailedNeed,
						},
					}
					ch <- pair{cid: cid, row: row}
					return
				}
				bound := outcome.Args
				parsed := invoke(handlers, ctx, c.Tool, bound)
				meta, _ := parsed["meta"].(map[string]any)
				if meta == nil {
					meta = map[string]any{}
				}
				row := CallResult{
					ID: cid, Tool: c.Tool, Args: bound,
					OK: parsed["ok"] == true, Error: parsed["error"],
					Data: parsed["data"], Meta: meta,
					Augmented: c.Augmented, EvidenceWeight: c.EvidenceWeight,
				}
				ch <- pair{cid: cid, row: row}
			}(cid)
		}
		wg.Wait()
		close(ch)
		wave := map[string]CallResult{}
		for p := range ch {
			wave[p.cid] = p.row
		}
		for _, cid := range ready {
			row := wave[cid]
			results[cid] = row
			ordered = append(ordered, row)
			delete(pending, cid)
		}
	}
	return ordered, results
}

func needsSatisfied(needs []string, results map[string]CallResult) bool {
	for _, ns := range needs {
		if ns == "" {
			continue
		}
		if _, have := results[ns]; !have {
			return false
		}
	}
	return true
}

func callNodesToMaps(calls []router.CallNode) []map[string]any {
	out := make([]map[string]any, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.ToMap())
	}
	return out
}

// RunPlan executes a sc_route DAG (parity with Python worker.executor.run_plan).
func RunPlan(ctx context.Context, plan map[string]any, handlers Invoker) map[string]any {
	primary, _ := plan["primary"].(string)
	if primary == "" {
		primary = "other"
	}
	replanCount := 0
	switch v := plan["replan_count"].(type) {
	case float64:
		replanCount = int(v)
	case int:
		replanCount = v
	}
	question, _ := plan["question"].(string)
	calls := make([]router.CallNode, 0)
	for _, m := range anyx.Maps(plan["calls"]) {
		calls = append(calls, router.CallNodeFromMap(m))
	}

	callResults, byID := wavesTyped(ctx, calls, handlers)
	augmentedCalls := []router.CallNode{}
	for i := 0; i < 2; i++ {
		allCalls := callNodesToMaps(calls)
		allCalls = append(allCalls, callNodesToMaps(augmentedCalls)...)
		extra := MaybeAugment(allCalls, callResultsByIDToMaps(byID), primary, question)
		if len(extra) == 0 {
			break
		}
		extraNodes := make([]router.CallNode, 0, len(extra))
		for _, m := range extra {
			extraNodes = append(extraNodes, router.CallNodeFromMap(m))
		}
		augResults, augByID := wavesTyped(ctx, extraNodes, handlers)
		callResults = append(callResults, augResults...)
		for k, v := range augByID {
			byID[k] = v
		}
		augmentedCalls = append(augmentedCalls, extraNodes...)
	}

	evidence := []map[string]any{}
	strongEvidence := []map[string]any{}
	for _, r := range callResults {
		if !r.OK || !dataUseful(r.Data) {
			continue
		}
		item := map[string]any{
			"id": r.ID, "tool": r.Tool, "ok": r.OK,
			"data": r.Data, "meta": r.Meta,
		}
		if r.Augmented {
			item["augmented"] = true
		}
		if r.EvidenceWeight != nil {
			item["evidence_weight"] = *r.EvidenceWeight
		}
		evidence = append(evidence, item)
		if evidenceWeightTyped(r) > 0 {
			strongEvidence = append(strongEvidence, item)
		}
	}

	mismatch := CheckMismatchTyped(primary, callResults)
	empty := EvidenceIsEmpty(strongEvidence)
	strongMissing := StrongFamilyMissingTyped(primary, callResults)
	failed := CollectFailedCallsTyped(callResults)
	suggestReplan := ReplanSuggested(mismatch, replanCount, 1)
	suggestSlots := SlotRetrySuggested(empty, mismatch, replanCount, 1, strongMissing)
	aggMeta := AggregateCallMetaTyped(callResults)

	hint := ""
	if suggestReplan {
		hint = "证据类型与意图明显不符，请改 primary/slots 后重跑（仅一次）"
	} else if suggestSlots {
		hint = "主内容工具无匹配或证据为空，请改 slots/检索词（英文或标准译名）后重跑；勿把开荒/赚钱等口语当 rank_keyword"
	} else if notes, ok := plan["notes"].(string); ok {
		hint = notes
	}

	slots := plan["slots"]
	if slots == nil {
		slots = map[string]any{}
	}
	path, _ := plan["path"].(string)
	if path == "" {
		path = "mcp_only"
	}
	notes, _ := plan["notes"].(string)

	return map[string]any{
		"ok":                    true,
		"primary":               primary,
		"slots":                 slots,
		"question":              question,
		"path":                  path,
		"notes":                 notes,
		"replan_count":          replanCount,
		"evidence":              evidence,
		"call_results":          callResultsToMaps(callResults),
		"augmented_calls":       callNodesToMaps(augmentedCalls),
		"mismatch":              mismatch,
		"replan_suggested":      suggestReplan,
		"evidence_empty":        empty,
		"strong_family_missing": strongMissing,
		"failed_calls":          failed,
		"slot_retry_suggested":  suggestSlots,
		"reasoning_hint":        hint,
		"meta":                  aggMeta,
	}
}

// AggregateCallMetaTyped preserves per-call freshness into a worker-level
// summary from typed call results.
func AggregateCallMetaTyped(callResults []CallResult) map[string]any {
	out := map[string]any{
		"stale":         false,
		"sources":       []any{},
		"game_versions": []any{},
		"stale_sources": []any{},
	}
	versions := map[string]struct{}{}
	staleSeen := map[string]struct{}{}
	stale := false
	var asOf any
	for _, r := range callResults {
		if r.Skipped {
			continue
		}
		meta := r.Meta
		if meta == nil {
			continue
		}
		if meta["stale"] == true {
			stale = true
			label := r.Tool
			if src := anyx.String(meta["source"]); src != "" {
				label = src
			}
			if label == "" {
				label = "unknown"
			}
			if _, seen := staleSeen[label]; !seen {
				staleSeen[label] = struct{}{}
				out["stale_sources"] = append(out["stale_sources"].([]any), label)
			}
		}
		if asOf == nil {
			if v, ok := meta["as_of"]; ok && v != nil && v != "" {
				asOf = v
			}
		}
		if gv, ok := meta["game_version"]; ok && gv != nil && gv != "" {
			key := anyx.String(gv)
			if _, seen := versions[key]; !seen {
				versions[key] = struct{}{}
				out["game_versions"] = append(out["game_versions"].([]any), gv)
			}
		}
		if r.Tool != "" {
			out["sources"] = append(out["sources"].([]any), r.Tool)
		}
	}
	out["stale"] = stale
	if asOf != nil {
		out["as_of"] = asOf
	}
	return out
}

// AggregateCallMeta preserves per-call freshness into a worker-level summary.
func AggregateCallMeta(callResults []map[string]any) map[string]any {
	return AggregateCallMetaTyped(callResultsFromMaps(callResults))
}
