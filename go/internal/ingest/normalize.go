package ingest

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

func utcNow() string {
	return time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
}

func StartRun(conn DBTX, source string, gameVersion string) (int64, error) {
	res, err := conn.Exec("INSERT INTO ingest_runs (source, game_version, started_at, status) VALUES (?, ?, ?, 'running')", source, nullStr(gameVersion), utcNow())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func FinishRun(conn DBTX, runID int64, status string, rowCount *int, notes, gameVersion string) error {
	if gameVersion != "" {
		_, err := conn.Exec(
			"UPDATE ingest_runs SET finished_at = ?, status = ?, row_count = ?, notes = ?, game_version = ? WHERE id = ?",
			utcNow(), status, rowCount, nullStr(notes), gameVersion, runID,
		)
		return err
	}
	_, err := conn.Exec(
		"UPDATE ingest_runs SET finished_at = ?, status = ?, row_count = ?, notes = ? WHERE id = ?",
		utcNow(), status, rowCount, nullStr(notes), runID,
	)
	return err
}

// UpsertEntity writes one canonical entity. Identity is (kind, canonical_key);
// game_version is only freshness metadata, so the six sources can no longer
// create one island per version.
func UpsertEntity(conn DBTX, kind, canonicalName, gameVersion, slug, uuid string) (int64, error) {
	name := CanonicalDisplayName(canonicalName)
	if name == "" {
		name = strings.TrimSpace(canonicalName)
	}
	key := NormalizeCanonicalKey(kind, name)
	now := utcNow()

	var id sql.NullInt64
	if key != "" {
		err := conn.QueryRow(
			"SELECT id FROM entities WHERE kind = ? AND canonical_key = ? ORDER BY id LIMIT 1",
			kind, key,
		).Scan(&id)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
	}
	if !id.Valid && uuid != "" {
		err := conn.QueryRow(
			"SELECT id FROM entities WHERE kind = ? AND uuid = ? ORDER BY id LIMIT 1",
			kind, uuid,
		).Scan(&id)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
	}
	if !id.Valid {
		err := conn.QueryRow(
			"SELECT id FROM entities WHERE kind = ? AND canonical_name = ? COLLATE NOCASE ORDER BY id LIMIT 1",
			kind, name,
		).Scan(&id)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
	}
	if id.Valid {
		_, err := conn.Exec(
			"UPDATE entities SET canonical_name = ?, canonical_key = ?, slug = COALESCE(?, slug), uuid = COALESCE(NULLIF(uuid, ''), ?), updated_at = ? WHERE id = ?",
			name, key, nullStr(slug), nullStr(uuid), now, id.Int64,
		)
		return id.Int64, err
	}

	res, err := conn.Exec(
		"INSERT INTO entities (kind, canonical_key, canonical_name, slug, uuid, game_version, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		kind, key, name, nullStr(slug), nullStr(uuid), gameVersion, now,
	)
	if err == nil {
		return res.LastInsertId()
	}
	// IntegrityError path: re-select by uuid then by canonical key.
	if uuid != "" {
		if err2 := conn.QueryRow(
			"SELECT id FROM entities WHERE kind = ? AND uuid = ? ORDER BY id LIMIT 1",
			kind, uuid,
		).Scan(&id); err2 == nil && id.Valid {
			return id.Int64, nil
		}
	}
	if err2 := conn.QueryRow(
		"SELECT id FROM entities WHERE kind = ? AND canonical_key = ? ORDER BY id LIMIT 1",
		kind, key,
	).Scan(&id); err2 == nil && id.Valid {
		return id.Int64, nil
	}
	return 0, fmt.Errorf("upsert entity: %w", err)
}

func UpsertAlias(conn DBTX, entityID int64, alias, lang, source string) error {
	_, err := conn.Exec(
		"INSERT INTO aliases (entity_id, alias, lang, source) VALUES (?, ?, ?, ?) ON CONFLICT(entity_id, alias, lang, source) DO NOTHING",
		entityID, alias, lang, source,
	)
	if err != nil || source == "" || alias == "" {
		return err
	}
	if err := stageEntityRef(conn, source, entityID, ""); err != nil {
		return err
	}
	_, err = conn.Exec(
		"INSERT OR IGNORE INTO src_aliases (source, kind, source_uid, en_name, alias, lang) "+
			"SELECT ?, kind, "+stagedUIDFor("entities")+", canonical_name, ?, ? FROM entities WHERE id = ?",
		source, alias, lang, entityID,
	)
	return err
}

// stagedUIDFor derives a stable per-source uid for an aliased entity row.
func stagedUIDFor(alias string) string {
	return "COALESCE(NULLIF(" + alias + ".uuid, ''), NULLIF(" + alias + ".slug, ''), 'name:' || lower(" + alias + ".canonical_name))"
}

// ClearStagedSource drops one source's staging snapshot so the next sync writes
// a clean, current copy (raw losers included). Other sources are untouched.
func ClearStagedSource(conn DBTX, source string) error {
	for _, table := range []string{
		"src_entities", "src_aliases", "src_facts", "src_relations", "src_prices", "src_documents",
	} {
		if _, err := conn.Exec("DELETE FROM "+table+" WHERE source = ?", source); err != nil {
			return err
		}
	}
	return nil
}

// stageEntityRef mirrors an entity into src_entities for one source, recording
// the syncing source's own gameVersion instead of inheriting another source's
// game_version from entities. When gameVersion is empty (e.g. aliases without
// a version argument), an existing non-empty staged game_version is preserved.
func stageEntityRef(conn DBTX, source string, entityID int64, gameVersion string) error {
	_, err := conn.Exec(
		"INSERT INTO src_entities (source, source_uid, kind, raw_name, slug, game_version, extra_json) "+
			"SELECT ?, "+stagedUIDFor("entities")+", kind, canonical_name, slug, COALESCE(NULLIF(?, ''), game_version), COALESCE(uuid, '') "+
			"FROM entities WHERE id = ? "+
			"ON CONFLICT(source, kind, source_uid) DO UPDATE SET game_version = excluded.game_version "+
			"WHERE ? != '' AND (src_entities.game_version = '' OR src_entities.game_version != excluded.game_version)",
		source, gameVersion, entityID, gameVersion,
	)
	return err
}

func stageFactRow(conn DBTX, source string, entityID int64, key, valueText string, valueNum *float64, unit, gameVersion string) error {
	if err := stageEntityRef(conn, source, entityID, gameVersion); err != nil {
		return err
	}
	// Keep one staged row per (source, kind, source_uid, key) so repeated
	// UpsertFact calls within a single sync do not pile up duplicates.
	if _, err := conn.Exec(
		"DELETE FROM src_facts WHERE source = ? AND key = ? AND (kind, source_uid) IN "+
			"(SELECT kind, "+stagedUIDFor("entities")+" FROM entities WHERE id = ?)",
		source, key, entityID,
	); err != nil {
		return err
	}
	var num any
	if valueNum != nil {
		num = *valueNum
	}
	_, err := conn.Exec(
		"INSERT INTO src_facts (source, kind, source_uid, key, value_text, value_num, unit, game_version) "+
			"SELECT ?, kind, "+stagedUIDFor("entities")+", ?, ?, ?, ?, ? FROM entities WHERE id = ?",
		source, key, nullStr(valueText), num, nullStr(unit), gameVersion, entityID,
	)
	return err
}

func stageRelationRow(conn DBTX, source string, fromID, toID int64, relType string, qty *float64, metaJSON, gameVersion string) error {
	if err := stageEntityRef(conn, source, fromID, gameVersion); err != nil {
		return err
	}
	if err := stageEntityRef(conn, source, toID, gameVersion); err != nil {
		return err
	}
	var q any
	if qty != nil {
		q = *qty
	}
	_, err := conn.Exec(
		"INSERT INTO src_relations (source, from_kind, from_uid, rel_type, to_kind, to_uid, qty, meta_json, game_version) "+
			"SELECT ?, f.kind, "+stagedUIDFor("f")+", ?, t.kind, "+stagedUIDFor("t")+", ?, ?, ? "+
			"FROM entities f, entities t WHERE f.id = ? AND t.id = ?",
		source, relType, q, nullStr(metaJSON), gameVersion, fromID, toID,
	)
	return err
}

func stagePriceRow(conn DBTX, source string, itemID, terminalID int64, side string, price float64, scu *float64, reportedAt, gameVersion string) error {
	if err := stageEntityRef(conn, source, itemID, gameVersion); err != nil {
		return err
	}
	if err := stageEntityRef(conn, source, terminalID, gameVersion); err != nil {
		return err
	}
	var scuVal any
	if scu != nil {
		scuVal = *scu
	}
	_, err := conn.Exec(
		"INSERT OR REPLACE INTO src_prices (source, item_kind, item_uid, terminal_uid, side, price, scu_available, reported_at, game_version) "+
			"SELECT ?, c.kind, "+stagedUIDFor("c")+", "+stagedUIDFor("t")+", ?, ?, ?, ?, ? "+
			"FROM entities c, entities t WHERE c.id = ? AND t.id = ?",
		source, side, price, scuVal, nullStr(reportedAt), gameVersion, itemID, terminalID,
	)
	return err
}

func stageDocumentRow(conn DBTX, source string, entityID *int64, title, body, url, gameVersion string) error {
	if entityID != nil && *entityID != 0 {
		if err := stageEntityRef(conn, source, *entityID, gameVersion); err != nil {
			return err
		}
		_, err := conn.Exec(
			"INSERT OR REPLACE INTO src_documents (source, source_uid, target_kind, target_hint, title, url, body, game_version) "+
				"SELECT ?, "+stagedUIDFor("entities")+", kind, canonical_name, ?, ?, ?, ? FROM entities WHERE id = ?",
			source, title, nullStr(url), body, gameVersion, *entityID,
		)
		return err
	}
	_, err := conn.Exec(
		"INSERT OR REPLACE INTO src_documents (source, source_uid, target_kind, target_hint, title, url, body, game_version) "+
			"VALUES (?, ?, NULL, NULL, ?, ?, ?, ?)",
		source, "title:"+strings.ToLower(strings.TrimSpace(title)), title, nullStr(url), body, gameVersion,
	)
	return err
}

// ClearSourceFactsRelations removes all canonical facts and relations for one
// source regardless of game_version so upgrading (e.g. 4.10.3 -> 5.0.0) never
// leaves stale rows from the prior version alongside the new sync.
func ClearSourceFactsRelations(conn DBTX, source, _ string) error {
	if _, err := conn.Exec("DELETE FROM facts WHERE source = ?", source); err != nil {
		return err
	}
	_, err := conn.Exec("DELETE FROM relations WHERE source = ?", source)
	return err
}

func InsertRelation(conn DBTX, fromID, toID int64, relType, source, gameVersion string, qty *float64, metaJSON string) error {
	var q any
	if qty != nil {
		q = *qty
	}
	_, err := conn.Exec(
		"INSERT INTO relations (from_id, to_id, rel_type, qty, meta_json, source, game_version) VALUES (?, ?, ?, ?, ?, ?, ?)",
		fromID, toID, relType, q, nullStr(metaJSON), source, gameVersion,
	)
	if err != nil || source == "" {
		return err
	}
	return stageRelationRow(conn, source, fromID, toID, relType, qty, metaJSON, gameVersion)
}

func ReplacePrice(conn DBTX, commodityID, terminalID int64, side string, price float64, source, gameVersion string, ingestRunID int64, scuAvailable *float64, reportedAt string) error {
	var scu any
	if scuAvailable != nil {
		scu = *scuAvailable
	}
	_, err := conn.Exec(
		"INSERT INTO prices (commodity_entity_id, terminal_entity_id, side, price, scu_available, reported_at, source, game_version, ingest_run_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(commodity_entity_id, terminal_entity_id, side, source, game_version) DO UPDATE SET price = excluded.price, scu_available = excluded.scu_available, reported_at = excluded.reported_at, ingest_run_id = excluded.ingest_run_id",
		commodityID, terminalID, side, price, scu, nullStr(reportedAt), source, gameVersion, ingestRunID,
	)
	if err != nil || source == "" {
		return err
	}
	return stagePriceRow(conn, source, commodityID, terminalID, side, price, scuAvailable, reportedAt, gameVersion)
}

// UpsertFact keeps exactly one authoritative value per (entity, key, source):
// the newest ingest replaces the old row instead of accumulating one row per
// game version for the same canonical entity.
func UpsertFact(conn DBTX, entityID int64, key, source, gameVersion string, ingestRunID *int64, valueText string, valueNum *float64, unit string) error {
	if _, err := conn.Exec(
		"DELETE FROM facts WHERE entity_id = ? AND key = ? AND source = ?",
		entityID, key, source,
	); err != nil {
		return err
	}
	var run any
	if ingestRunID != nil {
		run = *ingestRunID
	}
	var num any
	if valueNum != nil {
		num = *valueNum
	}
	_, err := conn.Exec(
		"INSERT INTO facts (entity_id, key, value_text, value_num, unit, source, game_version, ingest_run_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		entityID, key, nullStr(valueText), num, nullStr(unit), source, gameVersion, run,
	)
	if err != nil || source == "" {
		return err
	}
	return stageFactRow(conn, source, entityID, key, valueText, valueNum, unit, gameVersion)
}

func ClearSourceDocuments(conn DBTX, source, _ string) error {
	_, err := conn.Exec("DELETE FROM documents WHERE source = ?", source)
	return err
}

func InsertDocument(conn DBTX, title, body, source, gameVersion string, ingestRunID int64, entityID *int64, url string) (int64, error) {
	var eid any
	if entityID != nil {
		eid = *entityID
	}
	res, err := conn.Exec(
		"INSERT INTO documents (entity_id, title, url, body, source, game_version, ingest_run_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
		eid, title, nullStr(url), body, source, gameVersion, ingestRunID,
	)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil || source == "" {
		return id, err
	}
	if err := stageDocumentRow(conn, source, entityID, title, body, url, gameVersion); err != nil {
		return id, err
	}
	return id, nil
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}
