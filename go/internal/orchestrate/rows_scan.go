package orchestrate

import (
	"database/sql"
	"fmt"
)

// scanMapRows converts arbitrary SQL rows into normalized maps. It mirrors the
// query package's private scanner so orchestrate can run its own small scope
// lookups without exporting query internals.
func scanMapRows(rows *sql.Rows) ([]map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		m := make(map[string]any, len(cols))
		for i, col := range cols {
			m[col] = normalizeScanValue(raw[i])
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func normalizeScanValue(v any) any {
	switch t := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(t)
	case int64, float64, string, bool:
		return t
	default:
		return fmt.Sprint(t)
	}
}

// tableHasRows is orchestrate's read model availability probe.
func tableHasRows(db *sql.DB, table string) bool {
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM " + table + " LIMIT 1").Scan(&n); err != nil {
		return false
	}
	return n > 0
}
