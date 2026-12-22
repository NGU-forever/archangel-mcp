package mcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/anyx"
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
		sqlDB, release := d.acquireDB()
		defer release()
		if sqlDB == nil {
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
			resolved, err = query.ResolveNameByKinds(sqlDB, input.NameOrID, []string{input.Kind})
		} else {
			resolved, err = query.ResolveName(sqlDB, input.NameOrID)
		}
		if err == nil && len(resolved) > 0 {
			if resolved[0]["kind"] != "dictionary_term" {
				if id := int64(anyx.Float(resolved[0]["id"])); id > 0 {
					target = strconv.FormatInt(id, 10)
				} else if name, _ := resolved[0]["canonical_name"].(string); name != "" {
					target = name
				}
			}
			ambiguous = collectAmbiguousCandidates(resolved)
		}

		data, err := query.EntityFacts(sqlDB, target, detail)
		if err != nil {
			return d.envResult(errEnv(err.Error()), true)
		}
		if data == nil {
			meta := applyCoverage(sqlDB, map[string]any{}, CoverageOpts{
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
		meta = query.AttachFreshness(sqlDB, meta)
		factsSlice, _ := data["facts"].([]map[string]any)
		pricesMap, _ := data["prices_summary"].(map[string]any)
		live, _ := meta["as_of"].(string)
		if staleFields := query.CollectStaleFields(live, factsSlice, pricesMap, time.Now().UTC()); len(staleFields) > 0 {
			meta["stale_fields"] = staleFields
		}
		cov, gapNote := classifyEntityCoverage(kind, factsSlice, pricesMap, meta)
		meta = applyCoverage(sqlDB, meta, CoverageOpts{
			Coverage:            cov,
			Domains:             []string{kind},
			SearchTerm:          canonical,
			GapNote:             gapNote,
			AmbiguousCandidates: ambiguous,
		})
		return d.envResult(okEnv(slimPayload(data), meta), false)
	})
}

func classifyEntityCoverage(kind string, facts []map[string]any, prices map[string]any, meta map[string]any) (string, string) {
	cov := coverageComplete
	var notes []string
	if kind == "item" && !hasFactKey(facts, "key_stats_json") {
		cov = coveragePartial
		notes = append(notes, "本地装备/组件属性仅部分收录，建议结合外部配装站核对")
	}
	if srcVers := query.CollectSourceVersions(facts, prices); query.HasVersionSkew(srcVers) {
		meta["source_versions"] = srcVers
		meta["version_skew"] = true
		if cov == coverageComplete {
			cov = coverageSnapshotStale
		}
		if skewNote := query.FormatVersionSkewNote(srcVers); skewNote != "" {
			notes = append(notes, skewNote)
		}
	}
	return cov, strings.Join(notes, "；")
}

func hasFactKey(facts []map[string]any, key string) bool {
	for _, f := range facts {
		if k, _ := f["key"].(string); k == key {
			if txt, _ := f["value_text"].(string); strings.TrimSpace(txt) != "" {
				return true
			}
		}
	}
	return false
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
