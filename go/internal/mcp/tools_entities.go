package mcp

import (
	"context"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/query"
)

func registerEntityFactsTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_entity_facts",
		Description: "High-cohesion point lookup for a ship, item, blueprint, faction, mission, commodity, or location: returns core attributes, in-game buy price/shops, matched private TIPS.md, canonical English name, and coverage/external hints.",
		InputSchema: inputSchemaWithEnums[EntityFactsIn](map[string][]string{
			"kind":   enumEntityKinds,
			"detail": enumDetails,
		}),
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input EntityFactsIn) (*mcp.CallToolResult, map[string]any, error) {
		if d.db == nil {
			return d.requireDB()
		}
		detail := input.Detail
		if detail == "" {
			detail = "compact"
		}
		target := input.NameOrID
		var ambiguous []string
		var resolved []map[string]any
		var err error
		if input.Kind != "" {
			resolved, err = query.ResolveNameByKinds(d.db, input.NameOrID, []string{input.Kind})
		} else {
			resolved, err = query.ResolveName(d.db, input.NameOrID)
		}
		if err == nil && len(resolved) > 0 {
			if name, _ := resolved[0]["canonical_name"].(string); name != "" && resolved[0]["kind"] != "dictionary_term" {
				target = name
			}
			ambiguous = collectAmbiguousCandidates(resolved)
		}

		data, err := query.EntityFacts(d.db, target, detail)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if data == nil {
			meta := applyCoverage(d.db, map[string]any{}, CoverageOpts{
				Coverage:            coverageMissing,
				Domains:             []string{input.Kind},
				SearchTerm:          input.NameOrID,
				GapNote:             "本地知识库未收录该实体",
				AmbiguousCandidates: ambiguous,
			})
			return d.envResult(noMatchWithMeta(fmt.Sprintf("entity not found: %q", input.NameOrID), map[string]any{}, meta), false)
		}
		ent, _ := data["entity"].(map[string]any)
		canonical, _ := ent["canonical_name"].(string)
		displayZH, _ := ent["display_zh"].(string)
		kind, _ := ent["kind"].(string)
		if tips := query.MatchUserTips(input.NameOrID, []string{canonical, displayZH}, 2); len(tips) > 0 {
			data["tips"] = tips
		}

		meta := map[string]any{
			"game_version": ent["game_version"],
		}
		meta = query.AttachFreshness(d.db, meta)
		factsSlice, _ := data["facts"].([]map[string]any)
		pricesMap, _ := data["prices"].(map[string]any)
		live, _ := meta["as_of"].(string)
		if staleFields := query.CollectStaleFields(live, factsSlice, pricesMap, time.Now().UTC()); len(staleFields) > 0 {
			meta["stale_fields"] = staleFields
		}
		cov := coverageComplete
		gapNote := ""
		if kind == "item" {
			cov = coveragePartial
			gapNote = "本地装备/组件属性仅部分收录，建议结合外部配装站核对"
		}
		meta = applyCoverage(d.db, meta, CoverageOpts{
			Coverage:            cov,
			Domains:             []string{kind},
			SearchTerm:          canonical,
			GapNote:             gapNote,
			AmbiguousCandidates: ambiguous,
		})
		return d.envResult(okEnv(slimPayload(data), meta), false)
	})
}

func collectAmbiguousCandidates(rows []map[string]any) []string {
	if len(rows) < 2 {
		return nil
	}
	firstName, _ := rows[0]["canonical_name"].(string)
	firstKind, _ := rows[0]["kind"].(string)
	out := []string{}
	seen := map[string]bool{firstName + "|" + firstKind: true}
	for _, r := range rows[1:] {
		name, _ := r["canonical_name"].(string)
		kind, _ := r["kind"].(string)
		if name == "" || kind == "dictionary_term" || seen[name+"|"+kind] {
			continue
		}
		seen[name+"|"+kind] = true
		out = append(out, fmt.Sprintf("%s (%s)", name, kind))
		if len(out) >= 3 {
			break
		}
	}
	return out
}
