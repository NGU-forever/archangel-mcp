package query_test

import (
	"testing"

	"github.com/frankxiong/sc-search/internal/query"
)

func TestExtractContextShipFilterConstraints(t *testing.T) {
	db := planDB(t)
	ctx, err := query.ExtractContext(db, "100 SCU 以上且游戏内能买到的运输船", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := ctx.Constraints["min_cargo_scu"]; got != 100.0 {
		t.Fatalf("min_cargo_scu=%v want 100", got)
	}
	if got := ctx.Constraints["buyable_only"]; got != true {
		t.Fatalf("buyable_only=%v want true", got)
	}
	if got := ctx.Constraints["career"]; got != "Cargo" {
		t.Fatalf("career=%v want Cargo", got)
	}
	if len(ctx.EntitiesByKind["ship"]) != 0 {
		t.Fatalf("zero-entity filter resolved ships: %v", bucketNames(ctx.EntitiesByKind["ship"]))
	}
}

func TestExtractContextLocationTerminalConstraints(t *testing.T) {
	db := planDB(t)
	ctx, err := query.ExtractContext(db, "Stanton 有哪些交易终端", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := ctx.Constraints["system"]; got != "stanton" {
		t.Fatalf("system=%v want stanton", got)
	}
	if got := ctx.Constraints["location_type"]; got != "terminal" {
		t.Fatalf("location_type=%v want terminal", got)
	}
}

func TestExtractContextBlueprintInboundRelation(t *testing.T) {
	db := planDB(t)
	ctx, err := query.ExtractContext(db, "Gold 可以用来制造哪些蓝图", "")
	if err != nil {
		t.Fatal(err)
	}
	if !containsEntity(ctx.EntitiesByKind["commodity"], "Gold") {
		t.Fatalf("commodity bucket missing Gold: %v", bucketNames(ctx.EntitiesByKind["commodity"]))
	}
	if len(ctx.EntitiesByKind["blueprint"]) != 0 {
		t.Fatalf("mineral must not be stuffed into blueprint bucket: %v", bucketNames(ctx.EntitiesByKind["blueprint"]))
	}
	if !ctx.RelCue.Active || ctx.RelCue.RelType != "blueprint_requires" ||
		ctx.RelCue.Direction != "inbound" || ctx.RelCue.EntityKey != "commodity" {
		t.Fatalf("unexpected relation cue: %+v", ctx.RelCue)
	}
}

func TestExtractContextMissionLocationRelation(t *testing.T) {
	db := planDB(t)
	ctx, err := query.ExtractContext(db, "Checkmate 周围能接到什么任务", "")
	if err != nil {
		t.Fatal(err)
	}
	if !containsEntity(ctx.EntitiesByKind["location"], "Checkmate") {
		t.Fatalf("location bucket missing Checkmate: %v", bucketNames(ctx.EntitiesByKind["location"]))
	}
	if !ctx.RelCue.Active || ctx.RelCue.RelType != "mission_location" ||
		ctx.RelCue.Direction != "inbound" {
		t.Fatalf("unexpected relation cue: %+v", ctx.RelCue)
	}
	if ctx.RelCue.EntityKey != "location" && ctx.RelCue.EntityKey != "terminal" {
		t.Fatalf("EntityKey=%q want location/terminal", ctx.RelCue.EntityKey)
	}
}

func TestExtractContextFactionSpawnRelation(t *testing.T) {
	db := planDB(t)
	ctx, err := query.ExtractContext(db, "Bit Zeros 赏金刷什么敌舰", "")
	if err != nil {
		t.Fatal(err)
	}
	if !containsEntity(ctx.EntitiesByKind["faction"], "Bit Zeros") {
		t.Fatalf("faction bucket missing Bit Zeros: %v", bucketNames(ctx.EntitiesByKind["faction"]))
	}
	if !ctx.RelCue.Active || ctx.RelCue.RelType != "mission_spawns_ship" ||
		ctx.RelCue.Direction != "outbound" || ctx.RelCue.EntityKey != "faction" {
		t.Fatalf("unexpected relation cue: %+v", ctx.RelCue)
	}
}

func TestExtractContextMultiEntityPrice(t *testing.T) {
	db := planDB(t)
	ctx, err := query.ExtractContext(db, "黄金在 Area18 什么价", "")
	if err != nil {
		t.Fatal(err)
	}
	if !containsEntity(ctx.EntitiesByKind["commodity"], "Gold") {
		t.Fatalf("commodity bucket missing Gold: %v", bucketNames(ctx.EntitiesByKind["commodity"]))
	}
	if !containsEntity(ctx.EntitiesByKind["terminal"], "Area 18 TDD") {
		t.Fatalf("terminal bucket missing Area 18 TDD: %v", bucketNames(ctx.EntitiesByKind["terminal"]))
	}
}

func TestExtractContextDictionaryFallback(t *testing.T) {
	db := planDB(t)
	if _, err := db.Exec(`
		INSERT INTO loc_dictionary (ini_key, kind_hint, en_name, zh_name)
		VALUES ('test:blaster', 'item', 'Test Blaster', '测试爆能枪')
	`); err != nil {
		t.Fatal(err)
	}
	ctx, err := query.ExtractContext(db, "测试爆能枪是什么", "")
	if err != nil {
		t.Fatal(err)
	}
	dict := ctx.EntitiesByKind["dictionary_term"]
	if len(dict) != 1 {
		t.Fatalf("dictionary_term bucket=%v", bucketNames(dict))
	}
	if dict[0]["canonical_name"] != "Test Blaster" {
		t.Fatalf("canonical_name=%v", dict[0]["canonical_name"])
	}
	if dict[0]["kind_hint"] != "item" || dict[0]["display_zh"] != "测试爆能枪" {
		t.Fatalf("dictionary details lost: %#v", dict[0])
	}
	for _, kind := range []string{"ship", "blueprint", "item", "commodity"} {
		if len(ctx.EntitiesByKind[kind]) != 0 {
			t.Fatalf("dictionary term leaked into %s bucket: %v", kind, bucketNames(ctx.EntitiesByKind[kind]))
		}
	}
}

func TestExtractContextConstraintUnits(t *testing.T) {
	db := planDB(t)
	cases := []struct {
		question string
		key      string
		want     any
	}{
		{"预算 300万以内的船", "max_price", 3e6},
		{"500w 以下", "max_price", 5e6},
		{"1m aUEC以内", "max_price", 1e6},
		{"耗时 5分钟以内", "max_craft_seconds", 300.0},
		{"300秒内", "max_craft_seconds", 300.0},
		{"十字军 100 SCU 以上", "manufacturer", "Crusader"},
		{"ANVL 100 SCU 以上", "manufacturer", "Anvil"},
		{"CNOU 的船有哪些", "manufacturer", "Consolidated Outland"},
		{"斯坦顿 有哪些空间站", "system", "stanton"},
		{"德雷克 运输船", "manufacturer", "Drake"},
		{"可共享任务", "can_be_shared", true},
		{"有蓝图奖励的任务", "has_blueprint_reward", true},
		{"货舱最大的船", "sort_by", "cargo_scu"},
		{"最便宜的蓝图", "sort_by", "min_buy_price"},
		{"奖励最高的任务", "sort_by", "reward_uec"},
		{"耗时最短的蓝图", "sort_by", "craft_time"},
		{"Test BP 蓝图配方", "wants_materials", true},
	}
	for _, c := range cases {
		ctx, err := query.ExtractContext(db, c.question, "")
		if err != nil {
			t.Fatalf("%q: %v", c.question, err)
		}
		if got := ctx.Constraints[c.key]; got != c.want {
			t.Errorf("%q constraint %s=%v want %v (all=%v)", c.question, c.key, got, c.want, ctx.Constraints)
		}
	}
}

func TestExtractContextFactQuestionIsNotChitchat(t *testing.T) {
	db := planDB(t)
	ctx, err := query.ExtractContext(db, "卡拉克货舱多大", "")
	if err != nil {
		t.Fatal(err)
	}
	if ctx.IsChitchat {
		t.Fatal("fact question marked as chitchat")
	}
}

func bucketNames(ents []map[string]any) []string {
	out := make([]string, 0, len(ents))
	for _, e := range ents {
		out = append(out, asTestString(e["canonical_name"]))
	}
	return out
}

func containsEntity(ents []map[string]any, want string) bool {
	for _, e := range ents {
		if asTestString(e["canonical_name"]) == want {
			return true
		}
	}
	return false
}

func asTestString(v any) string {
	s, _ := v.(string)
	return s
}

func TestExtractContextMixedLocationTerminalLeavesTypeUnset(t *testing.T) {
	db := planDB(t)
	for _, q := range []string{"Area18 有哪些地点和交易终端", "空间站和终端"} {
		ctx, err := query.ExtractContext(db, q, "")
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		if got, ok := ctx.Constraints["location_type"]; ok {
			t.Errorf("%q location_type=%v; want unset so sc_locations returns both kinds", q, got)
		}
	}
}

func TestExtractContextLocationScopeConstraints(t *testing.T) {
	db := planDB(t)
	cases := []struct {
		question string
		key      string
		want     any
	}{
		{"Stanton 有哪些交易终端", "system", "stanton"},
		{"Stanton 货舱 100 SCU 以上的船", "min_cargo_scu", 100.0},
		{"Stanton 货舱 100 SCU 以上的船", "system", "stanton"},
	}
	for _, c := range cases {
		ctx, err := query.ExtractContext(db, c.question, "")
		if err != nil {
			t.Fatalf("%q: %v", c.question, err)
		}
		if got := ctx.Constraints[c.key]; got != c.want {
			t.Errorf("%q constraint %s=%v want %v", c.question, c.key, got, c.want)
		}
	}
}
