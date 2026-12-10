package worker

import (
	"regexp"
	"strings"
)

var placeholder = regexp.MustCompile(`^\$([A-Za-z0-9_]+)\.([A-Za-z0-9_]+)$`)

func canonicalFromResolve(data any) string {
	switch t := data.(type) {
	case []any:
		// Multi-hit resolves can put an alias-only row first (e.g. a dictionary
		// term without canonical_name); pick the first row that actually has a
		// canonical/name field.
		for _, item := range t {
			if row, ok := item.(map[string]any); ok {
				if name := firstName(row); name != "" {
					return name
				}
			}
		}
	case []map[string]any:
		for _, row := range t {
			if name := firstName(row); name != "" {
				return name
			}
		}
	case map[string]any:
		return firstName(t)
	}
	return ""
}

func firstName(row map[string]any) string {
	for _, key := range []string{"canonical_name", "name"} {
		if s, ok := row[key].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func bindingValue(callID, field string, results map[string]map[string]any) any {
	row := results[callID]
	if row == nil {
		return nil
	}
	if field == "canonical" {
		return canonicalFromResolve(row["data"])
	}
	if data, ok := row["data"].(map[string]any); ok {
		if v, ok := data[field]; ok {
			return v
		}
	}
	return nil
}

func bindArgs(args map[string]any, results map[string]map[string]any) map[string]any {
	out := map[string]any{}
	for key, val := range args {
		if s, ok := val.(string); ok {
			if m := placeholder.FindStringSubmatch(strings.TrimSpace(s)); m != nil {
				bound := bindingValue(m[1], m[2], results)
				if bound == nil {
					out[key] = val
				} else {
					out[key] = bound
				}
				continue
			}
		}
		out[key] = val
	}
	return out
}
