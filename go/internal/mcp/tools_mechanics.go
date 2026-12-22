package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/mechanics"
	"github.com/frankxiong/sc-search/internal/query"
)

func registerMechanicsTool(server *mcp.Server, d serverDeps) {
	mcp.AddTool(server, &mcp.Tool{
		Name: "sc_mechanics",
		Description: "Retrieve declarative Star Citizen game-mechanics causal cards (mining/quality, blueprints/crafting, trading, missions/reputation, loadout, ship buying/progression, salvage/medical, Pyro/crime), matched private TIPS.md, and personalized external site hints. " +
			"Call whenever a question involves cross-system gameplay logic, unlock prerequisites (e.g. blueprint -> contract -> reputation -> location), or short open-ended/under-specified asks (\"best ship to buy\", \"how to make money\", \"how to farm X\", \"worth buying?\").",
		InputSchema: inputSchemaWithEnums[MechanicsIn](map[string][]string{
			"topic": mechanicsTopicEnums(),
		}),
		Annotations: readOnlyToolAnnotations(),
	}, func(ctx context.Context, req *mcp.CallToolRequest, input MechanicsIn) (*mcp.CallToolResult, map[string]any, error) {
		sqlDB, release := d.acquireDB()
		defer release()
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
		if input.IncludeDocs && sqlDB != nil && tipQuery != "" {
			if docs, err := query.SearchDocs(sqlDB, tipQuery, 3); err == nil && len(docs) > 0 {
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
		gapNote := ""
		if sqlDB != nil {
			if live, err := query.LiveGameVersion(sqlDB); err == nil && live != "" {
				baseMeta["as_of"] = live
				if liveMaj, okL := query.MajorVersion(live); okL && len(cards) > 0 {
					var staleCards []string
					for _, c := range cards {
						if cardMaj, okC := query.MajorVersion(c.Version); okC && cardMaj < liveMaj {
							staleCards = append(staleCards, fmt.Sprintf("%s (%s)", c.Topic, c.Version))
						}
					}
					if len(staleCards) > 0 {
						baseMeta["stale_cards"] = staleCards
						if cov == coverageComplete {
							cov = coverageSnapshotStale
						}
						gapNote = fmt.Sprintf("部分机制卡基于旧主版本（%s），当前游戏为 %s，核心机制可能已变动", strings.Join(staleCards, ", "), live)
					}
				}
			}
		}
		meta := applyCoverage(sqlDB, baseMeta, CoverageOpts{
			Coverage:   cov,
			Domains:    domains,
			SearchTerm: tipQuery,
			GapNote:    gapNote,
		})
		// Mechanics cards explicitly reference external domains for live details;
		// always surface personalized external_hints when domains are declared.
		if _, hasHints := meta["external_hints"]; !hasHints && len(domains) > 0 {
			if hints := resolveExternalHints(sqlDB, domains, tipQuery, 3); len(hints) > 0 {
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
