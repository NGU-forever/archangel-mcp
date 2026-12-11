package query

import "database/sql"

// QueryRelationsByKindInLocation scopes relation edges to a location subtree
// (ancestry_path) while keeping the existing bidirectional graph semantics.
func QueryRelationsByKindInLocation(
	db *sql.DB, entity, kind, relType, direction, system, location string, limit int,
) ([]map[string]any, error) {
	scopeIDs, _ := DescendantLocationIDs(db, location)
	if len(scopeIDs) == 0 {
		return QueryRelationsByKind(db, entity, kind, relType, direction, system, limit)
	}
	fetchLimit := limit * 4
	if fetchLimit < 25 {
		fetchLimit = 25
	}
	if fetchLimit > 200 {
		fetchLimit = 200
	}
	rows, err := QueryRelationsByKind(db, entity, kind, relType, direction, system, fetchLimit)
	if err != nil {
		return nil, err
	}
	inScope := map[int64]bool{}
	for _, id := range scopeIDs {
		inScope[id] = true
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		other := asInt64(row["to_id"])
		if anyxString(row["direction"]) == "inbound" {
			other = asInt64(row["from_id"])
		}
		if inScope[other] {
			out = append(out, row)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func anyxString(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}
