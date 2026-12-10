package orchestrate

import (
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func classifyTestState(question string) *State {
	return &State{
		Question: question,
		Slots:    map[string]any{},
		Meta:     map[string]any{},
	}
}

func TestClassifyZeroEntityFilterUsesEnrichedDecision(t *testing.T) {
	db := testfixture.New(t)
	st := classifyTestState("100 SCU 以上且游戏内能买到的运输船")
	next, decision, err := classify(db, st)
	if err != nil {
		t.Fatal(err)
	}
	if next != PhaseRoute || decision != "route_worker" {
		t.Fatalf("next=%s decision=%s", next, decision)
	}
	if st.Primary != "ship_stats" || st.Bypass {
		t.Fatalf("primary=%s bypass=%v", st.Primary, st.Bypass)
	}
	if got := st.Slots["kind"]; got != "ship" {
		t.Fatalf("slots.kind=%v", got)
	}
	if got := st.Slots["query_shape"]; got != "AttributeFilter" {
		t.Fatalf("slots.query_shape=%v", got)
	}
	if got := st.Slots["min_cargo_scu"]; got != 100.0 {
		t.Fatalf("slots.min_cargo_scu=%v", got)
	}
	if st.Route == nil || st.Route.QueryShape != query.ShapeAttributeFilter {
		t.Fatalf("route shape=%v", st.Route)
	}
}

func TestClassifyRelationTraversalUsesEnrichedDecision(t *testing.T) {
	db := testfixture.New(t)
	st := classifyTestState("Gold 可以用来制造哪些蓝图")
	next, decision, err := classify(db, st)
	if err != nil {
		t.Fatal(err)
	}
	if next != PhaseRoute || decision != "route_worker" {
		t.Fatalf("next=%s decision=%s", next, decision)
	}
	if st.Primary != "blueprint" || st.Bypass {
		t.Fatalf("primary=%s bypass=%v", st.Primary, st.Bypass)
	}
	if got := st.Slots["rel_type"]; got != "blueprint_requires" {
		t.Fatalf("slots.rel_type=%v", got)
	}
	if got := st.Slots["direction"]; got != "inbound" {
		t.Fatalf("slots.direction=%v", got)
	}
	if st.Route == nil || st.Route.QueryShape != query.ShapeRelationTraversal {
		t.Fatalf("route shape=%v", st.Route)
	}
}

func TestClassifyGenericShipQuestionKeepsAnswerBypass(t *testing.T) {
	db := testfixture.New(t)
	st := classifyTestState("采矿船货舱多大")
	next, decision, err := classify(db, st)
	if err != nil {
		t.Fatal(err)
	}
	if next != PhaseAnswer || decision != "bypass_answer" {
		t.Fatalf("next=%s decision=%s", next, decision)
	}
	if st.Primary != "other" || !st.Bypass {
		t.Fatalf("generic ship question classification changed: primary=%s bypass=%v", st.Primary, st.Bypass)
	}
	if st.Route == nil || st.Route.QueryShape != query.ShapeEntityLookup {
		t.Fatalf("route decision missing: %+v", st.Route)
	}
}

func TestClassifyCompositePriceUsesFullDecision(t *testing.T) {
	db := testfixture.New(t)
	st := classifyTestState("黄金在 Area18 什么价")
	next, decision, err := classify(db, st)
	if err != nil {
		t.Fatal(err)
	}
	if next != PhaseRoute || decision != "route_worker" {
		t.Fatalf("next=%s decision=%s", next, decision)
	}
	if st.Primary != "trade" || st.Bypass {
		t.Fatalf("full decision not applied: primary=%s bypass=%v", st.Primary, st.Bypass)
	}
	if st.Route == nil || st.Route.QueryShape != query.ShapeCompositeChain {
		t.Fatalf("route shape=%v", st.Route)
	}
	if got := st.Slots["commodity"]; got != "Gold" {
		t.Fatalf("slots.commodity=%v", got)
	}
	if got := st.Slots["terminal"]; got != "Area 18 TDD" {
		t.Fatalf("slots.terminal=%v", got)
	}
	if got := st.Slots["query_shape"]; got != "CompositeChain" {
		t.Fatalf("slots.query_shape=%v", got)
	}
}

func TestClassifyDictionaryDoesNotStuffShipSlots(t *testing.T) {
	db := testfixture.New(t)
	if _, err := db.Exec(`
		INSERT INTO loc_dictionary (ini_key, kind_hint, en_name, zh_name)
		VALUES ('test:blaster', 'item', 'Test Blaster', '测试爆能枪')
	`); err != nil {
		t.Fatal(err)
	}
	st := classifyTestState("测试爆能枪是什么")
	next, decision, err := classify(db, st)
	if err != nil {
		t.Fatal(err)
	}
	if next != PhaseRoute || decision != "route_worker" {
		t.Fatalf("next=%s decision=%s", next, decision)
	}
	if st.Primary != "other" || st.Bypass {
		t.Fatalf("primary=%s bypass=%v", st.Primary, st.Bypass)
	}
	for _, kind := range []string{"ship", "blueprint", "item"} {
		if _, ok := st.Slots[kind]; ok {
			t.Fatalf("dictionary term set slots[%s]=%v", kind, st.Slots[kind])
		}
	}
	if got := st.Slots["query"]; got != "Test Blaster" {
		t.Fatalf("dictionary query slot=%v want Test Blaster", got)
	}
	if st.Route == nil || st.Route.QueryShape != query.ShapeDictionaryOrGuide {
		t.Fatalf("route shape=%v", st.Route)
	}
	if len(st.Route.EntitiesByKind["dictionary_term"]) != 1 {
		t.Fatalf("dictionary bucket=%v", st.Route.EntitiesByKind["dictionary_term"])
	}
}
