package ingest

import (
	"database/sql"
	"sort"
	"strings"
)

func rebuildAliases(tx *sql.Tx, aliases []stagedAlias, align *alignResult) (int, error) {
	type aliasKey struct {
		Entity int64
		Alias  string
		Lang   string
	}
	bestAlias := map[aliasKey]stagedAlias{}
	for _, a := range aliases {
		group := align.BySrc[srcKey{a.Source, a.Kind, a.SourceUID}]
		if group == nil {
			continue
		}
		alias := strings.TrimSpace(a.Alias)
		en := strings.TrimSpace(a.EnName)
		if alias == "" || en == "" || (alias == group.Name && a.Lang == "en") {
			continue
		}
		k := aliasKey{Entity: group.ID, Alias: alias, Lang: a.Lang}
		cur, ok := bestAlias[k]
		if !ok || kindSourceRank(group.Kind, a.Source) < kindSourceRank(group.Kind, cur.Source) {
			bestAlias[k] = a
		}
	}
	stmt, err := tx.Prepare("INSERT OR IGNORE INTO aliases (entity_id, alias, lang, source) VALUES (?, ?, ?, ?)")
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	keys := make([]aliasKey, 0, len(bestAlias))
	for k := range bestAlias {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Entity != keys[j].Entity {
			return keys[i].Entity < keys[j].Entity
		}
		return keys[i].Alias < keys[j].Alias
	})
	count := 0
	for _, k := range keys {
		if _, err := stmt.Exec(k.Entity, k.Alias, k.Lang, bestAlias[k].Source); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func rebuildFacts(tx *sql.Tx, facts []stagedFact, align *alignResult, activeVer string) (int, error) {
	type factKey struct {
		Entity int64
		Key    string
	}
	bestFact := map[factKey]stagedFact{}
	for _, f := range facts {
		group := align.BySrc[srcKey{f.Source, f.Kind, f.UID}]
		if group == nil {
			continue
		}
		key := canonicalFactKey(f.Key)
		if key == "" || (f.ValueText == "" && f.ValueNum == nil) {
			continue
		}
		k := factKey{Entity: group.ID, Key: key}
		cur, ok := bestFact[k]
		if !ok {
			bestFact[k] = f
			continue
		}
		// Version-aware arbitration by volatility class; on ties prefer a non-null numeric value.
		vol := factVolatility(group.Kind, key)
		cmp := preferCandidate(group.Kind, vol, f.Source, f.GameVersion, cur.Source, cur.GameVersion, activeVer)
		if cmp < 0 || (cmp == 0 && cur.ValueNum == nil && f.ValueNum != nil) {
			bestFact[k] = f
		}
	}
	stmt, err := tx.Prepare(`
		INSERT INTO facts (entity_id, key, value_text, value_num, unit, source, game_version)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	keys := make([]factKey, 0, len(bestFact))
	for k := range bestFact {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Entity != keys[j].Entity {
			return keys[i].Entity < keys[j].Entity
		}
		return keys[i].Key < keys[j].Key
	})
	count := 0
	for _, k := range keys {
		f := bestFact[k]
		var num any
		if f.ValueNum != nil {
			num = *f.ValueNum
		}
		if _, err := stmt.Exec(k.Entity, k.Key, nullStr(f.ValueText), num, nullStr(f.Unit), f.Source, f.GameVersion); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func isGroupArbitratedRelation(relType string) bool {
	switch relType {
	case "blueprint_requires", "pool_contains_blueprint", "mission_reward_blueprint_pool":
		return true
	default:
		return false
	}
}

func rebuildRelations(tx *sql.Tx, rels []stagedRelation, align *alignResult, activeVer string) (int, error) {
	// For complete-set high-volatility relations (e.g. a blueprint's recipe),
	// arbitrate at the (from_id, rel_type) group level first so stale ingredients
	// from an older patch source (e.g. 4.10.3 scw_blueprint) are never blended
	// with a newer patch recipe (e.g. 5.0.0 sccraft).
	type groupKey struct {
		From int64
		Type string
	}
	type groupWinner struct {
		Source      string
		GameVersion string
	}
	winners := map[groupKey]groupWinner{}
	for _, r := range rels {
		if !isGroupArbitratedRelation(r.RelType) {
			continue
		}
		from := align.BySrc[srcKey{r.Source, r.FromKind, r.FromUID}]
		to := align.BySrc[srcKey{r.Source, r.ToKind, r.ToUID}]
		if from == nil || to == nil || from.ID == to.ID {
			continue
		}
		gk := groupKey{From: from.ID, Type: r.RelType}
		cur, ok := winners[gk]
		if !ok || preferCandidate(from.Kind, relationVolatility(r.RelType), r.Source, r.GameVersion, cur.Source, cur.GameVersion, activeVer) < 0 {
			winners[gk] = groupWinner{Source: r.Source, GameVersion: r.GameVersion}
		}
	}

	type relKey struct {
		From int64
		To   int64
		Type string
	}
	bestRel := map[relKey]stagedRelation{}
	for _, r := range rels {
		from := align.BySrc[srcKey{r.Source, r.FromKind, r.FromUID}]
		to := align.BySrc[srcKey{r.Source, r.ToKind, r.ToUID}]
		if from == nil || to == nil || from.ID == to.ID {
			continue
		}
		if isGroupArbitratedRelation(r.RelType) {
			if w, ok := winners[groupKey{From: from.ID, Type: r.RelType}]; ok && r.Source != w.Source {
				continue
			}
		}
		k := relKey{From: from.ID, To: to.ID, Type: r.RelType}
		cur, ok := bestRel[k]
		if !ok || preferCandidate(from.Kind, relationVolatility(r.RelType), r.Source, r.GameVersion, cur.Source, cur.GameVersion, activeVer) < 0 {
			bestRel[k] = r
		}
	}
	stmt, err := tx.Prepare(`
		INSERT INTO relations (from_id, to_id, rel_type, qty, meta_json, source, game_version)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	keys := make([]relKey, 0, len(bestRel))
	for k := range bestRel {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].From != keys[j].From {
			return keys[i].From < keys[j].From
		}
		if keys[i].To != keys[j].To {
			return keys[i].To < keys[j].To
		}
		return keys[i].Type < keys[j].Type
	})
	count := 0
	for _, k := range keys {
		r := bestRel[k]
		var qty any
		if r.Qty != nil {
			qty = *r.Qty
		}
		if _, err := stmt.Exec(k.From, k.To, k.Type, qty, nullStr(r.Meta), r.Source, r.GameVersion); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func rebuildPrices(tx *sql.Tx, prices []stagedPrice, align *alignResult, activeVer string) (int, error) {
	// Keep one winning quote per (commodity, terminal, side) preferring the
	// newest game version and latest reported_at so cross-major prices (e.g.
	// 4.x vs 5.0) are never mixed when computing min_buy_price or trade routes.
	type priceKey struct {
		Commodity int64
		Terminal  int64
		Side      string
	}
	best := map[priceKey]stagedPrice{}
	for _, p := range prices {
		item := align.BySrc[srcKey{p.Source, p.ItemKind, p.ItemUID}]
		terminal := align.BySrc[srcKey{p.Source, "terminal", p.TerminalUID}]
		if item == nil || terminal == nil {
			continue
		}
		k := priceKey{Commodity: item.ID, Terminal: terminal.ID, Side: p.Side}
		cur, ok := best[k]
		if !ok {
			best[k] = p
			continue
		}
		cmp := preferCandidate(item.Kind, volHigh, p.Source, p.GameVersion, cur.Source, cur.GameVersion, activeVer)
		if cmp < 0 || (cmp == 0 && p.ReportedAt > cur.ReportedAt) {
			best[k] = p
		}
	}
	stmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO prices (
		  commodity_entity_id, terminal_entity_id, side, price, scu_available,
		  reported_at, source, game_version
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	keys := make([]priceKey, 0, len(best))
	for k := range best {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].Commodity != keys[j].Commodity {
			return keys[i].Commodity < keys[j].Commodity
		}
		if keys[i].Terminal != keys[j].Terminal {
			return keys[i].Terminal < keys[j].Terminal
		}
		return keys[i].Side < keys[j].Side
	})
	count := 0
	for _, k := range keys {
		p := best[k]
		var scu any
		if p.SCU != nil {
			scu = *p.SCU
		}
		res, err := stmt.Exec(k.Commodity, k.Terminal, k.Side, p.Price, scu, nullStr(p.ReportedAt), p.Source, p.GameVersion)
		if err != nil {
			return count, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			count++
		}
	}
	return count, nil
}

func rebuildDocuments(tx *sql.Tx, docs []stagedDoc, align *alignResult) (int, error) {
	stmt, err := tx.Prepare(`
		INSERT INTO documents (entity_id, title, url, body, source, game_version)
		VALUES (?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	count := 0
	for _, d := range docs {
		var entityID any
		if d.TargetKind != "" {
			if g := align.BySrc[srcKey{d.Source, d.TargetKind, d.SourceUID}]; g != nil {
				entityID = g.ID
			}
		}
		if entityID == nil {
			if id, ok := resolveDocTarget(align, d); ok {
				entityID = id
			}
		}
		gv := d.GameVersion
		if d.Source == patchNotesSource && (gv == "" || gv == patchNotesGameVersion) {
			if parsed := extractPatchNoteVersion(d.Title); parsed != "" {
				gv = parsed
			}
		}
		if _, err := stmt.Exec(entityID, d.Title, nullStr(d.URL), d.Body, d.Source, gv); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func rebuildEntitySources(tx *sql.Tx, groups []*alignedGroup) error {
	stmt, err := tx.Prepare(`
		INSERT OR REPLACE INTO entity_sources (entity_id, source, source_uid, raw_name, game_version, match_rule)
		VALUES (?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, g := range groups {
		for _, m := range g.Members {
			rule := g.Rules[srcKey{m.Source, m.Kind, m.UID}]
			if rule == "" {
				rule = "exact_name"
			}
			if _, err := stmt.Exec(g.ID, m.Source, m.UID, m.RawName, m.GameVersion, rule); err != nil {
				return err
			}
		}
	}
	return nil
}
