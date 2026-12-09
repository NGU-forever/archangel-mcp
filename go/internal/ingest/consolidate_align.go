package ingest

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// alignedGroup is one canonical entity after cleaning and cross-source merge.
type alignedGroup struct {
	ID            int64
	Kind          string
	Key           string
	Name          string
	DisplayZH     string
	PrimarySource string
	GameVersion   string
	Slug          string
	UUID          string
	Members       []stagedEntity
	Rules         map[srcKey]string
}

type droppedEntity struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Source string `json:"source"`
	Reason string `json:"reason"`
}

type mergeDecision struct {
	Kind      string
	SourceKey string
	TargetKey string
	Reason    string
}

type alignResult struct {
	Groups    []*alignedGroup
	BySrc     map[srcKey]*alignedGroup
	ByKey     map[string]int64 // kind + "/" + canonical_key -> entity id
	Dropped   []droppedEntity
	Merges    []mergeDecision
	Override  map[string]map[string]string
	Ambiguous []map[string]string
}

var kindSourceOrder = map[string][]string{
	"ship":           {"scw_api", "uex", "scmdb", "starcitizen_tools", "localization", "seed"},
	"commodity":      {"uex", "scw_blueprint", "scmdb", "localization"},
	"terminal":       {"uex", "scmdb"},
	"location":       {"scmdb", "uex", "localization"},
	"mission":        {"scmdb"},
	"blueprint":      {"scmdb", "scw_blueprint"},
	"blueprint_pool": {"scmdb"},
	"faction":        {"scmdb"},
	"item":           {"scmdb", "scw_blueprint"},
	"scope":          {"scmdb"},
	"cargo_pool":     {"scmdb"},
}

var defaultSourceOrder = []string{
	"scmdb", "scw_api", "uex", "scw_blueprint", "starcitizen_tools", "localization", "seed", "aliases", "unknown",
}

func kindSourceRank(kind, source string) int {
	order, ok := kindSourceOrder[kind]
	if !ok {
		order = defaultSourceOrder
	}
	for i, s := range order {
		if s == source {
			return i
		}
	}
	return len(order) + 1
}

type mergeOverride struct {
	Kind string `json:"kind"`
	From string `json:"from"`
	To   string `json:"to"`
}

type overrideFile struct {
	Merges            []mergeOverride `json:"merges"`
	KeepSeparateShort []string        `json:"keep_separate_short"`
}

func loadOverrides(opts ConsolidateOptions) (overrideFile, map[string]map[string]string, map[string]bool) {
	var file overrideFile
	root := opts.RepoRoot
	if root == "" {
		root, _ = os.Getwd()
	}
	raw, err := os.ReadFile(filepath.Join(root, "data", "entity_merge_overrides.json"))
	if err != nil {
		return file, map[string]map[string]string{}, map[string]bool{}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return overrideFile{}, map[string]map[string]string{}, map[string]bool{}
	}
	byKind := map[string]map[string]string{}
	for _, m := range file.Merges {
		kind := strings.TrimSpace(m.Kind)
		from := NormalizeCanonicalKey(kind, m.From)
		to := NormalizeCanonicalKey(kind, m.To)
		if kind == "" || from == "" || to == "" || from == to {
			continue
		}
		if byKind[kind] == nil {
			byKind[kind] = map[string]string{}
		}
		byKind[kind][from] = to
	}
	keep := map[string]bool{}
	for _, s := range file.KeepSeparateShort {
		if k := NormalizeCanonicalKey("ship", s); k != "" {
			keep[k] = true
		}
	}
	return file, byKind, keep
}

func loadMergeMap(tx *sql.Tx) (map[string]map[string]string, error) {
	out := map[string]map[string]string{}
	rows, err := tx.Query("SELECT kind, source_key, target_key FROM entity_merge_map")
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, from, to string
		if err := rows.Scan(&kind, &from, &to); err != nil {
			return out, err
		}
		if out[kind] == nil {
			out[kind] = map[string]string{}
		}
		out[kind][from] = to
	}
	return out, rows.Err()
}

func alignEntities(tx *sql.Tx, data stagedData, opts ConsolidateOptions) (*alignResult, error) {
	mergeMap, err := loadMergeMap(tx)
	if err != nil {
		return nil, err
	}
	_, overrides, keepSeparate := loadOverrides(opts)

	// Membership signal used to drop localization-only zombie entities.
	dataKeys := map[srcKey]bool{}
	note := func(k srcKey) {
		if k.Source != "" && k.UID != "" {
			dataKeys[k] = true
		}
	}
	for _, f := range data.Facts {
		note(srcKey{f.Source, f.Kind, f.UID})
	}
	for _, r := range data.Relations {
		note(srcKey{r.Source, r.FromKind, r.FromUID})
		note(srcKey{r.Source, r.ToKind, r.ToUID})
	}
	for _, p := range data.Prices {
		note(srcKey{p.Source, p.ItemKind, p.ItemUID})
		note(srcKey{p.Source, "terminal", p.TerminalUID})
	}
	for _, d := range data.Docs {
		if d.TargetKind != "" {
			note(srcKey{d.Source, d.TargetKind, d.SourceUID})
		}
	}

	// Index staged rows by kind and normalized name variant.
	byKind := map[string]map[string][]stagedEntity{}
	for _, e := range data.Entities {
		name := CanonicalDisplayName(e.RawName)
		if IsRejectedEntityName(name) {
			continue
		}
		key := NormalizeCanonicalKey(e.Kind, name)
		if key == "" {
			continue
		}
		if byKind[e.Kind] == nil {
			byKind[e.Kind] = map[string][]stagedEntity{}
		}
		cp := e
		cp.RawName = name
		byKind[e.Kind][key] = append(byKind[e.Kind][key], cp)
	}

	res := &alignResult{
		BySrc:    map[srcKey]*alignedGroup{},
		ByKey:    map[string]int64{},
		Override: overrides,
	}
	zhBySrc := preferredZhAliases(data.Aliases)

	kinds := make([]string, 0, len(byKind))
	for k := range byKind {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, kind := range kinds {
		variants := byKind[kind]
		keys := make([]string, 0, len(variants))
		for k := range variants {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		// Short-name anchors for ship alignment (manufacturer prefix removed).
		fullByShort := map[string][]string{}
		moduleKeys := map[string]bool{}
		if kind == "ship" {
			for _, key := range keys {
				name := variants[key][0].RawName
				if ShipModuleName(name) {
					moduleKeys[key] = true
					continue
				}
				if short, ok := ShipShortKey(name); ok && short != key {
					fullByShort[short] = append(fullByShort[short], key)
				}
			}
		}

		target := map[string]string{}
		reason := map[string]string{}
		for _, key := range keys {
			if mapped := mergeMap[kind][key]; mapped != "" {
				target[key] = mapped
				reason[key] = "mapping_table"
				continue
			}
			if mapped := overrides[kind][key]; mapped != "" {
				target[key] = mapped
				reason[key] = "mapping_table"
				continue
			}
			target[key] = key
			reason[key] = "exact_name"
		}

		if kind == "ship" {
			for _, key := range keys {
				if target[key] != key || moduleKeys[key] {
					continue
				}
				if keepSeparate[key] {
					continue
				}
				name := variants[key][0].RawName
				if _, hasPrefix := ShipShortKey(name); hasPrefix {
					continue // manufacturer form is the anchor
				}
				candidates := fullByShort[key]
				if len(candidates) == 1 {
					target[key] = candidates[0]
					reason[key] = "normalized_name"
					continue
				}
				if len(candidates) > 1 {
					candidatesCopy := append([]string{}, candidates...)
					sort.Strings(candidatesCopy)
					res.Ambiguous = append(res.Ambiguous, map[string]string{
						"kind": kind, "name": name, "candidates": strings.Join(candidatesCopy, ", "),
					})
				}
			}
		}

		groups := map[string][]stagedEntity{}
		rules := map[string]map[srcKey]string{}
		for _, key := range keys {
			t := target[key]
			groups[t] = append(groups[t], variants[key]...)
			if rules[t] == nil {
				rules[t] = map[srcKey]string{}
			}
			for _, e := range variants[key] {
				rule := reason[key]
				if rule == "" {
					rule = "normalized_name"
				}
				rules[t][srcKey{e.Source, e.Kind, e.UID}] = rule
			}
			if t != key {
				res.Merges = append(res.Merges, mergeDecision{
					Kind: kind, SourceKey: key, TargetKey: t, Reason: reason[key],
				})
			}
		}

		groupKeys := make([]string, 0, len(groups))
		for k := range groups {
			groupKeys = append(groupKeys, k)
		}
		sort.Strings(groupKeys)
		for _, key := range groupKeys {
			members := groups[key]
			sort.SliceStable(members, func(i, j int) bool {
				ri := kindSourceRank(kind, members[i].Source)
				rj := kindSourceRank(kind, members[j].Source)
				if ri != rj {
					return ri < rj
				}
				return members[i].UID < members[j].UID
			})
			g := &alignedGroup{
				Kind: kind, Key: key, Members: members, Rules: rules[key],
			}
			g.PrimarySource = members[0].Source
			g.GameVersion = members[0].GameVersion
			g.Name = members[0].RawName
			g.Slug = members[0].Slug
			g.UUID = entityExtraUUID(members[0])
			if kind == "ship" && !hasManufacturerPrefix(g.Name) {
				for _, m := range members {
					if hasManufacturerPrefix(m.RawName) {
						g.Name = m.RawName
						break
					}
				}
			}
			for _, m := range members {
				if g.Slug == "" {
					g.Slug = m.Slug
				}
				if g.UUID == "" {
					g.UUID = entityExtraUUID(m)
				}
				if zh := zhBySrc[srcKey{m.Source, m.Kind, m.UID}]; zh != "" && g.DisplayZH == "" {
					g.DisplayZH = zh
				}
			}
			if g.DisplayZH == "" {
				for _, m := range members {
					if zh := zhBySrc[srcKey{m.Source, m.Kind, m.UID}]; zh != "" {
						g.DisplayZH = zh
						break
					}
				}
			}
			// Drop pseudo/empty entities: localization-only descriptions and any
			// low-signal row (uex/seed/alias shell) with no facts, relations,
			// prices or docs. Factions stay as reference data.
			hasData := false
			for _, m := range members {
				if dataKeys[srcKey{m.Source, m.Kind, m.UID}] {
					hasData = true
					break
				}
			}
			if !hasData {
				localizationOnly := true
				for _, m := range members {
					if m.Source != "localization" {
						localizationOnly = false
						break
					}
				}
				if localizationOnly || kind != "faction" {
					reason := "no_evidence"
					if localizationOnly {
						reason = "localization_pseudo_entity"
					}
					for _, m := range members {
						res.Dropped = append(res.Dropped, droppedEntity{
							Kind: kind, Name: m.RawName, Source: m.Source, Reason: reason,
						})
					}
					continue
				}
			}
			res.Groups = append(res.Groups, g)
		}
	}

	// Insert canonical entities in deterministic order.
	for i, g := range res.Groups {
		now := utcNow()
		r, err := tx.Exec(`
			INSERT INTO entities (kind, canonical_key, canonical_name, display_zh, slug, uuid, primary_source, game_version, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, g.Kind, g.Key, g.Name, nullStr(g.DisplayZH), nullStr(g.Slug), nullStr(g.UUID), g.PrimarySource, g.GameVersion, now)
		if err != nil {
			return nil, fmt.Errorf("insert entity %s/%s: %w", g.Kind, g.Key, err)
		}
		id, err := r.LastInsertId()
		if err != nil {
			return nil, err
		}
		g.ID = id
		res.ByKey[g.Kind+"/"+g.Key] = id
		for _, m := range g.Members {
			res.BySrc[srcKey{m.Source, m.Kind, m.UID}] = g
		}
		_ = i
	}

	// Merge memory is always rebuilt from scratch so removed/renamed variants do
	// not keep stale forced merges alive.
	if _, err := tx.Exec("DELETE FROM entity_merge_map"); err != nil {
		return nil, err
	}
	if len(res.Merges) > 0 {
		stmt, err := tx.Prepare("INSERT OR REPLACE INTO entity_merge_map (kind, source_key, target_key, reason) VALUES (?, ?, ?, ?)")
		if err != nil {
			return nil, err
		}
		for _, m := range res.Merges {
			if _, err := stmt.Exec(m.Kind, m.SourceKey, m.TargetKey, m.Reason); err != nil {
				stmt.Close()
				return nil, err
			}
		}
		stmt.Close()
	}
	return res, nil
}

func hasManufacturerPrefix(name string) bool {
	_, ok := ShipShortKey(name)
	return ok
}

func entityExtraUUID(e stagedEntity) string {
	text := strings.TrimSpace(e.Extra)
	if text == "" {
		return ""
	}
	if !strings.HasPrefix(text, "{") {
		return text // write-time staging stores the raw uuid directly
	}
	var extra map[string]any
	if err := json.Unmarshal([]byte(text), &extra); err != nil {
		return ""
	}
	return strings.TrimSpace(anyString(extra["uuid"]))
}

func anyString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// preferredZhAliases picks the best Chinese display name per staged entity:
// seed slang wins, then localization, then the shortest candidate.
func preferredZhAliases(aliases []stagedAlias) map[srcKey]string {
	type candidate struct {
		name   string
		source string
	}
	best := map[srcKey]candidate{}
	for _, a := range aliases {
		if a.Lang != "zh" || a.Alias == "" || a.Alias == a.EnName {
			continue
		}
		key := srcKey{a.Source, a.Kind, a.SourceUID}
		rank := 2
		switch a.Source {
		case "seed":
			rank = 0
		case "localization":
			rank = 1
		}
		cur, ok := best[key]
		if !ok || rank < sourceRankOf(cur.source) || (rank == sourceRankOf(cur.source) && len(a.Alias) < len(cur.name)) {
			best[key] = candidate{name: a.Alias, source: a.Source}
		}
	}
	out := map[srcKey]string{}
	for k, v := range best {
		out[k] = v.name
	}
	return out
}

func sourceRankOf(source string) int {
	switch source {
	case "seed":
		return 0
	case "localization":
		return 1
	default:
		return 2
	}
}
