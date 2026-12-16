package mcp

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/mechanics"
	"github.com/frankxiong/sc-search/internal/query"
)

func registerMechanicsTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "sc_mechanics",
		Description: "Retrieve declarative Star Citizen game-mechanics causal cards (mining/quality, blueprints, trading, missions, loadout, salvage/medical), matched private TIPS.md, and personalized external site hints. Call on demand for complex multi-step planning; skip for simple single-entity lookups.",
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input MechanicsIn) (*mcp.CallToolResult, map[string]any, error) {
		limit := input.Limit
		if limit <= 0 {
			limit = 2
		}
		cards := mechanics.Search(input.Topic, input.Query, limit)
		data := map[string]any{
			"cards": cards,
		}

		tipQuery := strings.TrimSpace(input.Query)
		if tipQuery == "" {
			tipQuery = strings.TrimSpace(input.Topic)
		}
		if tipQuery != "" {
			if tips := query.MatchUserTips(tipQuery, nil, 3); len(tips) > 0 {
				data["tips"] = tips
			}
		}
		if input.IncludeDocs && d.db != nil && tipQuery != "" {
			if docs, err := query.SearchDocs(d.db, tipQuery, 3); err == nil && len(docs) > 0 {
				data["docs"] = slimPayload(docs)
			}
		}

		domains := collectCardDomains(cards)
		cov := coverageComplete
		if len(cards) == 0 {
			cov = coverageMissing
		} else if cards[0].LocalCoverage != "" {
			cov = cards[0].LocalCoverage
		}
		baseMeta := map[string]any{
			"count": len(cards),
		}
		if d.db != nil {
			if live, err := query.LiveGameVersion(d.db); err == nil && live != "" {
				baseMeta["as_of"] = live
			}
		}
		meta := applyCoverage(d.db, baseMeta, CoverageOpts{
			Coverage:   cov,
			Domains:    domains,
			SearchTerm: tipQuery,
		})
		// Mechanics cards explicitly reference external domains for live details;
		// always surface personalized external_hints when domains are declared.
		if _, hasHints := meta["external_hints"]; !hasHints && len(domains) > 0 {
			if hints := resolveExternalHints(d.db, domains, tipQuery, 3); len(hints) > 0 {
				meta["external_hints"] = hints
			}
		}
		return d.envResult(okEnv(data, meta), false)
	})
}

func collectCardDomains(cards []mechanics.Card) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, c := range cards {
		for _, dom := range c.ExternalDomains {
			d := strings.TrimSpace(dom)
			if d != "" && !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	return out
}
