package ingest

import (
	"database/sql"
	"strings"
)

func loadStagedAliases(tx *sql.Tx) []stagedAlias {
	var out []stagedAlias
	rows, err := tx.Query("SELECT source, kind, source_uid, en_name, alias, lang FROM src_aliases")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a stagedAlias
		if err := rows.Scan(&a.Source, &a.Kind, &a.SourceUID, &a.EnName, &a.Alias, &a.Lang); err == nil {
			out = append(out, a)
		}
	}
	return out
}

func loadStagedFacts(tx *sql.Tx) []stagedFact {
	var out []stagedFact
	rows, err := tx.Query("SELECT source, kind, source_uid, key, COALESCE(value_text, ''), value_num, COALESCE(unit, ''), game_version FROM src_facts")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var f stagedFact
		var num sql.NullFloat64
		if err := rows.Scan(&f.Source, &f.Kind, &f.UID, &f.Key, &f.ValueText, &num, &f.Unit, &f.GameVersion); err == nil {
			if num.Valid {
				v := num.Float64
				f.ValueNum = &v
			}
			out = append(out, f)
		}
	}
	return out
}

func stageRelations(tx *sql.Tx, uidOf func(int64, string) string, only string) ([]stagedRelation, error) {
	rows, err := tx.Query(`
		SELECT r.source, fe.kind, r.from_id, r.rel_type, te.kind, r.to_id, r.qty, COALESCE(r.meta_json, ''), r.game_version
		FROM relations r
		JOIN entities fe ON fe.id = r.from_id
		JOIN entities te ON te.id = r.to_id
	`)
	if err != nil {
		return nil, err
	}
	insert, err := tx.Prepare("INSERT INTO src_relations (source, from_kind, from_uid, rel_type, to_kind, to_uid, qty, meta_json, game_version) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		rows.Close()
		return nil, err
	}
	for rows.Next() {
		var r stagedRelation
		var fromID, toID int64
		var qty sql.NullFloat64
		if err := rows.Scan(&r.Source, &r.FromKind, &fromID, &r.RelType, &r.ToKind, &toID, &qty, &r.Meta, &r.GameVersion); err != nil {
			insert.Close()
			rows.Close()
			return nil, err
		}
		if only != "" && r.Source != only {
			continue
		}
		r.FromUID = uidOf(fromID, r.Source)
		r.ToUID = uidOf(toID, r.Source)
		if r.FromUID == "" || r.ToUID == "" {
			continue
		}
		if qty.Valid {
			v := qty.Float64
			r.Qty = &v
		}
		if _, err := insert.Exec(r.Source, r.FromKind, r.FromUID, r.RelType, r.ToKind, r.ToUID, r.Qty, nullStr(r.Meta), r.GameVersion); err != nil {
			insert.Close()
			rows.Close()
			return nil, err
		}
	}
	rows.Close()
	insert.Close()
	return loadStagedRelations(tx)
}

func stagePrices(tx *sql.Tx, uidOf func(int64, string) string, only string) ([]stagedPrice, error) {
	rows, err := tx.Query(`
		SELECT p.source, c.kind, p.commodity_entity_id, p.terminal_entity_id, p.side, p.price,
		       p.scu_available, COALESCE(p.reported_at, ''), p.game_version
		FROM prices p
		JOIN entities c ON c.id = p.commodity_entity_id
		JOIN entities t ON t.id = p.terminal_entity_id
	`)
	if err != nil {
		return nil, err
	}
	insert, err := tx.Prepare("INSERT OR IGNORE INTO src_prices (source, item_kind, item_uid, terminal_uid, side, price, scu_available, reported_at, game_version) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		rows.Close()
		return nil, err
	}
	for rows.Next() {
		var p stagedPrice
		var itemID, terminalID int64
		var scu sql.NullFloat64
		if err := rows.Scan(&p.Source, &p.ItemKind, &itemID, &terminalID, &p.Side, &p.Price, &scu, &p.ReportedAt, &p.GameVersion); err != nil {
			insert.Close()
			rows.Close()
			return nil, err
		}
		if only != "" && p.Source != only {
			continue
		}
		p.ItemUID = uidOf(itemID, p.Source)
		p.TerminalUID = uidOf(terminalID, p.Source)
		if p.ItemUID == "" || p.TerminalUID == "" {
			continue
		}
		if scu.Valid {
			v := scu.Float64
			p.SCU = &v
		}
		if _, err := insert.Exec(p.Source, p.ItemKind, p.ItemUID, p.TerminalUID, p.Side, p.Price, p.SCU, nullStr(p.ReportedAt), p.GameVersion); err != nil {
			insert.Close()
			rows.Close()
			return nil, err
		}
	}
	rows.Close()
	insert.Close()
	return loadStagedPrices(tx)
}

func stageDocuments(tx *sql.Tx, uidOf func(int64, string) string, only string) []stagedDoc {
	var out []stagedDoc
	rows, err := tx.Query(`
		SELECT d.source, d.entity_id, d.title, COALESCE(d.url, ''), d.body, d.game_version,
		       COALESCE(e.kind, ''), COALESCE(e.canonical_name, '')
		FROM documents d LEFT JOIN entities e ON e.id = d.entity_id
	`)
	if err != nil {
		return out
	}
	defer rows.Close()
	insert, err := tx.Prepare("INSERT OR IGNORE INTO src_documents (source, source_uid, target_kind, target_hint, title, url, body, game_version) VALUES (?, ?, ?, ?, ?, ?, ?, ?)")
	if err != nil {
		return out
	}
	defer insert.Close()
	for rows.Next() {
		var d stagedDoc
		var eid sql.NullInt64
		var kind, hint string
		if err := rows.Scan(&d.Source, &eid, &d.Title, &d.URL, &d.Body, &d.GameVersion, &kind, &hint); err != nil {
			continue
		}
		if only != "" && d.Source != only {
			continue
		}
		if eid.Valid {
			d.SourceUID = uidOf(eid.Int64, d.Source)
		}
		if d.SourceUID == "" {
			d.SourceUID = "title:" + NormalizeCanonicalKey(kind, d.Title)
			if d.SourceUID == "title:" {
				d.SourceUID = "title:" + strings.ToLower(strings.TrimSpace(d.Title))
			}
		}
		d.TargetKind = kind
		d.TargetHint = hint
		if _, err := insert.Exec(d.Source, d.SourceUID, nullStr(d.TargetKind), nullStr(d.TargetHint), d.Title, nullStr(d.URL), d.Body, d.GameVersion); err != nil {
			continue
		}
		out = append(out, d)
	}
	return out
}

func stageSnapshots(tx *sql.Tx) error {
	rows, err := tx.Query(`
		SELECT r.source, r.game_version, r.started_at
		FROM ingest_runs r
		INNER JOIN (SELECT source, MAX(id) AS max_id FROM ingest_runs GROUP BY source) latest
		  ON latest.max_id = r.id
	`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var source string
		var gv, started sql.NullString
		if err := rows.Scan(&source, &gv, &started); err != nil {
			return err
		}
		var count int
		_ = tx.QueryRow("SELECT COUNT(*) FROM src_entities WHERE source = ?", source).Scan(&count)
		if _, err := tx.Exec(`
			INSERT INTO src_snapshots (source, game_version, fetched_at, record_count)
			VALUES (?, ?, ?, ?)
			ON CONFLICT(source) DO UPDATE SET
			  game_version = excluded.game_version,
			  fetched_at = excluded.fetched_at,
			  record_count = excluded.record_count
		`, source, gv.String, started.String, count); err != nil {
			return err
		}
	}
	return rows.Err()
}
