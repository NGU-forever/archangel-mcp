package orchestrate

import (
	"database/sql"
	"strings"

	"github.com/frankxiong/sc-search/internal/query"
)

// classify runs the shared RouteClassify stage and applies the full stage-2
// decision to the state machine (Primary / Slots / Bypass). The v0.2 dual-track
// fast path runs first; the Phase 2 Compat* shim is only kept for tests.
func classify(db *sql.DB, st *State) (Phase, string, error) {
	if next, handled, err := applyDualTrack(db, st); err != nil {
		return PhaseFailed, "dual_track_error", err
	} else if handled {
		recordRequestedConstraints(st)
		return next, "dual_track", nil
	}

	decision, err := query.RouteClassify(db, st.Question, st.Primary, st.Slots)
	if err != nil {
		return PhaseFailed, "query_plan_error", err
	}
	if decision.IsChitchat {
		st.Primary = "chitchat"
		st.Status = StatusNotFact
		st.Mode = "chitchat_bypass"
		st.Meta["intent"] = "chitchat"
		st.Meta["answer_hint"] = "非事实题（问候/感谢/闲聊/主观感受）：直接自然对话，不要引用本地库、不要提 sync。"
		return PhaseDone, "not_fact", nil
	}

	applyFocusFallback(st, &decision)
	st.Route = &decision
	st.PlanIntent = decision.PlanIntent
	st.Primary = decision.Primary
	st.Slots = cloneSlots(decision.Slots)
	st.Bypass = decision.Bypass
	recordRequestedConstraints(st)

	if st.Bypass {
		st.Mode = "answer_bypass"
		return PhaseAnswer, "bypass_answer", nil
	}
	st.Mode = "route_worker"
	return PhaseRoute, "route_worker", nil
}

// applyFocusFallback fills an entity-free pronoun follow-up from the session
// focus stack and records a transparent session_focus binding for audit.
func applyFocusFallback(st *State, decision *query.RouteDecision) {
	if st == nil || decision == nil || st.Focus == nil || len(st.InputEntities) > 0 {
		return
	}
	if decisionHasEntities(decision) {
		return
	}
	entry, ok := st.Focus.ResolvePronoun(st.Question)
	if !ok {
		return
	}
	if decision.EntitiesByKind == nil {
		decision.EntitiesByKind = map[string][]map[string]any{}
	}
	kind := entry.Kind
	if kind == "" {
		kind = "dictionary_term"
	}
	decision.EntitiesByKind[kind] = append(decision.EntitiesByKind[kind], map[string]any{
		"canonical_name": entry.CanonicalName,
		"display_zh":     entry.DisplayZh,
		"kind":           kind,
		"match_source":   "session_focus",
	})
	slot := kind
	if slot == "dictionary_term" {
		slot = "query"
	}
	if decision.Slots == nil {
		decision.Slots = map[string]any{}
	}
	decision.Slots[slot] = entry.CanonicalName
	decision.Primary = focusPrimary(entry.Kind, st.Question, decision.Primary)
	decision.Bypass = false
	if decision.QueryShape == "" {
		decision.QueryShape = query.ShapeEntityLookup
	}
	if st.Meta != nil {
		st.Meta["session_focus"] = true
	}
	st.FocusBinding = &EntityBindingAudit{
		RawTerm: st.Question, Kind: kind, CanonicalName: entry.CanonicalName,
		MatchSource: "session_focus",
	}
}

func decisionHasEntities(decision *query.RouteDecision) bool {
	for _, kind := range []string{
		"ship", "commodity", "terminal", "location", "faction",
		"blueprint", "item", "mission", "dictionary_term",
	} {
		if len(decision.EntitiesByKind[kind]) > 0 {
			return true
		}
	}
	return false
}

func focusPrimary(kind, question, current string) string {
	lower := strings.ToLower(question)
	priceCue := strings.Contains(lower, "多少钱") || strings.Contains(lower, "价格") ||
		strings.Contains(lower, "在哪买") || strings.Contains(lower, "哪买") || strings.Contains(lower, "price")
	switch kind {
	case "ship":
		if priceCue {
			return "ship_buy"
		}
		return "ship_stats"
	case "commodity":
		return "trade"
	case "faction":
		return "mission_money"
	case "blueprint":
		return "blueprint"
	case "item":
		return "other"
	case "terminal", "location":
		if priceCue {
			return "trade"
		}
		return "other"
	default:
		if current != "" {
			return current
		}
		return "other"
	}
}

func cloneSlots(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// asString trims surrounding whitespace, unlike anyx.String, so it stays
// package-local (call sites rely on the trimmed form for matching).
func asString(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}
