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

func bindingValue(callID, field string, results map[string]CallResult) any {
	row, ok := results[callID]
	if !ok {
		return nil
	}
	if field == "canonical" {
		return canonicalFromResolve(row.Data)
	}
	if data, ok := row.Data.(map[string]any); ok {
		if v, ok := data[field]; ok {
			return v
		}
	}
	return nil
}

// bindOutcome is the result of checked argument binding. SkipReason is empty
// when the call may proceed; otherwise Args is the audit snapshot and the
// caller must short-circuit the node without invoking its handler.
type bindOutcome struct {
	Args       map[string]any
	SkipReason string
	FailedNeed string
}

const (
	skipUpstreamFailed = "upstream_failed"
	skipUpstreamEmpty  = "upstream_empty"
)

func cloneArgs(args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for k, v := range args {
		out[k] = v
	}
	return out
}

func isBlankBinding(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

func upstreamSkipReason(row CallResult) string {
	if row.Meta != nil && row.Meta["why"] == skipUpstreamEmpty {
		return skipUpstreamEmpty
	}
	return skipUpstreamFailed
}

// bindArgsChecked binds $callID.field placeholders and enforces DAG
// skip-on-upstream-failure/empty semantics. Declared needs are checked before
// placeholders, and a failed or empty binding short-circuits instead of leaking
// a raw placeholder downstream.
func bindArgsChecked(args map[string]any, needs []string, results map[string]CallResult) bindOutcome {
	out := cloneArgs(args)
	for _, need := range needs {
		row, ok := results[need]
		if !ok {
			continue
		}
		if !row.OK || row.Skipped {
			return bindOutcome{Args: out, SkipReason: upstreamSkipReason(row), FailedNeed: need}
		}
	}
	for key, val := range args {
		s, ok := val.(string)
		if !ok {
			continue
		}
		m := placeholder.FindStringSubmatch(strings.TrimSpace(s))
		if m == nil {
			continue
		}
		callID, field := m[1], m[2]
		if row, found := results[callID]; found {
			if !row.OK || row.Skipped {
				return bindOutcome{
					Args:       out,
					SkipReason: upstreamSkipReason(row),
					FailedNeed: callID,
				}
			}
		}
		bound := bindingValue(callID, field, results)
		if isBlankBinding(bound) {
			return bindOutcome{
				Args:       out,
				SkipReason: skipUpstreamEmpty,
				FailedNeed: callID,
			}
		}
		out[key] = bound
	}
	return bindOutcome{Args: out}
}

// bindArgs keeps the legacy best-effort binding contract for callers that do
// not need short-circuiting.
func bindArgs(args map[string]any, results map[string]map[string]any) map[string]any {
	return bindArgsChecked(args, nil, callResultsByIDFromMaps(results)).Args
}
