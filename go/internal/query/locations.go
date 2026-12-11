package query

import (
	"database/sql"
	"strings"
)

// ListLocations lists locations and UEX trade terminals. It prefers the
// materialized location_directory (which unifies both kinds and carries
// trade/mission counts) and falls back to the live tables on databases that
// have not been consolidated yet.
func ListLocations(db *sql.DB, queryText, system, locationType string, limit int) ([]map[string]any, error) {
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if hasRows(db, "location_directory") {
		return listLocationsFromDirectory(db, queryText, system, locationType, limit)
	}
	return listLocationsLegacy(db, queryText, system, locationType, limit)
}

func listLocationsFromDirectory(db *sql.DB, queryText, system, locationType string, limit int) ([]map[string]any, error) {
	sqlText := `
		SELECT ld.entity_id AS id, ld.entity_kind, ld.canonical_name,
		       COALESCE(ld.zh_name, '') AS display_zh,
		       COALESCE(ld.location_type, '') AS location_type,
		       COALESCE(ld.system, '') AS system,
		       COALESCE(ld.planet, '') AS planet,
		       COALESCE(ld.moon, '') AS moon,
		       ld.parent_location_id, ld.has_trade_prices, ld.mission_count,
		       COALESCE(ld.ancestry_path, '') AS ancestry_path,
		       COALESCE(ld.depth, -1) AS depth,
		       e.game_version
		FROM location_directory ld
		JOIN entities e ON e.id = ld.entity_id
		WHERE 1 = 1
	`
	args := []any{}
	conds := []string{}
	if q := strings.TrimSpace(queryText); q != "" {
		like := "%" + q + "%"
		normLike := ""
		if nk := normalizeQueryKey(q); len([]rune(nk)) >= 3 {
			normLike = "%" + nk + "%"
		}
		conds = append(conds, `
		  (ld.canonical_name LIKE ? COLLATE NOCASE
		   OR COALESCE(ld.zh_name, '') LIKE ? COLLATE NOCASE
		   OR EXISTS (SELECT 1 FROM aliases a
		              WHERE a.entity_id = ld.entity_id AND a.alias LIKE ? COLLATE NOCASE)
		   OR (? != '' AND e.canonical_key LIKE ?)
		   OR (ld.parent_location_id IS NOT NULL AND ld.parent_location_id IN (
		         SELECT p.entity_id FROM location_directory p
		         JOIN entities pe ON pe.id = p.entity_id
		         WHERE p.entity_kind = 'location'
		           AND (p.canonical_name LIKE ? COLLATE NOCASE
		                OR COALESCE(p.zh_name, '') LIKE ? COLLATE NOCASE
		                OR EXISTS (SELECT 1 FROM aliases pa
		                           WHERE pa.entity_id = p.entity_id AND pa.alias LIKE ? COLLATE NOCASE)
		                OR (? != '' AND pe.canonical_key LIKE ?))
		       )))`)
		args = append(args, like, like, like, normLike, normLike, like, like, like, normLike, normLike)
		// v0.2 subtree rollup: once a planet/system matches, include every
		// descendant even when its own name does not contain the query text.
		if paths := AncestryPaths(db, q); len(paths) > 0 {
			clause, scopeArgs := ancestryClause("ld.ancestry_path", paths)
			conds = append(conds, strings.TrimPrefix(clause, " AND "))
			args = append(args, scopeArgs...)
		}
	}
	if len(conds) > 0 {
		sqlText += " AND (" + strings.Join(conds, " OR ") + ")"
	}
	if s := strings.TrimSpace(system); s != "" {
		sqlText += " AND COALESCE(ld.system, '') LIKE ? COLLATE NOCASE"
		args = append(args, "%"+s+"%")
	}
	if lt := strings.TrimSpace(locationType); lt != "" {
		switch strings.ToLower(lt) {
		case "location", "terminal":
			sqlText += " AND ld.entity_kind = ?"
			args = append(args, strings.ToLower(lt))
		default:
			sqlText += " AND COALESCE(ld.location_type, '') LIKE ? COLLATE NOCASE"
			args = append(args, "%"+lt+"%")
		}
	}
	sqlText += " ORDER BY CASE ld.entity_kind WHEN 'location' THEN 0 ELSE 1 END, ld.has_trade_prices DESC, ld.ancestry_path ASC, ld.canonical_name ASC LIMIT ?"
	args = append(args, limit)
	rows, err := db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func listLocationsLegacy(db *sql.DB, queryText, system, locationType string, limit int) ([]map[string]any, error) {
	sqlText := `
		SELECT
		  e.id,
		  e.canonical_name,
		  e.game_version,
		  e.kind AS entity_kind,
		  COALESCE(e.display_zh, '') AS display_zh,
		  ft.value_text AS location_type,
		  fsys.value_text AS system,
		  fp.value_text AS planet,
		  fm.value_text AS moon
		FROM entities e
		LEFT JOIN facts ft ON ft.entity_id = e.id AND ft.key = 'location_type'
		LEFT JOIN facts fsys ON fsys.entity_id = e.id AND fsys.key = 'system'
		LEFT JOIN facts fp ON fp.entity_id = e.id AND fp.key = 'planet'
		LEFT JOIN facts fm ON fm.entity_id = e.id AND fm.key = 'moon'
		WHERE e.kind IN ('location', 'terminal')
	`
	args := []any{}
	if q := strings.TrimSpace(queryText); q != "" {
		like := "%" + q + "%"
		normLike := ""
		if nk := normalizeQueryKey(q); len([]rune(nk)) >= 3 {
			normLike = "%" + nk + "%"
		}
		sqlText += `
		  AND (
		    e.canonical_name LIKE ? COLLATE NOCASE
		    OR EXISTS (
		      SELECT 1 FROM aliases a
		      WHERE a.entity_id = e.id AND a.alias LIKE ? COLLATE NOCASE
		    )
		    OR (? != '' AND e.canonical_key LIKE ?)
		  )
		`
		args = append(args, like, like, normLike, normLike)
	}
	if s := strings.TrimSpace(system); s != "" {
		sqlText += " AND COALESCE(fsys.value_text, '') LIKE ? COLLATE NOCASE"
		args = append(args, "%"+s+"%")
	}
	if lt := strings.TrimSpace(locationType); lt != "" {
		switch strings.ToLower(lt) {
		case "location", "terminal":
			sqlText += " AND e.kind = ?"
			args = append(args, strings.ToLower(lt))
		default:
			sqlText += " AND COALESCE(ft.value_text, '') LIKE ? COLLATE NOCASE"
			args = append(args, "%"+lt+"%")
		}
	}
	sqlText += " ORDER BY CASE e.kind WHEN 'location' THEN 0 ELSE 1 END, e.canonical_name ASC LIMIT ?"
	args = append(args, limit)
	rows, err := db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

func hasRows(db *sql.DB, table string) bool {
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table + " LIMIT 1").Scan(&n); err != nil {
		return false
	}
	return n > 0
}
