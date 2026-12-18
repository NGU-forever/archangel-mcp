package ingest

import (
	"database/sql"
	"fmt"
	"strings"
)

// CurrentSchemaVersion is persisted in SQLite PRAGMA user_version so readers
// and future migrations can detect the layout version without column probing.
const CurrentSchemaVersion = 3

// MigrateSchema upgrades an existing knowledge DB in place before the embedded
// schema runs. CREATE TABLE IF NOT EXISTS never adds columns, so new columns and
// the identity indexes must be applied here first (otherwise CREATE INDEX on
// entities(canonical_key) fails with "no such column").
func MigrateSchema(conn *sql.DB) error {
	ok, err := tableExists(conn, "entities")
	if err != nil {
		return err
	}
	if !ok {
		// Fresh database: the embedded schema creates the new shape.
		return nil
	}

	cols, err := tableColumns(conn, "entities")
	if err != nil {
		return err
	}
	addColumns := []struct{ name, ddl string }{
		{"canonical_key", "ALTER TABLE entities ADD COLUMN canonical_key TEXT NOT NULL DEFAULT ''"},
		{"display_zh", "ALTER TABLE entities ADD COLUMN display_zh TEXT"},
		{"primary_source", "ALTER TABLE entities ADD COLUMN primary_source TEXT NOT NULL DEFAULT ''"},
	}
	for _, c := range addColumns {
		if _, exists := cols[c.name]; exists {
			continue
		}
		if _, err := conn.Exec(c.ddl); err != nil {
			return fmt.Errorf("migrate entities.%s: %w", c.name, err)
		}
	}

	// The legacy unique keys included game_version, which split every entity
	// into one island per source. Drop them so identity is (kind, canonical_key)
	// and (kind, uuid).
	if _, err := conn.Exec("DROP INDEX IF EXISTS idx_entities_name"); err != nil {
		return fmt.Errorf("drop legacy entities name index: %w", err)
	}
	var uuidIdxSQL sql.NullString
	if err := conn.QueryRow(
		"SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_entities_uuid'",
	).Scan(&uuidIdxSQL); err == nil && uuidIdxSQL.Valid && strings.Contains(strings.ToLower(uuidIdxSQL.String), "game_version") {
		if _, err := conn.Exec("DROP INDEX idx_entities_uuid"); err != nil {
			return fmt.Errorf("drop legacy entities uuid index: %w", err)
		}
	}
	// Drop redundant indexes (covered by COLLATE NOCASE or (from/to, rel_type) composites).
	for _, stmt := range []string{
		"DROP INDEX IF EXISTS idx_prices_commodity_side",
		"DROP INDEX IF EXISTS idx_aliases_alias",
		"DROP INDEX IF EXISTS idx_relations_type_to",
		"DROP INDEX IF EXISTS idx_relations_type_from",
	} {
		if _, err := conn.Exec(stmt); err != nil {
			return fmt.Errorf("%s: %w", stmt, err)
		}
	}
	// Rebuild idx_facts_key_text if it still indexes unbounded value_text columns into the B-Tree.
	var factTextIdxSQL sql.NullString
	if err := conn.QueryRow(
		"SELECT sql FROM sqlite_master WHERE type = 'index' AND name = 'idx_facts_key_text'",
	).Scan(&factTextIdxSQL); err == nil && factTextIdxSQL.Valid && strings.Contains(strings.ToLower(factTextIdxSQL.String), "collate nocase") {
		if _, err := conn.Exec("DROP INDEX idx_facts_key_text"); err != nil {
			return fmt.Errorf("drop bloated facts text index: %w", err)
		}
	}

	if ok, err := tableExists(conn, "aliases"); err != nil {
		return err
	} else if ok {
		aliasCols, err := tableColumns(conn, "aliases")
		if err != nil {
			return err
		}
		if _, exists := aliasCols["is_ambiguous"]; !exists {
			if _, err := conn.Exec("ALTER TABLE aliases ADD COLUMN is_ambiguous INTEGER NOT NULL DEFAULT 0"); err != nil {
				return fmt.Errorf("migrate aliases.is_ambiguous: %w", err)
			}
		}
	}

	// v0.2 Module 2: four-level spatial tree. CREATE TABLE IF NOT EXISTS never
	// adds columns, so a legacy location_directory needs the two columns before
	// the embedded schema creates idx_location_dir_ancestry.
	if err := migrateLocationDirectory(conn); err != nil {
		return err
	}

	return backfillCanonicalKeys(conn)
}

func migrateLocationDirectory(conn *sql.DB) error {
	ok, err := tableExists(conn, "location_directory")
	if err != nil || !ok {
		return err
	}
	cols, err := tableColumns(conn, "location_directory")
	if err != nil {
		return err
	}
	addColumns := []struct{ name, ddl string }{
		{"ancestry_path", "ALTER TABLE location_directory ADD COLUMN ancestry_path TEXT"},
		{"depth", "ALTER TABLE location_directory ADD COLUMN depth INTEGER"},
	}
	for _, c := range addColumns {
		if _, exists := cols[c.name]; exists {
			continue
		}
		if _, err := conn.Exec(c.ddl); err != nil {
			return fmt.Errorf("migrate location_directory.%s: %w", c.name, err)
		}
	}
	return nil
}

func tableExists(conn *sql.DB, name string) (bool, error) {
	var n int
	err := conn.QueryRow(
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", name,
	).Scan(&n)
	return n > 0, err
}

func tableColumns(conn *sql.DB, table string) (map[string]struct{}, error) {
	rows, err := conn.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := map[string]struct{}{}
	for rows.Next() {
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		// PRAGMA table_info columns: cid, name, type, notnull, dflt_value, pk
		if name, ok := raw[1].(string); ok {
			out[name] = struct{}{}
		}
	}
	return out, rows.Err()
}

func backfillCanonicalKeys(conn *sql.DB) error {
	rows, err := conn.Query("SELECT id, kind, canonical_name FROM entities WHERE canonical_key IS NULL OR canonical_key = ''")
	if err != nil {
		return err
	}
	type pending struct {
		id   int64
		kind string
		name string
	}
	var todo []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.kind, &p.name); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	if len(todo) == 0 {
		return nil
	}
	tx, err := conn.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare("UPDATE entities SET canonical_key = ? WHERE id = ?")
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, p := range todo {
		key := NormalizeCanonicalKey(p.kind, p.name)
		if _, err := stmt.Exec(key, p.id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}
