package mcp

import "strings"

var noisyPayloadKeys = map[string]struct{}{
	"id":                {},
	"entity_id":         {},
	"ingest_run_id":     {},
	"location_id":       {},
	"raw":               {},
	"body":              {},
	"created_at":        {},
	"updated_at":        {},
	"price_source":      {},
	"price_reported_at": {},
	"uuid":              {},
}

// slimPayload removes internal DB identifiers and empty fields so tool outputs
// stay token-efficient for LLM consumption.
func slimPayload(v any) any {
	return slimVal(v, 0)
}

func slimVal(v any, depth int) any {
	if depth > 4 {
		return v
	}
	switch t := v.(type) {
	case []map[string]any:
		out := make([]map[string]any, 0, len(t))
		for _, row := range t {
			if row == nil {
				continue
			}
			out = append(out, slimMap(row, depth+1))
		}
		return out
	case []any:
		out := make([]any, 0, len(t))
		for _, item := range t {
			out = append(out, slimVal(item, depth+1))
		}
		return out
	case map[string]any:
		return slimMap(t, depth+1)
	default:
		return v
	}
}

func slimMap(in map[string]any, depth int) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if _, drop := noisyPayloadKeys[k]; drop {
			continue
		}
		if v == nil || v == "" {
			continue
		}
		if k == "description_zh" {
			if s, ok := v.(string); ok {
				s = strings.TrimSpace(s)
				rs := []rune(s)
				if len(rs) > 240 {
					v = string(rs[:240]) + "…"
				}
			}
		}
		out[k] = slimVal(v, depth)
	}
	return out
}
