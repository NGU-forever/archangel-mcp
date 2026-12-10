package query

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

func TestIntentsCatalog(t *testing.T) {
	cat, err := IntentsCatalog()
	if err != nil {
		t.Fatal(err)
	}
	primaries, ok := cat["primaries"].([]any)
	if !ok || len(primaries) < 10 {
		t.Fatalf("bad primaries: %#v", cat["primaries"])
	}
	playbooks, ok := cat["playbooks"].(map[string]any)
	if !ok || playbooks["trade"] == nil {
		t.Fatalf("missing trade playbook")
	}
}

func TestIntentsCatalogToolsIncludeNewDataTools(t *testing.T) {
	cat, err := IntentsCatalog()
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := cat["tools"].([]any)
	if !ok {
		t.Fatalf("bad tools: %#v", cat["tools"])
	}
	have := map[string]bool{}
	for _, item := range raw {
		if s, ok := item.(string); ok {
			have[s] = true
		}
	}
	for _, want := range []string{"sc_query_relations", "sc_filter_entities", "sc_blueprint_chain"} {
		if !have[want] {
			t.Errorf("intents_catalog.json tools is missing %q", want)
		}
	}
}

// TestIntentsCatalogPlaybookParityWithRouter locks the two hand-maintained
// playbook JSON files together. intent_tools.json additionally carries
// plan_intent, so only the shared core fields are compared.
func TestIntentsCatalogPlaybookParityWithRouter(t *testing.T) {
	cat, err := IntentsCatalog()
	if err != nil {
		t.Fatal(err)
	}
	catalogPlaybooks, ok := cat["playbooks"].(map[string]any)
	if !ok {
		t.Fatalf("bad playbooks: %#v", cat["playbooks"])
	}

	raw, err := os.ReadFile(filepath.Join("..", "router", "intent_tools.json"))
	if err != nil {
		t.Fatalf("read router playbooks: %v", err)
	}
	var routerPlaybooks map[string]map[string]any
	if err := json.Unmarshal(raw, &routerPlaybooks); err != nil {
		t.Fatalf("parse router playbooks: %v", err)
	}

	catalogKeys := sortedKeys(catalogPlaybooks)
	routerKeys := make([]string, 0, len(routerPlaybooks))
	for k := range routerPlaybooks {
		routerKeys = append(routerKeys, k)
	}
	sort.Strings(routerKeys)
	if !reflect.DeepEqual(catalogKeys, routerKeys) {
		t.Fatalf("playbook key drift:\n catalog=%v\n router =%v", catalogKeys, routerKeys)
	}

	coreFields := []string{"slots", "tools", "path", "notes", "extra_tools", "nodes"}
	for _, key := range catalogKeys {
		pb, ok := catalogPlaybooks[key].(map[string]any)
		if !ok {
			t.Errorf("%s: catalog playbook is not an object: %#v", key, catalogPlaybooks[key])
			continue
		}
		want := routerPlaybooks[key]
		for _, field := range coreFields {
			cv, cok := pb[field]
			rv, rok := want[field]
			if cok != rok {
				t.Errorf("%s.%s: presence differs (catalog=%v router=%v)", key, field, cok, rok)
				continue
			}
			if !reflect.DeepEqual(cv, rv) {
				t.Errorf("%s.%s mismatch:\n catalog=%#v\n router =%#v", key, field, cv, rv)
			}
		}
		if _, ok := want["plan_intent"]; !ok {
			t.Errorf("%s: intent_tools.json is missing plan_intent", key)
		}
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestIntentsCatalogNodesCoverPhase3Tools locks the conditional DAG playbooks
// to the core question shapes and tools required by the routing redesign.
func TestIntentsCatalogNodesCoverPhase3Tools(t *testing.T) {
	cat, err := IntentsCatalog()
	if err != nil {
		t.Fatal(err)
	}
	playbooks, ok := cat["playbooks"].(map[string]any)
	if !ok {
		t.Fatalf("bad playbooks: %#v", cat["playbooks"])
	}
	required := map[string][]string{
		"ship_stats":    {"sc_filter_entities", "sc_entity_facts"},
		"ship_buy":      {"sc_filter_entities", "sc_entity_facts"},
		"trade":         {"sc_best_prices", "sc_terminal_prices"},
		"blueprint":     {"sc_blueprint_chain", "sc_query_relations", "sc_filter_entities"},
		"crafting":      {"sc_blueprint_chain", "sc_query_relations", "sc_filter_entities"},
		"mission_rep":   {"sc_list_missions", "sc_query_relations", "sc_filter_entities"},
		"mission_money": {"sc_list_missions", "sc_query_relations", "sc_filter_entities"},
		"other":         {"sc_filter_entities", "sc_locations", "sc_query_relations", "sc_blueprint_chain", "sc_resolve_name", "sc_search_docs"},
	}
	for playbook, tools := range required {
		pb, ok := playbooks[playbook].(map[string]any)
		if !ok {
			t.Errorf("%s: missing playbook", playbook)
			continue
		}
		nodes, ok := pb["nodes"].([]any)
		if !ok || len(nodes) == 0 {
			t.Errorf("%s: missing nodes", playbook)
			continue
		}
		have := map[string]bool{}
		for _, raw := range nodes {
			if node, ok := raw.(map[string]any); ok {
				if tool, ok := node["tool"].(string); ok {
					have[tool] = true
				}
			}
		}
		for _, tool := range tools {
			if !have[tool] {
				t.Errorf("%s nodes missing tool %q", playbook, tool)
			}
		}
	}
}
