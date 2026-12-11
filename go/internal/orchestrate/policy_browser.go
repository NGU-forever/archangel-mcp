package orchestrate

import (
	"github.com/frankxiong/sc-search/internal/anyx"
	"github.com/frankxiong/sc-search/internal/query"
)

// browserGateFor builds host browser policy from path/primary/worker notes.
func browserGateFor(primary, path string, searchTerm string, fromAnswer map[string]any) BrowserGate {
	gate := BrowserGate{}
	if path == "" || path == "mcp_only" {
		return gate
	}
	if path == "browser_only" || path == "mcp_then_browser" {
		gate.Needed = true
		gate.WaitConfirm = true
	}

	if fromAnswer != nil {
		if b, ok := fromAnswer["browser"].(map[string]any); ok {
			gate = mergeBrowser(gate, b)
		}
	}

	switch primary {
	case "loadout":
		gate.Needed = true
		gate.WaitConfirm = true
		gate.LeaveOpen = true
		gate.HandoffToUser = true
		gate.Site = "erkul"
		if gate.StartURL == "" {
			res := query.GuidesFor("loadout", 1)
			if len(res) > 0 {
				gate.StartURL = res[0]["url"]
			}
			if gate.StartURL == "" {
				gate.StartURL = "https://erkul.games/browse"
			}
		}
	case "mining":
		gate.Needed = true
		gate.WaitConfirm = true
		gate.LeaveOpen = true
		gate.HandoffToUser = true
		gate.Site = "mining"
		if gate.StartURL == "" {
			res := query.GuidesFor("mining", 1)
			if len(res) > 0 {
				gate.StartURL = res[0]["url"]
			}
		}
	}

	if searchTerm != "" {
		gate.SearchTerm = searchTerm
	}
	if path == "mcp_only" {
		gate = BrowserGate{}
	}
	return gate
}

func mergeBrowser(base BrowserGate, b map[string]any) BrowserGate {
	if anyx.Bool(b["needed"]) {
		base.Needed = true
	}
	if anyx.Bool(b["wait_confirm"]) {
		base.WaitConfirm = true
	}
	if anyx.Bool(b["leave_open"]) {
		base.LeaveOpen = true
	}
	if anyx.Bool(b["handoff_to_user"]) {
		base.HandoffToUser = true
	}
	if s := asString(b["site"]); s != "" {
		base.Site = s
	}
	if s := asString(b["start_url"]); s != "" {
		base.StartURL = s
	}
	if s := asString(b["search_term"]); s != "" {
		base.SearchTerm = s
	}
	if raw, ok := b["resources"].([]map[string]any); ok {
		base.Resources = raw
	} else if raw, ok := b["resources"].([]any); ok {
		out := make([]map[string]any, 0, len(raw))
		for _, item := range raw {
			if m, ok := item.(map[string]any); ok {
				out = append(out, m)
			}
		}
		base.Resources = out
	}
	return base
}

func searchTermFromState(st *State) string {
	if canon := canonicalFromEvidence(st.Evidence); canon != "" {
		return canon
	}
	for _, key := range []string{"ship", "commodity", "faction", "item", "blueprint", "laser"} {
		if v := asString(st.Slots[key]); v != "" {
			return v
		}
	}
	return ""
}

func canonicalFromEvidence(evidence []map[string]any) string {
	for _, ev := range evidence {
		if asString(ev["tool"]) != "sc_resolve_name" {
			continue
		}
		rows := anyx.Maps(ev["data"])
		if len(rows) == 0 {
			continue
		}
		if name := asString(rows[0]["canonical_name"]); name != "" {
			return name
		}
	}
	return ""
}
