package mcp

import (
	"github.com/frankxiong/sc-search/internal/orchestrate"
)

var noisyEvidenceKeys = map[string]struct{}{
	"id":                {},
	"entity_id":         {},
	"body":              {},
	"raw":               {},
	"ingest_run_id":     {},
	"location_id":       {},
	"price_reported_at": {},
	"price_source":      {},
	"matched_alias":     {},
	"created_at":        {},
	"updated_at":        {},
}

// exemptEvidenceKeys are only dropped when the primary's whitelist does not
// claim them. v0.1.5 removed them unconditionally, which silently lost the
// ship's size/career/foci and the dictionary description/wiki link.
var exemptEvidenceKeys = map[string]bool{
	"size": true, "size_zh": true, "career": true, "career_zh": true,
	"foci": true, "buy_shop_count": true, "description_zh": true, "wiki_url": true,
}

const briefEvidenceMaxRows = 8

func buildAskBody(res orchestrate.AskResult, detail, trace string) map[string]any {
	if detail != "brief" {
		body := map[string]any{
			"ok":            res.OK,
			"status":        res.Status,
			"primary":       res.Primary,
			"slots":         res.Slots,
			"path":          res.Path,
			"answer_draft":  res.AnswerDraft,
			"answer_blocks": res.AnswerBlocks,
			"evidence":      res.Evidence,
			"meta":          res.Meta,
			"browser":       res.Browser,
			"follow_ups":    res.FollowUps,
			"trace":         res.Trace,
		}
		if res.Audit != nil {
			body["audit"] = res.Audit
		}
		if res.Error != nil {
			body["error"] = res.Error
		}
		return body
	}

	body := map[string]any{
		"ok":            res.OK,
		"status":        res.Status,
		"primary":       res.Primary,
		"path":          res.Path,
		"answer_blocks": res.AnswerBlocks,
	}
	if len(res.Slots) > 0 {
		body["slots"] = res.Slots
	}
	if draft := compactDraft(res); draft != "" {
		body["answer_draft"] = draft
	}
	if ev := compactEvidence(res); len(ev) > 0 {
		body["evidence"] = ev
	}
	if len(res.Meta) > 0 {
		body["meta"] = res.Meta
	}
	if res.Browser.Needed {
		body["browser"] = res.Browser
	}
	if len(res.FollowUps) > 0 {
		body["follow_ups"] = res.FollowUps
	}
	if trace != "none" {
		body["trace"] = res.Trace
	}
	if res.Audit != nil {
		body["audit"] = compactAudit(res.Audit)
	}
	if res.Error != nil {
		body["error"] = res.Error
	}
	return body
}

func compactDraft(res orchestrate.AskResult) string {
	if res.Status == orchestrate.StatusNotFact {
		return ""
	}
	// Keep the projector draft: replacing it with a headline pointer dropped
	// tail sections (blueprint materials, later mission variants) that only
	// exist in the draft text.
	return res.AnswerDraft
}

// compactEvidence labels each evidence row with its internal worker node name
// (e.g. sc_resolve_name, sc_locations, sc_blueprint_chain). The tool field is a
// provenance label only; it does not require that tool to be exposed over MCP.
func compactEvidence(res orchestrate.AskResult) []map[string]any {
	if len(res.Evidence) == 0 {
		return nil
	}
	hasBound := res.Audit != nil && len(res.Audit.BoundEntities) > 0
	keep := evidenceKeepFor(res.Primary)
	out := make([]map[string]any, 0, len(res.Evidence))
	for _, ev := range res.Evidence {
		tool, _ := ev["tool"].(string)
		if hasBound && tool == "sc_resolve_name" {
			continue
		}
		entry := map[string]any{"tool": tool}
		if errVal, ok := ev["error"]; ok && errVal != nil && errVal != "" {
			entry["error"] = errVal
		}
		if data, ok := ev["data"]; ok && data != nil {
			entry["data"] = slimValue(data, 0, keep)
		}
		out = append(out, entry)
	}
	return out
}

func slimValue(v any, depth int, keep func(string) bool) any {
	if depth > 3 {
		return v
	}
	switch t := v.(type) {
	case []map[string]any:
		n := len(t)
		if n > briefEvidenceMaxRows {
			n = briefEvidenceMaxRows
		}
		out := make([]map[string]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, slimMap(t[i], depth+1, keep))
		}
		return out
	case []any:
		n := len(t)
		if n > briefEvidenceMaxRows {
			n = briefEvidenceMaxRows
		}
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, slimValue(t[i], depth+1, keep))
		}
		return out
	case map[string]any:
		return slimMap(t, depth+1, keep)
	default:
		return v
	}
}

func slimMap(in map[string]any, depth int, keep func(string) bool) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if _, drop := noisyEvidenceKeys[k]; drop {
			continue
		}
		if exemptEvidenceKeys[k] && (keep == nil || !keep(k)) {
			continue
		}
		if v == nil || v == "" {
			continue
		}
		if k == "description_zh" {
			if s, ok := v.(string); ok && len([]rune(s)) > 240 {
				v = string([]rune(s)[:240]) + "…"
			}
		}
		out[k] = slimValue(v, depth, keep)
	}
	return out
}

// evidenceKeepFor is the per-primary whitelist for exempt evidence keys.
func evidenceKeepFor(primary string) func(string) bool {
	switch primary {
	case "ship_stats", "ship_buy", "loadout", "mining":
		return func(k string) bool {
			switch k {
			case "size", "size_zh", "career", "career_zh", "foci", "buy_shop_count":
				return true
			}
			return false
		}
	case "lore_docs", "other", "dictionary_term":
		return func(k string) bool {
			return k == "description_zh" || k == "wiki_url"
		}
	}
	return func(string) bool { return false }
}

func compactAudit(a *orchestrate.AuditReport) map[string]any {
	out := map[string]any{
		"verification_ok": a.VerificationOK,
	}
	if len(a.BoundEntities) > 0 {
		out["bound_entities"] = a.BoundEntities
	}
	fa := a.FilterAudit
	if len(fa.RequestedConstraints) > 0 || len(fa.AppliedConstraints) > 0 || len(fa.RelaxedOrDropped) > 0 {
		out["filter_audit"] = fa
	}
	if len(a.ClaimGaps) > 0 {
		out["claim_gaps"] = a.ClaimGaps
	}
	fg := a.FreshnessGate
	if fg.Stale || fg.NeedsLiveVerify || len(fg.StaleSources) > 0 {
		out["freshness_gate"] = fg
	}
	if len(a.NextCalls) > 0 {
		out["next_calls"] = a.NextCalls
	}
	if len(a.VerifySources) > 0 {
		out["verify_sources"] = a.VerifySources
	}
	return out
}
