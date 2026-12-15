package router

import (
	"fmt"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

var allowedWhenKeys = map[string]struct{}{
	"shapes": {}, "exclude_shapes": {}, "has_slots": {},
	"has_any_slots": {}, "missing_slots": {}, "entity_kinds": {},
}

// ValidatePlaybooks statically validates every playbook embedded in
// intent_tools.json. When knownTools is non-nil, every node tool must exist in
// that set (typically worker.NativeToolNames()).
func ValidatePlaybooks(knownTools map[string]bool) error {
	playbooks, err := loadPlaybooks()
	if err != nil {
		return fmt.Errorf("intent_tools.json: %w", err)
	}
	if len(playbooks) == 0 {
		return fmt.Errorf("intent_tools.json: no playbooks defined")
	}
	names := make([]string, 0, len(playbooks))
	for name := range playbooks {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		pb := playbooks[name]
		if pb == nil {
			return fmt.Errorf("playbook %q: empty definition", name)
		}
		if raw, ok := pb["nodes"]; ok && raw != nil {
			if _, isList := raw.([]any); !isList {
				if _, isMaps := raw.([]map[string]any); !isMaps {
					return fmt.Errorf("playbook %q: nodes must be a list", name)
				}
			}
		}
		nodes := anyx.Maps(pb["nodes"])
		if err := validatePlaybookNodes(name, nodes, knownTools); err != nil {
			return err
		}
	}
	return nil
}

// validatePlaybookNodes validates one playbook's node graph: unique non-empty
// ids, resolvable needs, acyclic dependencies, bounded when keys, resolve slot
// presence and (optionally) known tool names.
func validatePlaybookNodes(intent string, nodes []map[string]any, knownTools map[string]bool) error {
	ids := make(map[string]struct{}, len(nodes))
	for i, node := range nodes {
		id := strings.TrimSpace(anyx.String(node["id"]))
		if id == "" {
			return fmt.Errorf("playbook %q node[%d]: empty id", intent, i)
		}
		if _, dup := ids[id]; dup {
			return fmt.Errorf("playbook %q: duplicate node id %q", intent, id)
		}
		ids[id] = struct{}{}
	}

	needsByID := make(map[string][]string, len(nodes))
	for _, node := range nodes {
		id := strings.TrimSpace(anyx.String(node["id"]))
		tool := strings.TrimSpace(anyx.String(node["tool"]))
		if tool == "sc_resolve_name" && strings.TrimSpace(anyx.String(node["slot"])) == "" {
			return fmt.Errorf("playbook %q node %q: sc_resolve_name requires non-empty slot", intent, id)
		}
		if knownTools != nil && !knownTools[tool] {
			return fmt.Errorf("playbook %q node %q: unknown tool %q", intent, id, tool)
		}
		if when := anyx.StringMap(node["when"]); when != nil {
			for key := range when {
				if _, ok := allowedWhenKeys[key]; !ok {
					return fmt.Errorf("playbook %q node %q: unknown when key %q", intent, id, key)
				}
			}
		}
		needs := anyx.Strings(node["needs"])
		for _, need := range needs {
			if _, ok := ids[need]; !ok {
				return fmt.Errorf("playbook %q node %q: dangling need %q", intent, id, need)
			}
		}
		needsByID[id] = needs
	}
	return checkAcyclic(intent, ids, needsByID)
}

// checkAcyclic runs Kahn's topological sort across the needs edges.
func checkAcyclic(intent string, ids map[string]struct{}, needsByID map[string][]string) error {
	indegree := make(map[string]int, len(ids))
	dependents := make(map[string][]string, len(ids))
	for id := range ids {
		indegree[id] = 0
	}
	for id, needs := range needsByID {
		seen := make(map[string]struct{}, len(needs))
		for _, need := range needs {
			if _, dup := seen[need]; dup {
				continue
			}
			seen[need] = struct{}{}
			indegree[id]++
			dependents[need] = append(dependents[need], id)
		}
	}
	queue := make([]string, 0, len(ids))
	for id, deg := range indegree {
		if deg == 0 {
			queue = append(queue, id)
		}
	}
	sort.Strings(queue)
	processed := 0
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		processed++
		for _, dep := range dependents[id] {
			indegree[dep]--
			if indegree[dep] == 0 {
				queue = append(queue, dep)
			}
		}
	}
	if processed != len(ids) {
		return fmt.Errorf("playbook %q: dependency cycle detected", intent)
	}
	return nil
}
