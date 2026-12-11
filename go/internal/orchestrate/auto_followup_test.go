package orchestrate

import (
	"database/sql"
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func TestAutoFollowupInlinesDictionaryFactsAndDocs(t *testing.T) {
	db := testfixture.New(t)
	st := &State{
		Question: "Anvil Carrack 是什么",
		Primary:  "other",
		Status:   StatusCompleted,
		Slots:    map[string]any{"query": "Anvil Carrack"},
		Meta:     map[string]any{},
		Evidence: []map[string]any{{
			"id": "r1", "tool": "sc_resolve_name", "ok": true,
			"data": []map[string]any{{
				"kind": "dictionary_term", "canonical_name": "Anvil Carrack",
				"display_zh": "卡拉克", "kind_hint": "ship",
			}},
		}},
	}
	autoFollowup(db, st)
	if !hasEvidenceTool(st, "sc_entity_facts") {
		t.Fatalf("missing auto sc_entity_facts evidence: %+v", st.Evidence)
	}
	if !hasEvidenceTool(st, "sc_search_docs") {
		t.Fatalf("missing auto sc_search_docs evidence: %+v", st.Evidence)
	}
	if len(st.FollowupNotes) == 0 {
		t.Fatal("auto follow-up notes missing")
	}
	rep := buildAudit(db, st)
	if rep == nil {
		t.Fatal("audit is nil")
	}
	if len(rep.NextCalls) != 0 {
		t.Fatalf("dictionary term must not emit next_calls: %+v", rep.NextCalls)
	}
}

func TestAutoFollowupSuppressesRelaxedFilterNextCall(t *testing.T) {
	db := testfixture.New(t)
	st := &State{
		Question:           "Nyx 有哪些交易终端",
		Primary:            "other",
		Status:             StatusPartial,
		Slots:              map[string]any{"location_type": "terminal"},
		RelaxedConstraints: []string{"system"},
		FallbackNotes:      []string{"filter_relaxation system"},
		Meta:               map[string]any{},
	}
	autoFollowup(db, st)
	rep := buildAudit(db, st)
	if rep == nil {
		t.Fatal("audit is nil")
	}
	if len(rep.NextCalls) != 0 {
		t.Fatalf("relaxed filter must not emit next_calls: %+v", rep.NextCalls)
	}
	if rep.VerificationOK {
		t.Fatal("verification_ok must stay false after relaxation")
	}
	if len(rep.FilterAudit.RelaxedOrDropped) == 0 {
		t.Fatalf("relaxed_or_dropped missing: %+v", rep.FilterAudit)
	}
}

func TestAutoFollowupExpandsLocationScope(t *testing.T) {
	db := testfixture.New(t)
	parentID := seedLocationDirectory(t, db)
	t.Run("parent", func(t *testing.T) {
		st := locationScopeState("Area 18 TDD")
		autoFollowup(db, st)
		if !st.ScopeExpanded || st.Meta["scope_expanded"] != "parent" {
			t.Fatalf("scope=%v meta=%v", st.ScopeExpanded, st.Meta)
		}
		rows := scopeExpandedRows(st)
		if len(rows) == 0 {
			t.Fatalf("missing expanded sc_locations evidence: %+v", st.Evidence)
		}
		if got := anyxString(rows[0]["canonical_name"]); got != "Stanton" {
			t.Fatalf("parent row=%q want Stanton", got)
		}
	})
	t.Run("children", func(t *testing.T) {
		st := locationScopeState("Stanton")
		autoFollowup(db, st)
		if !st.ScopeExpanded || st.Meta["scope_expanded"] != "children" {
			t.Fatalf("scope=%v meta=%v", st.ScopeExpanded, st.Meta)
		}
		rows := scopeExpandedRows(st)
		if len(rows) == 0 {
			t.Fatalf("missing child rows: %+v", st.Evidence)
		}
		found := false
		for _, row := range rows {
			if anyxString(row["canonical_name"]) == "Area 18 TDD" {
				found = true
			}
		}
		if !found {
			t.Fatalf("children=%v want Area 18 TDD (parent=%d)", rows, parentID)
		}
	})
}

func TestAutoFollowupSkipsNonEmptyLocationScope(t *testing.T) {
	db := testfixture.New(t)
	seedLocationDirectory(t, db)
	st := locationScopeState("Area 18 TDD")
	st.Evidence = append(st.Evidence, map[string]any{
		"id": "m1", "tool": "sc_list_missions", "ok": true,
		"data": []map[string]any{{"title": "Ship Heist"}},
	})
	if st.ScopeExpanded {
		t.Fatal("unexpected initial state")
	}
	autoFollowup(db, st)
	if st.ScopeExpanded {
		t.Fatalf("scope expanded despite direct results: %+v", st.Evidence)
	}
}

func locationScopeState(anchor string) *State {
	return &State{
		Question: "Checkmate 周围能接到什么任务",
		Primary:  "mission_money",
		Status:   StatusCompleted,
		Slots:    map[string]any{"terminal": anchor},
		Meta:     map[string]any{},
		Route: &query.RouteDecision{
			QueryShape: query.ShapeAttributeFilter,
			EntitiesByKind: map[string][]map[string]any{
				"terminal": {{"canonical_name": anchor, "kind": "terminal"}},
			},
		},
		Evidence: []map[string]any{{"id": "m0", "tool": "sc_list_missions", "ok": true, "data": []map[string]any{}}},
	}
}

func scopeExpandedRows(st *State) []map[string]any {
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != "sc_locations" {
			continue
		}
		meta, _ := ev["meta"].(map[string]any)
		if meta == nil || meta["scope_expanded"] == nil {
			continue
		}
		return anyxMaps(ev["data"])
	}
	return nil
}

func anyxMaps(v any) []map[string]any {
	switch t := v.(type) {
	case []map[string]any:
		return t
	case []any:
		out := make([]map[string]any, 0, len(t))
		for _, item := range t {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func anyxString(v any) string {
	s, _ := v.(string)
	return s
}

// seedLocationDirectory creates a Stanton parent location and makes the fixture
// Area 18 TDD terminal its child.
func seedLocationDirectory(t *testing.T, db *sql.DB) int64 {
	t.Helper()
	var parentID int64
	if err := db.QueryRow(`SELECT id FROM entities WHERE kind = 'location' AND canonical_name = 'Stanton'`).Scan(&parentID); err != nil {
		res, err := db.Exec(`
			INSERT INTO entities (kind, canonical_name, display_zh, game_version, updated_at)
			VALUES ('location', 'Stanton', '斯坦顿', ?, datetime('now'))`, testfixture.FreshUEXVersion)
		if err != nil {
			t.Fatalf("insert Stanton: %v", err)
		}
		parentID, err = res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`
		INSERT OR REPLACE INTO location_directory
		  (entity_id, entity_kind, canonical_name, zh_name, location_type, system, parent_location_id)
		VALUES (?, 'location', 'Stanton', '斯坦顿', 'System', 'Stanton', NULL)`, parentID); err != nil {
		t.Fatalf("seed parent directory: %v", err)
	}
	var terminalID int64
	if err := db.QueryRow(`SELECT id FROM entities WHERE canonical_name = 'Area 18 TDD'`).Scan(&terminalID); err != nil {
		t.Fatalf("terminal: %v", err)
	}
	if _, err := db.Exec(`
		INSERT OR REPLACE INTO location_directory
		  (entity_id, entity_kind, canonical_name, zh_name, location_type, system, parent_location_id)
		VALUES (?, 'terminal', 'Area 18 TDD', '18区', 'LandingZone', 'Stanton', ?)`, terminalID, parentID); err != nil {
		t.Fatalf("seed terminal directory: %v", err)
	}
	return parentID
}
