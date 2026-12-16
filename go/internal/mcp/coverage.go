package mcp

import (
	"database/sql"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/memory"
	"github.com/frankxiong/sc-search/internal/query"
)

const (
	coverageComplete      = "complete"
	coveragePartial       = "partial"
	coverageSnapshotStale = "snapshot_stale"
	coverageMissing       = "missing"
)

// ExternalHint tells the host LLM which trusted external site to consult when
// local data is partial, stale, or missing.
type ExternalHint struct {
	Site       string `json:"site"`
	URL        string `json:"url"`
	SearchTerm string `json:"search_term,omitempty"`
	Why        string `json:"why,omitempty"`
	SourceTier string `json:"source_tier,omitempty"`
}

// CoverageOpts describes the completeness of a tool result.
type CoverageOpts struct {
	Coverage            string
	Domains             []string
	SearchTerm          string
	GapNote             string
	AmbiguousCandidates []string
}

// applyCoverage attaches the v2 honest-boundary metadata to meta.
// When coverage is "complete" and there are no ambiguous candidates, it emits
// zero extra audit fields to save tokens.
func applyCoverage(db *sql.DB, meta map[string]any, opts CoverageOpts) map[string]any {
	if meta == nil {
		meta = map[string]any{}
	}
	cov := strings.TrimSpace(opts.Coverage)
	if cov == "" {
		cov = coverageComplete
	}
	if cov == coverageComplete && anyx.Bool(meta["stale"]) {
		cov = coverageSnapshotStale
	}
	meta["coverage"] = cov

	if len(opts.AmbiguousCandidates) > 0 {
		meta["ambiguous_candidates"] = opts.AmbiguousCandidates
	}
	if cov == coverageComplete {
		return meta
	}
	if note := strings.TrimSpace(opts.GapNote); note != "" {
		meta["gap_note"] = note
	}
	if hints := resolveExternalHints(db, opts.Domains, opts.SearchTerm, 3); len(hints) > 0 {
		meta["external_hints"] = hints
	}
	return meta
}

// resolveExternalHints merges the user's private SOURCES.md (highest priority)
// with the public verify_sources table / community_guides fallback.
func resolveExternalHints(db *sql.DB, domains []string, searchTerm string, limit int) []ExternalHint {
	if limit <= 0 {
		limit = 3
	}
	if len(domains) == 0 {
		domains = []string{"general"}
	}
	term := strings.TrimSpace(searchTerm)
	out := make([]ExternalHint, 0, limit)
	seen := map[string]bool{}

	// 1. User-private SOURCES.md takes precedence (exact domain before general).
	userSources := memory.LoadUserSources()
	for _, matchGeneral := range []bool{false, true} {
		for _, dom := range domains {
			norm := normalizeHintDomain(dom)
			for _, us := range userSources {
				if matchGeneral {
					if us.Domain != "general" {
						continue
					}
				} else if us.Domain != norm {
					continue
				}
				if seen[us.URL] {
					continue
				}
				seen[us.URL] = true
				out = append(out, ExternalHint{
					Site:       us.SiteName,
					URL:        us.URL,
					SearchTerm: term,
					Why:        us.UsageNote,
					SourceTier: "user",
				})
				if len(out) >= limit {
					return out
				}
			}
		}
	}

	// 2. Public verify_sources / community_guides fallback.
	if db == nil {
		return out
	}
	for _, dom := range domains {
		rows, err := query.VerifySourcesFor(db, dom, limit)
		if err != nil {
			continue
		}
		for _, row := range rows {
			u := strings.TrimSpace(row["url"])
			if u == "" || seen[u] {
				continue
			}
			seen[u] = true
			out = append(out, ExternalHint{
				Site:       strings.TrimSpace(row["site_name"]),
				URL:        u,
				SearchTerm: term,
				Why:        strings.TrimSpace(row["usage_note"]),
			})
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

func normalizeHintDomain(domain string) string {
	switch strings.ToLower(strings.TrimSpace(domain)) {
	case "trade", "trade_route", "prices", "commodity":
		return "trade"
	case "mission", "missions":
		return "mission"
	case "blueprint", "crafting", "blueprint_chain":
		return "blueprint"
	case "loadout", "ship_loadout":
		return "loadout"
	case "mining":
		return "mining"
	case "ship", "ships":
		return "ship"
	case "wiki":
		return "wiki"
	default:
		return "general"
	}
}
