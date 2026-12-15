package query

import (
	"database/sql"
	"strings"
)

// AncestryPaths resolves a location/planet/system name (or an embedded mention
// in a full question) to its normalized ancestry_path values. Returns nil on a
// legacy DB without the v0.2 columns or when nothing matches, so every caller
// keeps its pre-v0.2 behavior.
func AncestryPaths(db *sql.DB, text string) []string {
	q := strings.TrimSpace(text)
	if db == nil || q == "" || !hasAncestryColumns(db) {
		return nil
	}
	if strings.HasPrefix(q, "/") {
		return []string{q}
	}
	paths := map[string]bool{}
	collect := func(rows *sql.Rows) {
		if rows == nil {
			return
		}
		for rows.Next() {
			var path string
			if err := rows.Scan(&path); err == nil && path != "" {
				paths[path] = true
			}
		}
		rows.Close()
	}
	like := "%" + q + "%"
	rows, err := db.Query(`
		SELECT DISTINCT ancestry_path FROM location_directory
		WHERE ancestry_path IS NOT NULL AND ancestry_path != ''
		  AND (canonical_name = ? COLLATE NOCASE
		       OR COALESCE(zh_name, '') = ? COLLATE NOCASE
		       OR canonical_name LIKE ? COLLATE NOCASE
		       OR COALESCE(zh_name, '') LIKE ? COLLATE NOCASE)
		LIMIT 25
	`, q, q, like, like)
	if err == nil {
		collect(rows)
	}
	// Alias embedded in a longer question ("十字军星底下…").
	if ids := embeddedLocationIDs(db, q); len(ids) > 0 {
		collect(ancestryRowsForIDs(db, ids))
	}
	// Fuzzy resolution catches typos and Chinese colloquial names.
	if matches, err := ResolveNameByKinds(db, q, []string{"location", "terminal"}); err == nil {
		ids := make([]any, 0, len(matches))
		for _, item := range matches {
			if id := asInt64(item["id"]); id != 0 {
				ids = append(ids, id)
			}
		}
		collect(ancestryRowsForIDs(db, ids))
	}
	if len(paths) == 0 {
		return nil
	}
	out := make([]string, 0, len(paths))
	for path := range paths {
		out = append(out, path)
	}
	return out
}

func embeddedLocationIDs(db *sql.DB, q string) []any {
	rows, err := db.Query(`
		SELECT DISTINCT e.id
		FROM aliases a JOIN entities e ON e.id = a.entity_id
		WHERE e.kind IN ('location', 'terminal')
		  AND length(a.alias) >= 2
		  AND ? LIKE '%' || a.alias || '%' COLLATE NOCASE
		LIMIT 25
	`, q)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var ids []any
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil && id != 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

func ancestryRowsForIDs(db *sql.DB, ids []any) *sql.Rows {
	if len(ids) == 0 {
		return nil
	}
	placeholders := make([]string, len(ids))
	for i := range ids {
		placeholders[i] = "?"
	}
	rows, err := db.Query(`
		SELECT DISTINCT ancestry_path FROM location_directory
		WHERE entity_id IN (`+strings.Join(placeholders, ", ")+`)
		  AND ancestry_path IS NOT NULL AND ancestry_path != ''
	`, ids...)
	if err != nil {
		return nil
	}
	return rows
}

// DescendantLocationIDs returns every location/terminal under (and including)
// the matched ancestry paths.
func DescendantLocationIDs(db *sql.DB, text string) ([]int64, []string) {
	paths := AncestryPaths(db, text)
	if len(paths) == 0 {
		return nil, nil
	}
	clause, args := ancestryClause("ancestry_path", paths)
	rows, err := db.Query(
		"SELECT entity_id FROM location_directory WHERE 1 = 1"+clause, args...,
	)
	if err != nil {
		return nil, paths
	}
	defer rows.Close()
	out := []int64{}
	seen := map[int64]bool{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, paths
}

// ancestryClause builds " AND (col = path OR col LIKE path || '/%')".
func ancestryClause(column string, paths []string) (string, []any) {
	if len(paths) == 0 {
		return "", nil
	}
	ors := make([]string, 0, len(paths))
	args := make([]any, 0, len(paths)*2)
	for _, path := range paths {
		path = strings.TrimRight(strings.TrimSpace(path), "/")
		if path == "" {
			continue
		}
		ors = append(ors, "("+column+" = ? OR "+column+" LIKE ?)")
		args = append(args, path, path+"/%")
	}
	if len(ors) == 0 {
		return "", nil
	}
	return " AND (" + strings.Join(ors, " OR ") + ")", args
}

func hasAncestryColumns(db *sql.DB) bool {
	rows, err := db.Query("PRAGMA table_info(location_directory)")
	if err != nil {
		return false
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return false
	}
	hasPath, hasDepth := false, false
	for rows.Next() {
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return false
		}
		if name, ok := raw[1].(string); ok {
			if name == "ancestry_path" {
				hasPath = true
			}
			if name == "depth" {
				hasDepth = true
			}
		}
	}
	return hasPath && hasDepth
}

// filterByAncestry keeps rows whose from_id/to_id belong to the scope.
func filterByAncestry(rows []map[string]any, ids map[int64]bool) []map[string]any {
	if len(ids) == 0 {
		return rows
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		if ids[asInt64(row["from_id"])] || ids[asInt64(row["to_id"])] {
			out = append(out, row)
		}
	}
	return out
}
