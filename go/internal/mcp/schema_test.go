package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frankxiong/sc-search/internal/db"
	"github.com/frankxiong/sc-search/internal/testfixture"
)

func toolInputSchemaMap(t *testing.T, session *sdk.ClientSession) map[string]map[string]any {
	t.Helper()
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	out := make(map[string]map[string]any, len(res.Tools))
	for _, tool := range res.Tools {
		raw, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", tool.Name, err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal schema for %s: %v", tool.Name, err)
		}
		out[tool.Name] = m
	}
	return out
}

func schemaPropEnum(t *testing.T, schemas map[string]map[string]any, toolName, propName string) []string {
	t.Helper()
	toolSchema, ok := schemas[toolName]
	if !ok {
		t.Fatalf("missing tool %q in schemas", toolName)
	}
	props, _ := toolSchema["properties"].(map[string]any)
	prop, ok := props[propName].(map[string]any)
	if !ok {
		t.Fatalf("tool %q missing property %q", toolName, propName)
	}
	rawEnum, ok := prop["enum"].([]any)
	if !ok || len(rawEnum) == 0 {
		t.Fatalf("tool %q property %q missing non-empty JSON Schema enum: %+v", toolName, propName, prop)
	}
	out := make([]string, len(rawEnum))
	for i, v := range rawEnum {
		s, ok := v.(string)
		if !ok {
			t.Fatalf("tool %q property %q enum[%d] not string: %T", toolName, propName, i, v)
		}
		out[i] = s
	}
	return out
}

func TestToolsPublishNativeJSONSchemaEnums(t *testing.T) {
	session := connectServer(t, testfixture.New(t), ToolModeMemory)
	schemas := toolInputSchemaMap(t, session)

	cases := []struct {
		tool string
		prop string
		want string
	}{
		{"sc_mechanics", "topic", "crafting_and_blueprints"},
		{"sc_entity_facts", "kind", "ship"},
		{"sc_entity_facts", "detail", "compact"},
		{"sc_filter_entities", "kind", "item"},
		{"sc_filter_entities", "sort_by", "min_buy_price"},
		{"sc_filter_entities", "item_type", "WeaponGun"},
		{"sc_filter_entities", "item_type", "WeaponPersonal"},
		{"sc_filter_entities", "item_type", "WeaponMining"},
		{"sc_filter_entities", "grade", "A"},
		{"sc_filter_entities", "class", "Military"},
		{"sc_best_prices", "side", "sell"},
		{"sc_query_relations", "entity_kind", "mission"},
		{"sc_query_relations", "rel_type", "blueprint_requires"},
		{"sc_query_relations", "direction", "both"},
		{"sc_operator", "op", "blueprint_chain"},
		{"sc_operator", "kind", "ship"},
		{"sc_remember", "kind", "alias"},
		{"sc_remember", "target_kind", "ship"},
		{"sc_remember", "domain", "loadout"},
	}

	for _, tc := range cases {
		vals := schemaPropEnum(t, schemas, tc.tool, tc.prop)
		found := false
		for _, v := range vals {
			if v == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s.%s enum %v missing expected value %q", tc.tool, tc.prop, vals, tc.want)
		}
	}
}

func TestInvalidEnumAndCrossKindSortRejected(t *testing.T) {
	session := connectDefaultServer(t, testfixture.New(t))

	invalidCalls := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"invalid_filter_kind", "sc_filter_entities", map[string]any{"kind": "ships"}},
		{"invalid_sort_by", "sc_filter_entities", map[string]any{"kind": "item", "sort_by": "dps"}},
		{"cross_kind_sort_by", "sc_filter_entities", map[string]any{"kind": "item", "sort_by": "cargo_scu"}},
		{"invalid_item_type", "sc_filter_entities", map[string]any{"kind": "item", "item_type": "LaserCannon"}},
		{"invalid_rel_type", "sc_query_relations", map[string]any{"entity": "Anvil Carrack", "rel_type": "drops_from"}},
		{"invalid_direction", "sc_query_relations", map[string]any{"entity": "Anvil Carrack", "direction": "sideways"}},
		{"invalid_price_side", "sc_best_prices", map[string]any{"commodity": "Gold", "side": "selling"}},
		{"invalid_operator_op", "sc_operator", map[string]any{"op": "magic"}},
	}

	for _, tc := range invalidCalls {
		t.Run(tc.name, func(t *testing.T) {
			res, err := session.CallTool(context.Background(), &sdk.CallToolParams{
				Name:      tc.tool,
				Arguments: tc.args,
			})
			if err != nil {
				t.Fatalf("CallTool transport error: %v", err)
			}
			if !res.IsError {
				t.Fatalf("expected IsError=true for %s(%+v), got IsError=false content=%+v", tc.tool, tc.args, res.Content)
			}
		})
	}
}

// TestLiveDBEnumsDoNotDrift guards against schema/database drift whenever the
// developer's local data/sc_knowledge.sqlite snapshot is present.
func TestLiveDBEnumsDoNotDrift(t *testing.T) {
	dbPath := filepath.Join("..", "..", "..", "data", "sc_knowledge.sqlite")
	if _, err := os.Stat(dbPath); err != nil {
		t.Skipf("live DB not present at %s: %v", dbPath, err)
	}
	conn, err := db.OpenReadOnly(dbPath)
	if err != nil {
		t.Fatalf("open live DB: %v", err)
	}
	defer conn.Close()

	itemSet := map[string]bool{
		"FPSWeapon":   true, // legacy 1-row alias merged into WeaponPersonal at query time
		"MiningLaser": true, // legacy 1-row alias merged into WeaponMining at query time
	}
	for _, v := range enumItemTypes {
		itemSet[v] = true
	}
	rows, err := conn.Query(`SELECT DISTINCT item_type FROM item_profiles WHERE item_type IS NOT NULL AND item_type != ''`)
	if err != nil {
		t.Fatalf("query item_types: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var it string
		if err := rows.Scan(&it); err != nil {
			t.Fatal(err)
		}
		if !itemSet[it] {
			t.Errorf("live DB item_profiles.item_type %q missing from enumItemTypes", it)
		}
	}

	relSet := map[string]bool{}
	for _, v := range enumRelationTypes {
		relSet[v] = true
	}
	relRows, err := conn.Query(`SELECT DISTINCT rel_type FROM relations WHERE rel_type IS NOT NULL AND rel_type != ''`)
	if err != nil {
		t.Fatalf("query rel_types: %v", err)
	}
	defer relRows.Close()
	for relRows.Next() {
		var rt string
		if err := relRows.Scan(&rt); err != nil {
			t.Fatal(err)
		}
		if !relSet[rt] {
			t.Errorf("live DB relations.rel_type %q missing from enumRelationTypes", rt)
		}
	}
}
