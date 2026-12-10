package orchestrate

import (
	"database/sql"
	"strings"

	"github.com/frankxiong/sc-search/internal/query"
)

// classify runs the shared RouteClassify stage and applies the full stage-2
// decision to the state machine (Primary / Slots / Bypass). The Phase 2 Compat*
// shim is no longer consulted at runtime; it stays only for characterization
// comparisons in tests.
func classify(db *sql.DB, st *State) (Phase, string, error) {
	decision, err := query.RouteClassify(db, st.Question, st.Primary, st.Slots)
	if err != nil {
		return PhaseFailed, "query_plan_error", err
	}
	st.Route = &decision
	st.PlanIntent = decision.PlanIntent

	if decision.IsChitchat {
		st.Primary = "chitchat"
		st.Status = StatusNotFact
		st.Mode = "chitchat_bypass"
		st.Meta["intent"] = "chitchat"
		st.Meta["answer_hint"] = "非事实题（问候/感谢/闲聊/主观感受）：直接自然对话，不要引用本地库、不要提 sync。"
		return PhaseDone, "not_fact", nil
	}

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
