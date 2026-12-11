package orchestrate

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/frankxiong/sc-search/internal/memory"
	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

// TestAuditFilterRelaxation covers a multi-constraint filter that only returns
// rows after the retry policy drops a slot.
func TestAuditFilterRelaxation(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{
		Question: "Nyx 有哪些交易终端", TraceLevel: "full",
	})
	if res.Audit == nil {
		t.Fatal("audit is nil for a fact answer")
	}
	fa := res.Audit.FilterAudit
	if !containsStr(fa.RelaxedOrDropped, "system") {
		t.Fatalf("relaxed_or_dropped=%v want system", fa.RelaxedOrDropped)
	}
	if _, ok := fa.RequestedConstraints["system"]; !ok {
		t.Fatalf("requested_constraints missing system: %v", fa.RequestedConstraints)
	}
	if _, ok := fa.AppliedConstraints["system"]; ok {
		t.Fatalf("applied_constraints still has system: %v", fa.AppliedConstraints)
	}
	if fa.Reason == "" {
		t.Fatal("filter audit reason is empty")
	}
	if res.Audit.VerificationOK {
		t.Fatal("verification_ok must be false after a filter relaxation")
	}
	if !hasNextCall(res.Audit.NextCalls, "sc_filter_entities") {
		t.Fatalf("next_calls=%+v want sc_filter_entities", res.Audit.NextCalls)
	}
}

// TestAuditAmbiguousCandidates covers a resolve that returns several plausible
// entities for one raw term.
func TestAuditAmbiguousCandidates(t *testing.T) {
	conn := testfixture.New(t)
	st := &State{
		Question: "流星是哪艘船",
		Primary:  "ship_stats",
		Status:   StatusCompleted,
		Slots:    map[string]any{"ship": "流星"},
		Meta:     map[string]any{"as_of": "4.10.3"},
		Evidence: []map[string]any{{
			"id": "r1", "tool": "sc_resolve_name", "ok": true,
			"data": []map[string]any{
				{"canonical_name": "RSI Meteor", "kind": "ship", "matched_alias": "流星"},
				{"canonical_name": "Anvil Carrack", "kind": "ship", "matched_alias": "卡拉克"},
			},
		}},
	}
	rep := buildAudit(conn, st)
	if rep == nil {
		t.Fatal("audit is nil")
	}
	if len(rep.BoundEntities) == 0 || len(rep.BoundEntities[0].AmbiguousCandidates) == 0 {
		t.Fatalf("bound_entities=%+v want ambiguous candidates", rep.BoundEntities)
	}
	if rep.BoundEntities[0].RawTerm != "流星" {
		t.Fatalf("raw_term=%q want 流星", rep.BoundEntities[0].RawTerm)
	}
	if rep.VerificationOK {
		t.Fatal("verification_ok must be false for ambiguous bindings")
	}
	if !hasNextCall(rep.NextCalls, "sc_ask") {
		t.Fatalf("next_calls=%+v want sc_ask retry", rep.NextCalls)
	}
}

// TestAskAuditTagsUserAliasMatchSource checks the full Ask pipeline, not just
// the audit projection: a private alias must bind the ship and be tagged.
func TestAskAuditTagsUserAliasMatchSource(t *testing.T) {
	conn := testfixture.New(t)
	path := filepath.Join(t.TempDir(), "user_aliases.json")
	if err := os.WriteFile(path, []byte(`[{"alias":"大北极星","target":"Anvil Carrack","kind":"ship","lang":"zh"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SC_SEARCH_USER_ALIASES", path)
	memory.ResetUserAliasesCache()
	t.Cleanup(memory.ResetUserAliasesCache)

	res := NewEngine(conn).Ask(context.Background(), AskInput{
		Question: "大北极星货舱多大", TraceLevel: "full",
	})
	if res.Audit == nil {
		t.Fatalf("audit is nil: ok=%v status=%s", res.OK, res.Status)
	}
	found := false
	for _, binding := range res.Audit.BoundEntities {
		if binding.CanonicalName != "Anvil Carrack" {
			continue
		}
		found = true
		if binding.MatchSource != "user_alias" {
			t.Fatalf("binding=%+v want match_source=user_alias evidence=%+v slots=%+v", binding, res.Evidence, res.Slots)
		}
	}
	if !found {
		t.Fatalf("bound_entities=%+v missing Anvil Carrack (primary=%s status=%s path=%s slots=%+v evidence=%+v draft=%s)",
			res.Audit.BoundEntities, res.Primary, res.Status, res.Path, res.Slots, res.Evidence, res.AnswerDraft)
	}
}

// TestAuditPreservesUserAliasMatchSource keeps the private-memory binding
// provenance visible to hosts instead of rewriting it to sc_resolve_name.
func TestAuditPreservesUserAliasMatchSource(t *testing.T) {
	conn := testfixture.New(t)
	st := &State{
		Question: "大北极星货舱多大",
		Primary:  "ship_stats",
		Status:   StatusCompleted,
		Slots:    map[string]any{"ship": "大北极星"},
		Meta:     map[string]any{"as_of": "4.10.3"},
		Evidence: []map[string]any{{
			"id": "r1", "tool": "sc_resolve_name", "ok": true,
			"data": []map[string]any{{
				"canonical_name": "Anvil Carrack", "kind": "ship",
				"matched_alias": "大北极星", "match_source": "user_alias",
			}},
		}},
	}
	rep := buildAudit(conn, st)
	if len(rep.BoundEntities) == 0 {
		t.Fatal("bound_entities is empty")
	}
	if rep.BoundEntities[0].MatchSource != "user_alias" {
		t.Fatalf("match_source=%q want user_alias", rep.BoundEntities[0].MatchSource)
	}
}

// TestAuditStaleTradeNeedsLiveVerify covers a stale price snapshot: the gate is
// open and verify_sources carries the English canonical search term.
func TestAuditStaleTradeNeedsLiveVerify(t *testing.T) {
	query.SetGuidesRoot(testfixture.Root(t))
	conn := testfixture.NewWithOptions(t, testfixture.Options{UEXGameVersion: testfixture.StaleUEXVersion})
	if _, err := conn.Exec(`
		INSERT INTO verify_sources (domain, site_name, url, usage_note, requires_live_check, priority)
		VALUES ('trade', 'UEX Corp', 'https://uexcorp.space', 'live commodity prices', 1, 10)
	`); err != nil {
		t.Fatalf("seed verify_sources: %v", err)
	}
	eng := NewEngine(conn)
	res := eng.Ask(context.Background(), AskInput{Question: "黄金哪里卖最贵"})
	if res.Audit == nil {
		t.Fatal("audit is nil for a stale price answer")
	}
	fg := res.Audit.FreshnessGate
	if !fg.Stale {
		t.Fatalf("freshness_gate=%+v want stale=true", fg)
	}
	if !fg.NeedsLiveVerify {
		t.Fatalf("freshness_gate=%+v want needs_live_verify=true", fg)
	}
	if len(fg.StaleSources) == 0 {
		t.Fatalf("freshness_gate=%+v want stale_sources", fg)
	}
	if len(res.Audit.VerifySources) == 0 {
		t.Fatalf("verify_sources empty, gaps=%v", res.Audit.ClaimGaps)
	}
	for _, src := range res.Audit.VerifySources {
		if src.SearchTerm != "Gold" {
			t.Fatalf("verify_sources search_term=%q want Gold", src.SearchTerm)
		}
	}
	if res.Audit.VerificationOK {
		t.Fatal("verification_ok must be false when live verification is needed")
	}
}

// TestAuditLoadoutNeedsLiveVerify covers the non-stale loadout gate and its
// English canonical search term.
func TestAuditLoadoutNeedsLiveVerify(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "流星改装方案"})
	if res.Audit == nil {
		t.Fatal("audit is nil for a loadout answer")
	}
	if !res.Audit.FreshnessGate.NeedsLiveVerify {
		t.Fatalf("freshness_gate=%+v want needs_live_verify=true", res.Audit.FreshnessGate)
	}
	if len(res.Audit.VerifySources) == 0 {
		t.Fatalf("verify_sources empty, gaps=%v", res.Audit.ClaimGaps)
	}
	for _, src := range res.Audit.VerifySources {
		if src.SearchTerm != "RSI Meteor" {
			t.Fatalf("verify_sources search_term=%q want RSI Meteor", src.SearchTerm)
		}
	}
}

// TestAuditNilForNotFact covers chitchat: no audit noise at all.
func TestAuditNilForNotFact(t *testing.T) {
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "你好"})
	if res.Status != StatusNotFact {
		t.Fatalf("status=%s want %s", res.Status, StatusNotFact)
	}
	if res.Audit != nil {
		t.Fatalf("audit=%+v want nil for not_fact", res.Audit)
	}
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"audit"`)) {
		t.Fatalf("not_fact JSON must omit audit: %s", raw)
	}
}

// TestAuditDeterministicOrder locks the audit output across repeated runs with
// the same input.
func TestAuditDeterministicOrder(t *testing.T) {
	eng := testEngine(t)
	first := eng.Ask(context.Background(), AskInput{Question: "Nyx 有哪些交易终端"}).Audit
	second := eng.Ask(context.Background(), AskInput{Question: "Nyx 有哪些交易终端"}).Audit
	a, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatalf("audit is not deterministic:\nfirst:  %s\nsecond: %s", a, b)
	}
}

func hasNextCall(hints []NextCallHint, tool string) bool {
	for _, h := range hints {
		if h.Tool == tool {
			return true
		}
	}
	return false
}

// TestAuditNextCallsStayWithinOrthogonalTools locks the hard invariant that
// audit.next_calls only recommends tools exposed by the default 5-tool MCP
// surface. Covered samples: ambiguous binding, relaxed location filter, and a
// partial answer with a location slot.
func TestAuditNextCallsStayWithinOrthogonalTools(t *testing.T) {
	whitelist := map[string]bool{
		"sc_ask":             true,
		"sc_entity_facts":    true,
		"sc_filter_entities": true,
		"sc_best_prices":     true,
		"sc_query_relations": true,
	}
	conn := testfixture.New(t)
	samples := []struct {
		name string
		st   *State
	}{
		{
			name: "ambiguous_binding",
			st: &State{
				Question: "流星是哪艘船",
				Primary:  "ship_stats",
				Status:   StatusCompleted,
				Slots:    map[string]any{"ship": "流星"},
				Evidence: []map[string]any{{
					"id": "r1", "tool": "sc_resolve_name", "ok": true,
					"data": []map[string]any{
						{"canonical_name": "RSI Meteor", "kind": "ship", "matched_alias": "流星"},
						{"canonical_name": "Anvil Carrack", "kind": "ship", "matched_alias": "卡拉克"},
					},
				}},
			},
		},
		{
			name: "relaxed_location_filter",
			st: &State{
				Question:           "Nyx 有哪些交易终端",
				Primary:            "other",
				Status:             StatusPartial,
				Slots:              map[string]any{"location": "Nyx"},
				RelaxedConstraints: []string{"system"},
			},
		},
		{
			name: "partial_location_slot",
			st: &State{
				Question: "Nyx 哪里能接任务",
				Primary:  "other",
				Status:   StatusPartial,
				Slots:    map[string]any{"location": "Nyx"},
			},
		},
	}
	for _, sample := range samples {
		sample := sample
		t.Run(sample.name, func(t *testing.T) {
			rep := buildAudit(conn, sample.st)
			if rep == nil {
				t.Fatal("audit is nil")
			}
			if len(rep.NextCalls) == 0 {
				t.Fatalf("next_calls empty for %s", sample.name)
			}
			for _, hint := range rep.NextCalls {
				if !whitelist[hint.Tool] {
					t.Fatalf("next_calls tool %q is outside the orthogonal whitelist: %+v", hint.Tool, rep.NextCalls)
				}
			}
			if sample.name == "relaxed_location_filter" {
				if !hasNextCall(rep.NextCalls, "sc_filter_entities") {
					t.Fatalf("next_calls=%+v want sc_filter_entities", rep.NextCalls)
				}
				for _, hint := range rep.NextCalls {
					if hint.Tool == "sc_filter_entities" && hint.Args["kind"] != "location" {
						t.Fatalf("location next_call kind=%v, want location", hint.Args["kind"])
					}
				}
			}
		})
	}

	// End-to-end relaxed filter path from sc_ask.
	eng := testEngine(t)
	res := eng.Ask(context.Background(), AskInput{Question: "Nyx 有哪些交易终端", TraceLevel: "full"})
	if res.Audit == nil {
		t.Fatal("audit is nil for a fact answer")
	}
	if len(res.Audit.NextCalls) == 0 {
		t.Fatalf("next_calls empty: %+v", res.Audit)
	}
	for _, hint := range res.Audit.NextCalls {
		if !whitelist[hint.Tool] {
			t.Fatalf("next_calls tool %q is outside the orthogonal whitelist: %+v", hint.Tool, res.Audit.NextCalls)
		}
	}
}
