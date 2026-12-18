package ingest

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
)

func collectDataKeys(data stagedData) map[srcKey]bool {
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
	return dataKeys
}

func indexStagedByKind(entities []stagedEntity) map[string]map[string][]stagedEntity {
	byKind := map[string]map[string][]stagedEntity{}
	for _, e := range entities {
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
	return byKind
}

func resolveKindTargets(kind string, keys []string, variants map[string][]stagedEntity, mergeMap, overrides map[string]map[string]string, keepSeparate map[string]bool, res *alignResult) (map[string]string, map[string]string) {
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
		resolveShipShortKeys(kind, keys, variants, fullByShort, moduleKeys, keepSeparate, target, reason, res)
	}
	return target, reason
}

func resolveShipShortKeys(kind string, keys []string, variants map[string][]stagedEntity, fullByShort map[string][]string, moduleKeys, keepSeparate map[string]bool, target, reason map[string]string, res *alignResult) {
	for _, key := range keys {
		if target[key] != key || moduleKeys[key] || keepSeparate[key] {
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

func buildAlignedGroup(kind, key string, members []stagedEntity, rules map[srcKey]string, zhBySrc map[srcKey]string, dataKeys map[srcKey]bool, activeVer string, res *alignResult) *alignedGroup {
	sort.SliceStable(members, func(i, j int) bool {
		if c := preferCandidate(kind, volMedium, members[i].Source, members[i].GameVersion, members[j].Source, members[j].GameVersion, activeVer); c != 0 {
			return c < 0
		}
		return members[i].UID < members[j].UID
	})
	g := &alignedGroup{
		Kind: kind, Key: key, Members: members, Rules: rules,
		PrimarySource: members[0].Source,
		GameVersion:   members[0].GameVersion,
		Name:          members[0].RawName,
		Slug:          members[0].Slug,
		UUID:          entityExtraUUID(members[0]),
	}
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
	if !groupHasEvidence(kind, members, dataKeys, res) {
		return nil
	}
	return g
}

func groupHasEvidence(kind string, members []stagedEntity, dataKeys map[srcKey]bool, res *alignResult) bool {
	for _, m := range members {
		if dataKeys[srcKey{m.Source, m.Kind, m.UID}] {
			return true
		}
	}
	localizationOnly := true
	for _, m := range members {
		if m.Source != "localization" {
			localizationOnly = false
			break
		}
	}
	if !localizationOnly && kind == "faction" {
		return true
	}
	reason := "no_evidence"
	if localizationOnly {
		reason = "localization_pseudo_entity"
	}
	for _, m := range members {
		res.Dropped = append(res.Dropped, droppedEntity{
			Kind: kind, Name: m.RawName, Source: m.Source, Reason: reason,
		})
	}
	return false
}

func insertAlignedEntities(tx *sql.Tx, res *alignResult) error {
	for _, g := range res.Groups {
		now := utcNow()
		r, err := tx.Exec(`
			INSERT INTO entities (kind, canonical_key, canonical_name, display_zh, slug, uuid, primary_source, game_version, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, g.Kind, g.Key, g.Name, nullStr(g.DisplayZH), nullStr(g.Slug), nullStr(g.UUID), g.PrimarySource, g.GameVersion, now)
		if err != nil {
			return fmt.Errorf("insert entity %s/%s: %w", g.Kind, g.Key, err)
		}
		id, err := r.LastInsertId()
		if err != nil {
			return err
		}
		g.ID = id
		res.ByKey[g.Kind+"/"+g.Key] = id
		for _, m := range g.Members {
			res.BySrc[srcKey{m.Source, m.Kind, m.UID}] = g
		}
	}
	return nil
}

func writeMergeMap(tx *sql.Tx, merges []mergeDecision) error {
	// Merge memory is always rebuilt from scratch so removed/renamed variants do
	// not keep stale forced merges alive.
	if _, err := tx.Exec("DELETE FROM entity_merge_map"); err != nil {
		return err
	}
	if len(merges) == 0 {
		return nil
	}
	stmt, err := tx.Prepare("INSERT OR REPLACE INTO entity_merge_map (kind, source_key, target_key, reason) VALUES (?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, m := range merges {
		if _, err := stmt.Exec(m.Kind, m.SourceKey, m.TargetKey, m.Reason); err != nil {
			return err
		}
	}
	return nil
}
