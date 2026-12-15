package router

import (
	"strings"
	"testing"
)

func TestValidatePlaybooksEmbedded(t *testing.T) {
	if err := ValidatePlaybooks(nil); err != nil {
		t.Fatalf("embedded intent_tools.json invalid: %v", err)
	}
}

func TestValidatePlaybookNodesAcceptsValidGraph(t *testing.T) {
	known := map[string]bool{"sc_resolve_name": true, "sc_entity_facts": true}
	nodes := []map[string]any{
		{
			"id": "r_ship", "tool": "sc_resolve_name", "slot": "ship",
			"when": map[string]any{"has_slots": []any{"ship"}},
		},
		{
			"id": "facts", "tool": "sc_entity_facts", "needs": []any{"r_ship"},
			"when": map[string]any{"has_slots": []any{"ship"}, "missing_slots": []any{"item"}},
		},
	}
	if err := validatePlaybookNodes("valid", nodes, known); err != nil {
		t.Fatalf("valid graph rejected: %v", err)
	}
}

func TestValidatePlaybookNodesRejectsCycle(t *testing.T) {
	nodes := []map[string]any{
		{"id": "a", "tool": "sc_entity_facts", "needs": []any{"b"}},
		{"id": "b", "tool": "sc_filter_entities", "needs": []any{"a"}},
	}
	err := validatePlaybookNodes("bad", nodes, nil)
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}

func TestValidatePlaybookNodesRejectsDanglingNeed(t *testing.T) {
	nodes := []map[string]any{
		{"id": "facts", "tool": "sc_entity_facts", "needs": []any{"ghost"}},
	}
	err := validatePlaybookNodes("bad", nodes, nil)
	if err == nil || !strings.Contains(err.Error(), "dangling need") {
		t.Fatalf("expected dangling need error, got %v", err)
	}
}

func TestValidatePlaybookNodesRejectsUnknownWhenKey(t *testing.T) {
	nodes := []map[string]any{
		{
			"id": "facts", "tool": "sc_entity_facts",
			"when": map[string]any{"bogus_when": []any{"x"}},
		},
	}
	err := validatePlaybookNodes("bad", nodes, nil)
	if err == nil || !strings.Contains(err.Error(), "unknown when key") {
		t.Fatalf("expected unknown when key error, got %v", err)
	}
}

func TestValidatePlaybookNodesRejectsUnknownTool(t *testing.T) {
	known := map[string]bool{"sc_entity_facts": true}
	nodes := []map[string]any{
		{"id": "mystery", "tool": "sc_mystery_tool"},
	}
	err := validatePlaybookNodes("bad", nodes, known)
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("expected unknown tool error, got %v", err)
	}
}
