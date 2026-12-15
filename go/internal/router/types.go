package router

import "github.com/frankxiong/sc-search/internal/anyx"

// CallNode is one strongly-typed DAG call emitted by ExpandDAG.
// JSON tags preserve 100% wire compatibility with sc_route / sc_worker_run.
type CallNode struct {
	ID             string         `json:"id"`
	Tool           string         `json:"tool"`
	Args           map[string]any `json:"args"`
	Needs          []string       `json:"needs,omitempty"`
	Augmented      bool           `json:"augmented,omitempty"`
	EvidenceWeight *int           `json:"evidence_weight,omitempty"`
}

// ToMap converts a CallNode into the legacy map shape used by sc_route.
// Keys and value types stay identical to the original hand-built maps.
func (n CallNode) ToMap() map[string]any {
	m := map[string]any{
		"id":    n.ID,
		"tool":  n.Tool,
		"args":  mapOrNil(n.Args),
		"needs": n.Needs,
	}
	if n.Augmented {
		m["augmented"] = true
	}
	if n.EvidenceWeight != nil {
		m["evidence_weight"] = *n.EvidenceWeight
	}
	return m
}

// CallNodeFromMap converts a JSON-shaped call map into a CallNode.
func CallNodeFromMap(m map[string]any) CallNode {
	if m == nil {
		return CallNode{}
	}
	args, _ := m["args"].(map[string]any)
	return CallNode{
		ID:             anyx.String(m["id"]),
		Tool:           anyx.String(m["tool"]),
		Args:           args,
		Needs:          anyx.Strings(m["needs"]),
		Augmented:      anyx.Bool(m["augmented"]),
		EvidenceWeight: intPtrFromAny(m["evidence_weight"]),
	}
}

func mapOrNil(m map[string]any) any {
	if m == nil {
		return nil
	}
	return m
}

func intPtrFromAny(v any) *int {
	switch t := v.(type) {
	case int:
		w := t
		return &w
	case int64:
		w := int(t)
		return &w
	case float64:
		w := int(t)
		return &w
	default:
		return nil
	}
}
