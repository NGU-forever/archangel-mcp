package query_test

import (
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
)

func TestRouteClassifyZeroEntityShipFilter(t *testing.T) {
	db := planDB(t)
	d, err := query.RouteClassify(db, "100 SCU 以上且游戏内能买到的运输船", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.QueryShape != query.ShapeAttributeFilter {
		t.Fatalf("shape=%s want AttributeFilter", d.QueryShape)
	}
	if d.Primary != "ship_stats" {
		t.Fatalf("primary=%s want ship_stats", d.Primary)
	}
	if d.Bypass {
		t.Fatal("AttributeFilter must not bypass to sc_answer")
	}
	if got := d.Slots["kind"]; got != "ship" {
		t.Fatalf("slots.kind=%v want ship", got)
	}
	if got := d.Slots["query_shape"]; got != "AttributeFilter" {
		t.Fatalf("slots.query_shape=%v", got)
	}
	if got := d.Slots["min_cargo_scu"]; got != 100.0 {
		t.Fatalf("slots.min_cargo_scu=%v", got)
	}
	if got := d.Slots["buyable_only"]; got != true {
		t.Fatalf("slots.buyable_only=%v", got)
	}
	if got := d.Slots["career"]; got != "Cargo" {
		t.Fatalf("slots.career=%v", got)
	}
	if len(d.EntitiesByKind["ship"]) != 0 {
		t.Fatalf("unexpected ship entities: %v", bucketNames(d.EntitiesByKind["ship"]))
	}
}

func TestRouteClassifyLocationTerminalListing(t *testing.T) {
	db := planDB(t)
	d, err := query.RouteClassify(db, "Stanton 有哪些交易终端", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.QueryShape != query.ShapeAttributeFilter {
		t.Fatalf("shape=%s want AttributeFilter", d.QueryShape)
	}
	if d.Primary != "other" {
		t.Fatalf("primary=%s want other", d.Primary)
	}
	if d.Bypass {
		t.Fatal("location listing must not bypass")
	}
	if got := d.Slots["kind"]; got != "location" {
		t.Fatalf("slots.kind=%v want location", got)
	}
	if got := d.Slots["location_type"]; got != "terminal" {
		t.Fatalf("slots.location_type=%v", got)
	}
	if got := d.Slots["system"]; got != "stanton" {
		t.Fatalf("slots.system=%v", got)
	}
}

func TestRouteClassifyMaterialToBlueprintInbound(t *testing.T) {
	db := planDB(t)
	d, err := query.RouteClassify(db, "Gold 可以用来制造哪些蓝图", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.QueryShape != query.ShapeRelationTraversal {
		t.Fatalf("shape=%s want RelationTraversal", d.QueryShape)
	}
	if d.Primary != "blueprint" {
		t.Fatalf("primary=%s want blueprint", d.Primary)
	}
	if d.Bypass {
		t.Fatal("inbound relation must not bypass")
	}
	if !d.RelCue.Active || d.RelCue.RelType != "blueprint_requires" || d.RelCue.Direction != "inbound" {
		t.Fatalf("cue=%+v", d.RelCue)
	}
	if got := d.Slots["rel_type"]; got != "blueprint_requires" {
		t.Fatalf("slots.rel_type=%v", got)
	}
	if got := d.Slots["direction"]; got != "inbound" {
		t.Fatalf("slots.direction=%v", got)
	}
	if got := d.Slots["entity"]; got != "Gold" {
		t.Fatalf("slots.entity=%v", got)
	}
	if got := d.Slots["kind"]; got != "blueprint" {
		t.Fatalf("slots.kind=%v", got)
	}
}

func TestRouteClassifyLocationToMissionInbound(t *testing.T) {
	db := planDB(t)
	d, err := query.RouteClassify(db, "Checkmate 周围能接到什么任务", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.QueryShape != query.ShapeRelationTraversal {
		t.Fatalf("shape=%s want RelationTraversal", d.QueryShape)
	}
	if d.Primary != "mission_money" {
		t.Fatalf("primary=%s want mission_money", d.Primary)
	}
	if d.Bypass {
		t.Fatal("location mission relation must not bypass")
	}
	if got := d.Slots["rel_type"]; got != "mission_location" {
		t.Fatalf("slots.rel_type=%v", got)
	}
	if got := d.Slots["direction"]; got != "inbound" {
		t.Fatalf("slots.direction=%v", got)
	}
	if got := d.Slots["entity"]; got != "Checkmate" {
		t.Fatalf("slots.entity=%v", got)
	}
	if got := d.Slots["location"]; got != "Checkmate" {
		t.Fatalf("slots.location=%v", got)
	}
}

func TestRouteClassifyCompositePriceCrossQuery(t *testing.T) {
	db := planDB(t)
	d, err := query.RouteClassify(db, "黄金在 Area18 什么价", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.QueryShape != query.ShapeCompositeChain {
		t.Fatalf("shape=%s want CompositeChain", d.QueryShape)
	}
	if d.Primary != "trade" {
		t.Fatalf("primary=%s want trade", d.Primary)
	}
	if got := d.Slots["commodity"]; got != "Gold" {
		t.Fatalf("slots.commodity=%v", got)
	}
	if got := d.Slots["terminal"]; got != "Area 18 TDD" {
		t.Fatalf("slots.terminal=%v", got)
	}
	// Phase 2 snapshot compatibility: Ask still uses the legacy empty slots and
	// bypass for this fixture question; the enriched values live in Slots.
	if len(d.CompatSlots) != 0 || !d.CompatBypass {
		t.Fatalf("compat slots/bypass changed: slots=%v bypass=%v", d.CompatSlots, d.CompatBypass)
	}
	if d.Bypass {
		t.Fatal("ideal CompositeChain decision should not bypass")
	}
}

func TestRouteClassifyDictionaryFallback(t *testing.T) {
	db := planDB(t)
	if _, err := db.Exec(`
		INSERT INTO loc_dictionary (ini_key, kind_hint, en_name, zh_name)
		VALUES ('test:blaster', 'item', 'Test Blaster', '测试爆能枪')
	`); err != nil {
		t.Fatal(err)
	}
	d, err := query.RouteClassify(db, "测试爆能枪是什么", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.QueryShape != query.ShapeDictionaryOrGuide {
		t.Fatalf("shape=%s want DictionaryOrGuide", d.QueryShape)
	}
	if d.Primary != "other" {
		t.Fatalf("primary=%s want other", d.Primary)
	}
	if len(d.EntitiesByKind["dictionary_term"]) != 1 {
		t.Fatalf("dictionary bucket=%v", bucketNames(d.EntitiesByKind["dictionary_term"]))
	}
	for _, kind := range []string{"ship", "blueprint", "item"} {
		if len(d.EntitiesByKind[kind]) != 0 {
			t.Fatalf("dictionary term leaked into %s: %v", kind, bucketNames(d.EntitiesByKind[kind]))
		}
		if _, ok := d.Slots[kind]; ok {
			t.Fatalf("dictionary term set slots[%s]=%v", kind, d.Slots[kind])
		}
	}
}

func TestRouteClassifyAntiRegression(t *testing.T) {
	db := planDB(t)
	cases := []struct {
		question string
		primary  string
		shape    query.QueryShape
	}{
		// No ship entity resolves and "采矿" is a career word, so there is no
		// ship facts target; the answer path stays the generic fallback.
		{"采矿船货舱多大", "other", query.ShapeEntityLookup},
		{"视差步枪是什么", "other", query.ShapeEntityLookup},
		{"Carrack 载货量和厂家？", "ship_stats", query.ShapeEntityLookup},
	}
	for _, c := range cases {
		d, err := query.RouteClassify(db, c.question, "", nil)
		if err != nil {
			t.Fatalf("%q: %v", c.question, err)
		}
		if d.Primary != c.primary {
			t.Errorf("%q primary=%s want %s", c.question, d.Primary, c.primary)
		}
		if d.QueryShape != c.shape {
			t.Errorf("%q shape=%s want %s", c.question, d.QueryShape, c.shape)
		}
	}
}

func TestRouteClassifyExplicitPrimaryPreservesMetaSlots(t *testing.T) {
	db := planDB(t)
	d, err := query.RouteClassify(db, "Carrack 货舱", "ship_stats", map[string]any{
		"ship":          "Anvil Carrack",
		"query_shape":   "EntityLookup",
		"kind":          "ship",
		"min_cargo_scu": 100.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	if d.Primary != "ship_stats" || d.CompatPrimary != "ship_stats" {
		t.Fatalf("primary=%s compat=%s", d.Primary, d.CompatPrimary)
	}
	if got := d.Slots["query_shape"]; got != "EntityLookup" {
		t.Fatalf("query_shape slot stripped: %v", got)
	}
	if got := d.Slots["kind"]; got != "ship" {
		t.Fatalf("kind slot stripped: %v", got)
	}
	if got := d.Slots["min_cargo_scu"]; got != 100.0 {
		t.Fatalf("min_cargo_scu slot stripped: %v", got)
	}
}

func TestRouteClassifyLocationScopeIsAttributeFilter(t *testing.T) {
	db := planDB(t)
	cases := []struct {
		question string
		primary  string
		kind     string
	}{
		// "Stanton" may resolve into the location bucket on the live DB; the
		// question is still a terminal listing, not an entity lookup.
		{"Stanton 有哪些交易终端", "other", "location"},
		// A location/terminal pair is listing scope, not CompositeChain.
		{"Area18 有哪些地点和交易终端", "other", "location"},
		// The ship constraint must win over the resolved Stanton location scope.
		{"Stanton 货舱 100 SCU 以上的船", "ship_stats", "ship"},
	}
	for _, c := range cases {
		d, err := query.RouteClassify(db, c.question, "", nil)
		if err != nil {
			t.Fatalf("%q: %v", c.question, err)
		}
		if d.QueryShape != query.ShapeAttributeFilter {
			t.Errorf("%q shape=%s want AttributeFilter", c.question, d.QueryShape)
		}
		if d.Primary != c.primary {
			t.Errorf("%q primary=%s want %s", c.question, d.Primary, c.primary)
		}
		if got := d.Slots["kind"]; got != c.kind {
			t.Errorf("%q slots.kind=%v want %s", c.question, got, c.kind)
		}
		if d.Bypass {
			t.Errorf("%q must not bypass", c.question)
		}
	}
	mixed, err := query.RouteClassify(db, "Area18 有哪些地点和交易终端", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mixed.Slots["location_type"]; ok {
		t.Fatalf("mixed listing must not pin location_type: %v", mixed.Slots)
	}
}

func TestRouteClassifyDictionarySetsQuerySlot(t *testing.T) {
	db := planDB(t)
	if _, err := db.Exec(`
		INSERT INTO loc_dictionary (ini_key, kind_hint, en_name, zh_name)
		VALUES ('test:blaster', 'item', 'Test Blaster', '测试爆能枪')
	`); err != nil {
		t.Fatal(err)
	}
	d, err := query.RouteClassify(db, "测试爆能枪是什么", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.QueryShape != query.ShapeDictionaryOrGuide {
		t.Fatalf("shape=%s", d.QueryShape)
	}
	if d.Bypass {
		t.Fatal("DictionaryOrGuide must reach the resolve/docs DAG")
	}
	if got := d.Slots["query"]; got != "Test Blaster" {
		t.Fatalf("slots.query=%v want Test Blaster", got)
	}
	for _, kind := range []string{"ship", "blueprint", "item"} {
		if _, ok := d.Slots[kind]; ok {
			t.Fatalf("dictionary term leaked into slots[%s]=%v", kind, d.Slots[kind])
		}
	}
}
