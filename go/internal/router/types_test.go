package router

import (
	"reflect"
	"testing"
)

func TestCallNodeMapRoundTrip(t *testing.T) {
	zero := 0
	one := 1
	cases := []struct {
		name string
		node CallNode
	}{
		{
			name: "basic resolve dependency",
			node: CallNode{
				ID: "c2", Tool: "sc_entity_facts",
				Args:  map[string]any{"name_or_id": "$r1.canonical", "detail": "compact"},
				Needs: []string{"r1"},
			},
		},
		{
			name: "empty needs stay empty",
			node: CallNode{
				ID: "r1", Tool: "sc_resolve_name",
				Args:  map[string]any{"text": "Carrack"},
				Needs: []string{},
			},
		},
		{
			name: "augmented with zero evidence weight",
			node: CallNode{
				ID: "aug_empty_sc_answer", Tool: "sc_answer",
				Args:           map[string]any{"question": "howto"},
				Needs:          []string{},
				Augmented:      true,
				EvidenceWeight: &zero,
			},
		},
		{
			name: "augmented with explicit evidence weight",
			node: CallNode{
				ID: "aug_facts_r1", Tool: "sc_entity_facts",
				Args:           map[string]any{"name_or_id": "Carrack", "detail": "compact"},
				Needs:          []string{},
				Augmented:      true,
				EvidenceWeight: &one,
			},
		},
		{
			name: "nil args and nil needs",
			node: CallNode{ID: "x1", Tool: "sc_locations"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.node.ToMap()
			got := CallNodeFromMap(m)
			if !reflect.DeepEqual(got, tc.node) {
				t.Fatalf("round trip mismatch:\n got %#v\nwant %#v", got, tc.node)
			}
			if again := got.ToMap(); !reflect.DeepEqual(again, m) {
				t.Fatalf("ToMap not stable:\n got %#v\nwant %#v", again, m)
			}
		})
	}
}

func TestCallNodeToMapOptionalFields(t *testing.T) {
	zero := 0
	base := CallNode{
		ID: "c1", Tool: "sc_best_prices",
		Args:  map[string]any{"commodity": "Gold"},
		Needs: []string{},
	}
	m := base.ToMap()
	if _, ok := m["augmented"]; ok {
		t.Fatalf("augmented must be omitted when false: %#v", m)
	}
	if _, ok := m["evidence_weight"]; ok {
		t.Fatalf("evidence_weight must be omitted when nil: %#v", m)
	}
	if _, ok := m["needs"]; !ok {
		t.Fatalf("needs key must always exist: %#v", m)
	}
	zeroNode := base
	zeroNode.Augmented = true
	zeroNode.EvidenceWeight = &zero
	m = zeroNode.ToMap()
	if m["augmented"] != true || m["evidence_weight"] != 0 {
		t.Fatalf("optional fields not preserved: %#v", m)
	}
}

func TestCallNodeFromMapJSONShape(t *testing.T) {
	got := CallNodeFromMap(map[string]any{
		"id": "aug", "tool": "sc_answer",
		"args":            map[string]any{"question": "x"},
		"needs":           []any{"r1", "r2"},
		"augmented":       true,
		"evidence_weight": float64(0),
	})
	if got.ID != "aug" || got.Tool != "sc_answer" || !got.Augmented {
		t.Fatalf("unexpected conversion: %#v", got)
	}
	if got.EvidenceWeight == nil || *got.EvidenceWeight != 0 {
		t.Fatalf("evidence_weight=%v, want 0", got.EvidenceWeight)
	}
	if !reflect.DeepEqual(got.Needs, []string{"r1", "r2"}) {
		t.Fatalf("needs=%#v", got.Needs)
	}
}

func TestExpandDAGPopulatesNodesMatchingCalls(t *testing.T) {
	plan, err := ExpandDAG("黄金哪里卖", "trade", map[string]any{
		"commodity": "黄金",
		"side":      "sell",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Nodes) == 0 || len(plan.Nodes) != len(plan.Calls) {
		t.Fatalf("nodes=%d calls=%d", len(plan.Nodes), len(plan.Calls))
	}
	for i, n := range plan.Nodes {
		if !reflect.DeepEqual(n.ToMap(), plan.Calls[i]) {
			t.Fatalf("call %d mismatch:\n node map %#v\n call map %#v", i, n.ToMap(), plan.Calls[i])
		}
	}
}
