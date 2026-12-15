package worker

import "github.com/frankxiong/sc-search/internal/anyx"

// CallResult is one strongly-typed execution outcome of a DAG node.
type CallResult struct {
	ID             string         `json:"id"`
	Tool           string         `json:"tool"`
	Args           map[string]any `json:"args"`
	OK             bool           `json:"ok"`
	Skipped        bool           `json:"skipped,omitempty"`
	Error          any            `json:"error"`
	Data           any            `json:"data"`
	Meta           map[string]any `json:"meta"`
	Augmented      bool           `json:"augmented,omitempty"`
	EvidenceWeight *int           `json:"evidence_weight,omitempty"`
}

// ToMap converts a CallResult into the legacy row map emitted by the worker.
// Keys and value types stay identical to the previous hand-built rows.
func (r CallResult) ToMap() map[string]any {
	m := map[string]any{
		"id":    r.ID,
		"tool":  r.Tool,
		"args":  mapOrNil(r.Args),
		"ok":    r.OK,
		"error": r.Error,
		"data":  r.Data,
		"meta":  mapOrNil(r.Meta),
	}
	if r.Skipped {
		m["skipped"] = true
	}
	if r.Augmented {
		m["augmented"] = true
	}
	if r.EvidenceWeight != nil {
		m["evidence_weight"] = *r.EvidenceWeight
	}
	return m
}

// CallResultFromMap converts a JSON-shaped result row into a CallResult.
func CallResultFromMap(m map[string]any) CallResult {
	if m == nil {
		return CallResult{}
	}
	r := CallResult{
		ID:             anyx.String(m["id"]),
		Tool:           anyx.String(m["tool"]),
		OK:             anyx.Bool(m["ok"]),
		Skipped:        anyx.Bool(m["skipped"]),
		Augmented:      anyx.Bool(m["augmented"]),
		Error:          m["error"],
		Data:           m["data"],
		EvidenceWeight: intPtrFromAny(m["evidence_weight"]),
	}
	if args, ok := m["args"].(map[string]any); ok {
		r.Args = args
	}
	if meta, ok := m["meta"].(map[string]any); ok {
		r.Meta = meta
	}
	return r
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

func callResultsFromMaps(rows []map[string]any) []CallResult {
	out := make([]CallResult, 0, len(rows))
	for _, m := range rows {
		out = append(out, CallResultFromMap(m))
	}
	return out
}

func callResultsToMaps(rows []CallResult) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.ToMap())
	}
	return out
}

func callResultsByIDFromMaps(rows map[string]map[string]any) map[string]CallResult {
	out := make(map[string]CallResult, len(rows))
	for id, m := range rows {
		if m == nil {
			continue
		}
		out[id] = CallResultFromMap(m)
	}
	return out
}

func callResultsByIDToMaps(rows map[string]CallResult) map[string]map[string]any {
	out := make(map[string]map[string]any, len(rows))
	for id, r := range rows {
		out[id] = r.ToMap()
	}
	return out
}
