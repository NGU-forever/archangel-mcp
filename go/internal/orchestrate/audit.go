package orchestrate

import (
	"database/sql"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// AuditReport is the structured verification contract attached to sc_ask.
type AuditReport struct {
	BoundEntities  []EntityBindingAudit `json:"bound_entities,omitempty"`
	FilterAudit    FilterAudit          `json:"filter_audit"`
	ClaimGaps      []string             `json:"claim_gaps,omitempty"`
	FreshnessGate  FreshnessAudit       `json:"freshness_gate"`
	NextCalls      []NextCallHint       `json:"next_calls,omitempty"`
	VerifySources  []VerifySourceHint   `json:"verify_sources,omitempty"`
	VerificationOK bool                 `json:"verification_ok"`
}
type EntityBindingAudit struct {
	RawTerm             string   `json:"raw_term"`
	Kind                string   `json:"kind"`
	CanonicalName       string   `json:"canonical_name"`
	MatchSource         string   `json:"match_source"`
	AmbiguousCandidates []string `json:"ambiguous_candidates,omitempty"`
}
type FilterAudit struct {
	RequestedConstraints map[string]any `json:"requested_constraints,omitempty"`
	AppliedConstraints   map[string]any `json:"applied_constraints,omitempty"`
	RelaxedOrDropped     []string       `json:"relaxed_or_dropped,omitempty"`
	Reason               string         `json:"reason,omitempty"`
}
type FreshnessAudit struct {
	Stale           bool     `json:"stale"`
	GameVersion     string   `json:"game_version,omitempty"`
	StaleSources    []string `json:"stale_sources,omitempty"`
	NeedsLiveVerify bool     `json:"needs_live_verify"`
}
type NextCallHint struct {
	Tool   string         `json:"tool"`
	Args   map[string]any `json:"args,omitempty"`
	Reason string         `json:"reason"`
}
type VerifySourceHint struct {
	SiteName   string `json:"site_name"`
	URL        string `json:"url"`
	SearchTerm string `json:"search_term,omitempty"`
	Note       string `json:"note,omitempty"`
}

var liveVerifyPrimaries = map[string]struct{}{
	"trade": {}, "trade_route": {}, "ship_buy": {}, "blueprint": {},
	"crafting": {}, "event_guide": {}, "loadout": {}, "mining": {},
}
var verifyDomains = map[string]string{
	"trade": "trade", "trade_route": "trade", "mission_rep": "mission",
	"mission_money": "mission", "event_guide": "mission", "blueprint": "blueprint",
	"crafting": "blueprint", "loadout": "loadout", "mining": "mining",
	"ship_stats": "ship", "ship_buy": "ship", "dictionary_term": "wiki",
}
var kindSlotKeys = map[string]string{
	"ship": "ship", "commodity": "commodity", "faction": "faction", "item": "item",
	"blueprint": "blueprint", "terminal": "terminal", "location": "location",
	"mission": "mission", "dictionary_term": "query",
}

// buildAudit assembles the report after PhasePresent; nil for not_fact.
func buildAudit(db *sql.DB, st *State) *AuditReport {
	if st == nil || st.Status == StatusNotFact {
		return nil
	}
	rep := &AuditReport{
		BoundEntities: buildBoundEntities(st),
		FilterAudit:   buildFilterAudit(st),
		ClaimGaps:     buildClaimGaps(st),
		FreshnessGate: buildFreshnessAudit(st),
	}
	rep.NextCalls = buildNextCalls(st, rep)
	if rep.FreshnessGate.NeedsLiveVerify || len(rep.ClaimGaps) > 0 {
		rep.VerifySources = buildVerifySources(db, st)
	}
	rep.VerificationOK = len(rep.FilterAudit.RelaxedOrDropped) == 0 &&
		len(rep.ClaimGaps) == 0 && !hasAmbiguousCandidates(rep.BoundEntities) &&
		!rep.FreshnessGate.NeedsLiveVerify
	return rep
}
func recordRequestedConstraints(st *State) {
	out := map[string]any{}
	for _, key := range filterConstraintKeys {
		if st.Route != nil {
			if v, ok := st.Route.Constraints[key]; ok {
				out[key] = v
			}
		}
		if slotPresent(st.Slots, key) {
			out[key] = st.Slots[key]
		}
	}
	st.RequestedConstraints = out
}

// relaxNote records a dropped slot and returns the legacy warning text.
func relaxNote(st *State, kind, slot string, old any) string {
	if st != nil {
		st.RelaxedConstraints = append(st.RelaxedConstraints, slot)
		st.FallbackNotes = append(st.FallbackNotes, kind+" "+slot)
	}
	switch kind {
	case "filter_relaxation":
		return "filter_relaxed: 本地无命中，已放宽 " + slot + " 过滤（原值 " + formatAny(old) + "）后重试一次。"
	case "terminal_location_fallback":
		return "terminal_prices_fallback: 地点 " + formatAny(old) + " 未命中终端报价，改为地点列表查询后重试一次。"
	case "narrow_resolve_fallback":
		return "resolve_fallback: 蓝图窄查询未命中，改用更宽的 item/dictionary 解析后重试一次。"
	default:
		return kind + ": " + slot
	}
}
func buildBoundEntities(st *State) []EntityBindingAudit {
	if st == nil {
		return nil
	}
	out := []EntityBindingAudit{}
	seen := map[string]bool{}
	// Explicit fast-track/session-focus bindings win over inferred resolve
	// evidence so match_source stays transparent to the host.
	if st.FocusBinding != nil {
		addBinding(&out, seen, *st.FocusBinding)
	}
	for _, binding := range st.ExtraBindings {
		addBinding(&out, seen, binding)
	}
	rawTerms := resolveRawTerms(st)
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != "sc_resolve_name" {
			continue
		}
		rows := anyx.Maps(ev["data"])
		if len(rows) == 0 {
			continue
		}
		first := rows[0]
		canonical := asString(first["canonical_name"])
		if canonical == "" {
			continue
		}
		raw := rawTerms[asString(ev["id"])]
		if raw == "" {
			raw = anyx.First(asString(first["matched_alias"]), canonical)
		}
		matchSource := asString(first["match_source"])
		if matchSource == "" {
			matchSource = "sc_resolve_name"
		}
		addBinding(&out, seen, EntityBindingAudit{
			RawTerm: raw, Kind: asString(first["kind"]), CanonicalName: canonical,
			MatchSource: matchSource, AmbiguousCandidates: candidateNames(rows),
		})
	}
	if st.Route != nil {
		kinds := make([]string, 0, len(st.Route.EntitiesByKind))
		for kind := range st.Route.EntitiesByKind {
			kinds = append(kinds, kind)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			rows := st.Route.EntitiesByKind[kind]
			if len(rows) == 0 {
				continue
			}
			first := rows[0]
			canonical := asString(first["canonical_name"])
			if canonical == "" {
				continue
			}
			source := asString(first["match_source"])
			if source == "" {
				source = "route.entities_by_kind"
			}
			addBinding(&out, seen, EntityBindingAudit{
				RawTerm: anyx.First(asString(first["zh"]), canonical), Kind: kind,
				CanonicalName: canonical, MatchSource: source,
				AmbiguousCandidates: candidateNames(rows),
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		if out[i].RawTerm != out[j].RawTerm {
			return out[i].RawTerm < out[j].RawTerm
		}
		return out[i].CanonicalName < out[j].CanonicalName
	})
	return out
}
func addBinding(out *[]EntityBindingAudit, seen map[string]bool, b EntityBindingAudit) {
	key := b.Kind + "\x00" + b.CanonicalName
	if seen[key] {
		return
	}
	seen[key] = true
	*out = append(*out, b)
}
func resolveRawTerms(st *State) map[string]string {
	out := map[string]string{}
	for _, row := range anyx.Maps(st.Worker["call_results"]) {
		if asString(row["tool"]) != "sc_resolve_name" {
			continue
		}
		if text := asString(anyx.StringMap(row["args"])["text"]); text != "" {
			out[asString(row["id"])] = text
		}
	}
	return out
}
func candidateNames(rows []map[string]any) []string {
	if len(rows) < 2 {
		return nil
	}
	out := []string{}
	for _, row := range rows {
		name := asString(row["canonical_name"])
		if name == "" {
			continue
		}
		if kind := asString(row["kind"]); kind != "" {
			name = name + " (" + kind + ")"
		}
		out = append(out, name)
	}
	sort.Strings(out)
	if len(out) > 3 {
		out = out[:3]
	}
	return out
}
func buildFilterAudit(st *State) FilterAudit {
	fa := FilterAudit{RequestedConstraints: map[string]any{}, AppliedConstraints: map[string]any{}}
	for k, v := range st.RequestedConstraints {
		fa.RequestedConstraints[k] = v
	}
	for _, key := range filterConstraintKeys {
		if slotPresent(st.Slots, key) {
			fa.AppliedConstraints[key] = st.Slots[key]
		}
	}
	fa.RelaxedOrDropped = sortedUnique(st.RelaxedConstraints)
	fa.Reason = strings.Join(sortedUnique(st.FallbackNotes), "; ")
	return fa
}
func buildFreshnessAudit(st *State) FreshnessAudit {
	fa := FreshnessAudit{}
	fa.Stale = anyx.Bool(st.Meta["stale"])
	fa.GameVersion = anyx.First(asString(st.Meta["as_of"]), asString(st.Meta["game_version"]), st.Blocks.Version)
	fa.StaleSources = sortedUnique(anyx.Strings(st.Meta["stale_sources"]))
	_, risky := liveVerifyPrimaries[st.Primary]
	fa.NeedsLiveVerify = risky && (fa.Stale || st.Primary == "loadout" || st.Primary == "mining")
	return fa
}
func buildClaimGaps(st *State) []string {
	gaps := append([]string{}, st.Missing...)
	gaps = append(gaps, st.Blocks.Missing...)
	if hasDictionaryTerm(st) {
		gaps = append(gaps, "dictionary_term: 仅命中本地化词典，静态属性（血量/伤害/价格等）未入库")
	}
	gaps = append(gaps, priceClaimGaps(st)...)
	gaps = append(gaps, blueprintCostClaimGaps(st)...)
	return sortedUnique(gaps)
}

func blueprintCostClaimGaps(st *State) []string {
	data := anyx.StringMap(evidenceDataByTool(st, "sc_blueprint_chain"))
	cost := anyx.StringMap(data["cost_summary"])
	if len(cost) == 0 {
		return nil
	}
	out := []string{}
	names := anyx.Strings(cost["unpriced_materials"])
	for _, name := range names {
		out = append(out, "blueprint material "+name+": 缺买价，未计入 estimated_min_cost")
	}
	if len(names) == 0 && anyx.Bool(cost["has_missing_price"]) {
		out = append(out, "blueprint material: 缺买价，未计入 estimated_min_cost")
	}
	return out
}
func hasDictionaryTerm(st *State) bool {
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != "sc_resolve_name" {
			continue
		}
		for _, row := range anyx.Maps(ev["data"]) {
			if asString(row["kind"]) == "dictionary_term" {
				return true
			}
		}
	}
	return st.Route != nil && len(st.Route.EntitiesByKind["dictionary_term"]) > 0
}
func priceClaimGaps(st *State) []string {
	if st.Primary != "trade" && st.Primary != "trade_route" {
		return nil
	}
	if st.Operator != nil {
		// A deterministic trade-plan result already carries its own gaps.
		return nil
	}
	commodity := anyx.First(asString(st.Slots["commodity"]), englishSearchTerm(st))
	if commodity == "" {
		return nil
	}
	rows := []map[string]any{}
	for _, ev := range st.Evidence {
		switch asString(ev["tool"]) {
		case "sc_best_prices", "sc_terminal_prices":
			rows = append(rows, anyx.Maps(ev["data"])...)
		}
	}
	if len(rows) == 0 {
		return []string{"commodity " + commodity + ": 本地无买卖报价"}
	}
	for _, row := range rows {
		if anyx.Float(row["price"]) > 0 {
			return nil
		}
	}
	return []string{"commodity " + commodity + ": 本地报价缺失或为 0"}
}

func sortedUnique(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
