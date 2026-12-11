package mcp

import (
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/orchestrate"
)

var noisyEvidenceKeys = map[string]struct{}{
	"id":                {},
	"entity_id":         {},
	"wiki_url":          {},
	"description_zh":    {},
	"body":              {},
	"raw":               {},
	"ingest_run_id":     {},
	"location_id":       {},
	"buy_shop_count":    {},
	"foci":              {},
	"size":              {},
	"career":            {},
	"price_reported_at": {},
	"price_source":      {},
	"matched_alias":     {},
	"created_at":        {},
	"updated_at":        {},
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
	if len(res.AnswerBlocks.Facts) > 0 && len(res.AnswerDraft) > 160 {
		head := strings.TrimSpace(res.AnswerBlocks.Headline)
		if head == "" {
			head = "本地结构化结果"
		}
		return fmt.Sprintf("%s（详见 answer_blocks.facts 共 %d 项）", head, len(res.AnswerBlocks.Facts))
	}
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
			entry["data"] = slimValue(data, 0)
		}
		out = append(out, entry)
	}
	return out
}

func slimValue(v any, depth int) any {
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
			out = append(out, slimMap(t[i], depth+1))
		}
		return out
	case []any:
		n := len(t)
		if n > briefEvidenceMaxRows {
			n = briefEvidenceMaxRows
		}
		out := make([]any, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, slimValue(t[i], depth+1))
		}
		return out
	case map[string]any:
		return slimMap(t, depth+1)
	default:
		return v
	}
}

func slimMap(in map[string]any, depth int) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if _, drop := noisyEvidenceKeys[k]; drop {
			continue
		}
		if v == nil || v == "" {
			continue
		}
		out[k] = slimValue(v, depth)
	}
	return out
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
