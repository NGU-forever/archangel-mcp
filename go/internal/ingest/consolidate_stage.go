package ingest

import (
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
)

// stageAllFiltered exports canonical rows for one source (empty = all sources)
// into src_* tables. Each row keeps its original source, source uid, version and
// provenance so consolidate can rebuild without losing traceability.
func stageAllFiltered(tx *sql.Tx, only string) (stagedData, error) {
	if err := clearStagingTables(tx, only); err != nil {
		return stagedData{}, err
	}
	ents, err := loadEntityRows(tx)
	if err != nil {
		return stagedData{}, err
	}
	lineage, err := loadLineageMap(tx)
	if err != nil {
		return stagedData{}, err
	}
	srcOf, err := collectEntitySources(tx, only)
	if err != nil {
		return stagedData{}, err
	}

	entityByID, uidByEntitySource, err := stageEntities(tx, ents, lineage, srcOf, only)
	if err != nil {
		return stagedData{}, err
	}
	data := stagedData{}
	if data.Entities, err = queryStagedEntities(tx); err != nil {
		return stagedData{}, err
	}
	uidOf := makeUIDLookup(entityByID, uidByEntitySource, lineage)
	if err := stageFacts(tx, entityByID, uidOf, only); err != nil {
		return stagedData{}, err
	}
	if err := stageAliases(tx, uidOf, only); err != nil {
		return stagedData{}, err
	}
	data.Aliases = loadStagedAliases(tx)
	data.Facts = loadStagedFacts(tx)
	if data.Relations, err = stageRelations(tx, uidOf, only); err != nil {
		return stagedData{}, err
	}
	if data.Prices, err = stagePrices(tx, uidOf, only); err != nil {
		return stagedData{}, err
	}
	data.Docs = stageDocuments(tx, uidOf, only)
	if err := stageSnapshots(tx); err != nil {
		return stagedData{}, err
	}
	return data, nil
}

func clearStagingTables(tx *sql.Tx, only string) error {
	for _, table := range []string{
		"src_snapshots", "src_entities", "src_aliases", "src_facts",
		"src_relations", "src_prices", "src_documents",
	} {
		if only == "" {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE source = ?", only); err != nil {
			return err
		}
	}
	return nil
}

func loadEntityRows(tx *sql.Tx) ([]entityRow, error) {
	var ents []entityRow
	rows, err := tx.Query("SELECT id, kind, canonical_name, COALESCE(slug, ''), COALESCE(uuid, ''), game_version, primary_source FROM entities ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e entityRow
		if err := rows.Scan(&e.ID, &e.Kind, &e.Name, &e.Slug, &e.UUID, &e.GameVersion, &e.Primary); err != nil {
			return nil, err
		}
		ents = append(ents, e)
	}
	return ents, rows.Err()
}

func loadLineageMap(tx *sql.Tx) (map[int64]map[string]string, error) {
	lineage := map[int64]map[string]string{}
	rows, err := tx.Query("SELECT entity_id, source, source_uid FROM entity_sources")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var source, uid string
		if err := rows.Scan(&id, &source, &uid); err != nil {
			return nil, err
		}
		if lineage[id] == nil {
			lineage[id] = map[string]string{}
		}
		lineage[id][source] = uid
	}
	return lineage, rows.Err()
}

func collectEntitySources(tx *sql.Tx, only string) (map[int64]map[string]struct{}, error) {
	srcOf := map[int64]map[string]struct{}{}
	for _, q := range []string{
		"SELECT DISTINCT entity_id, source FROM facts",
		"SELECT DISTINCT entity_id, source FROM aliases",
		"SELECT DISTINCT from_id, source FROM relations",
		"SELECT DISTINCT to_id, source FROM relations",
		"SELECT DISTINCT commodity_entity_id, source FROM prices",
		"SELECT DISTINCT terminal_entity_id, source FROM prices",
		"SELECT DISTINCT entity_id, source FROM documents WHERE entity_id IS NOT NULL",
	} {
		rs, err := tx.Query(q)
		if err != nil {
			return nil, err
		}
		for rs.Next() {
			var id int64
			var source string
			if err := rs.Scan(&id, &source); err != nil {
				rs.Close()
				return nil, err
			}
			if id == 0 || source == "" || (only != "" && source != only) {
				continue
			}
			if srcOf[id] == nil {
				srcOf[id] = map[string]struct{}{}
			}
			srcOf[id][source] = struct{}{}
		}
		if err := rs.Err(); err != nil {
			rs.Close()
			return nil, err
		}
		rs.Close()
	}
	return srcOf, nil
}

func stageEntities(tx *sql.Tx, ents []entityRow, lineage map[int64]map[string]string, srcOf map[int64]map[string]struct{}, only string) (map[int64]entityRow, map[int64]map[string]string, error) {
	entityByID := map[int64]entityRow{}
	uidByEntitySource := map[int64]map[string]string{}
	stmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO src_entities (source, source_uid, kind, raw_name, slug, game_version, extra_json)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		return nil, nil, err
	}
	defer stmt.Close()

	for _, e := range ents {
		entityByID[e.ID] = e
		rawExtra, _ := json.Marshal(map[string]any{"uuid": e.UUID, "primary_source": e.Primary})
		extra := string(rawExtra)
		for _, source := range sortedEntitySources(e, srcOf[e.ID], lineage[e.ID]) {
			if only != "" && source != only {
				continue
			}
			uid := e.UIDFallback(source, lineage, entityRowUID)
			if uid == "" {
				continue
			}
			if uidByEntitySource[e.ID] == nil {
				uidByEntitySource[e.ID] = map[string]string{}
			}
			uidByEntitySource[e.ID][source] = uid
			if _, err := stmt.Exec(source, uid, e.Kind, e.Name, nullStr(e.Slug), e.GameVersion, extra); err != nil {
				return nil, nil, err
			}
		}
	}
	return entityByID, uidByEntitySource, nil
}

func sortedEntitySources(e entityRow, fromData map[string]struct{}, fromLineage map[string]string) []string {
	sources := map[string]struct{}{}
	for s := range fromData {
		sources[s] = struct{}{}
	}
	for s := range fromLineage {
		sources[s] = struct{}{}
	}
	if len(sources) == 0 {
		if e.Primary != "" {
			sources[e.Primary] = struct{}{}
		} else {
			sources["unknown"] = struct{}{}
		}
	}
	out := make([]string, 0, len(sources))
	for s := range sources {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func queryStagedEntities(tx *sql.Tx) ([]stagedEntity, error) {
	rows, err := tx.Query("SELECT source, source_uid, kind, raw_name, COALESCE(slug, ''), game_version, COALESCE(extra_json, '') FROM src_entities")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []stagedEntity
	for rows.Next() {
		var e stagedEntity
		if err := rows.Scan(&e.Source, &e.UID, &e.Kind, &e.RawName, &e.Slug, &e.GameVersion, &e.Extra); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func makeUIDLookup(entityByID map[int64]entityRow, uidByEntitySource map[int64]map[string]string, lineage map[int64]map[string]string) func(int64, string) string {
	return func(entityID int64, source string) string {
		if m := uidByEntitySource[entityID]; m != nil {
			if uid := m[source]; uid != "" {
				return uid
			}
		}
		if e, ok := entityByID[entityID]; ok {
			return e.UIDFallback(source, lineage, entityRowUID)
		}
		return ""
	}
}

func stageFacts(tx *sql.Tx, entityByID map[int64]entityRow, uidOf func(int64, string) string, only string) error {
	rows, err := tx.Query("SELECT entity_id, key, COALESCE(value_text, ''), value_num, COALESCE(unit, ''), source, game_version FROM facts")
	if err != nil {
		return err
	}
	defer rows.Close()
	stmt, err := tx.Prepare("INSERT INTO src_facts (source, kind, source_uid, key, value_text, value_num, unit, game_version) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for rows.Next() {
		var eid int64
		var key, text, unit, source, gv string
		var num sql.NullFloat64
		if err := rows.Scan(&eid, &key, &text, &num, &unit, &source, &gv); err != nil {
			return err
		}
		e, ok := entityByID[eid]
		if !ok || (only != "" && source != only) {
			continue
		}
		uid := uidOf(eid, source)
		if uid == "" {
			continue
		}
		var numPtr *float64
		if num.Valid {
			v := num.Float64
			numPtr = &v
		}
		if _, err := stmt.Exec(source, e.Kind, uid, key, nullStr(text), numPtr, nullStr(unit), gv); err != nil {
			return err
		}
	}
	return rows.Err()
}

func stageAliases(tx *sql.Tx, uidOf func(int64, string) string, only string) error {
	rows, err := tx.Query(`
		SELECT a.source, e.kind, a.alias, a.lang, e.canonical_name, e.id
		FROM aliases a JOIN entities e ON e.id = a.entity_id
	`)
	if err != nil {
		return err
	}
	defer rows.Close()
	stmt, err := tx.Prepare("INSERT OR IGNORE INTO src_aliases (source, kind, source_uid, en_name, alias, lang) VALUES (?, ?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for rows.Next() {
		var source, kind, alias, lang, en string
		var eid int64
		if err := rows.Scan(&source, &kind, &alias, &lang, &en, &eid); err != nil {
			return err
		}
		if only != "" && source != only {
			continue
		}
		uid := uidOf(eid, source)
		if uid == "" {
			continue
		}
		if _, err := stmt.Exec(source, kind, uid, en, alias, lang); err != nil {
			return err
		}
	}
	return rows.Err()
}

func entityRowUID(e entityRow) string {
	if s := strings.TrimSpace(e.UUID); s != "" {
		return s
	}
	if s := strings.TrimSpace(e.Slug); s != "" {
		return s
	}
	key := NormalizeCanonicalKey(e.Kind, e.Name)
	if key == "" {
		key = strings.ToLower(strings.TrimSpace(e.Name))
	}
	return "name:" + key
}

func (e entityRow) UIDFallback(source string, lineage map[int64]map[string]string, entityUID func(entityRow) string) string {
	if m := lineage[e.ID]; m != nil {
		if uid := m[source]; uid != "" {
			return uid
		}
	}
	return entityUID(e)
}
