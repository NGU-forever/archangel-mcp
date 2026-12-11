package query

import (
	"database/sql"
	"fmt"
	"strings"
)

// BestPricesInLocation is commodity pricing scoped to a planet/system subtree
// via ancestry_path (e.g. location="Crusader" includes Yela/Daymar terminals).
func BestPricesInLocation(db *sql.DB, commodity, side, location string, limit int) ([]map[string]any, error) {
	if side != "buy" && side != "sell" {
		return nil, fmt.Errorf("side must be 'buy' or 'sell'")
	}
	if limit <= 0 {
		limit = 10
	}
	ids, _ := DescendantLocationIDs(db, location)
	if len(ids) == 0 {
		return []map[string]any{}, nil
	}
	matches, err := ResolveName(db, commodity)
	if err != nil {
		return nil, err
	}
	candidates := commodityCandidates(matches)
	if len(candidates) == 0 {
		return []map[string]any{}, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+2)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	order := "ASC"
	if side == "sell" {
		order = "DESC"
	}
	for _, entity := range candidates {
		queryArgs := append([]any{entity["id"], side}, args...)
		queryArgs = append(queryArgs, limit)
		rows, err := db.Query(`
			SELECT c.canonical_name AS commodity, t.canonical_name AS terminal,
			       p.side, p.price, p.scu_available, p.reported_at, p.source, p.game_version
			FROM prices p
			JOIN entities c ON c.id = p.commodity_entity_id
			JOIN entities t ON t.id = p.terminal_entity_id
			WHERE p.commodity_entity_id = ? AND p.side = ?
			  AND p.terminal_entity_id IN (`+strings.Join(placeholders, ", ")+`)
			ORDER BY p.price `+order+` LIMIT ?`, queryArgs...)
		if err != nil {
			return nil, err
		}
		items, err := scanMaps(rows)
		rows.Close()
		if err != nil {
			return nil, err
		}
		if len(items) > 0 {
			return items, nil
		}
	}
	return []map[string]any{}, nil
}

// TerminalPricesInLocation lists every price row for terminals under a location
// subtree; it is the terminal-only/cross mode counterpart of BestPricesInLocation.
func TerminalPricesInLocation(db *sql.DB, location, side string) ([]map[string]any, error) {
	if side != "" && side != "buy" && side != "sell" {
		return nil, fmt.Errorf("side must be 'buy' or 'sell'")
	}
	ids, _ := DescendantLocationIDs(db, location)
	if len(ids) == 0 {
		return []map[string]any{}, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	for i, id := range ids {
		placeholders[i] = "?"
		args = append(args, id)
	}
	sqlText := `
		SELECT c.canonical_name AS commodity, t.canonical_name AS terminal,
		       p.side, p.price, p.scu_available, p.reported_at, p.source, p.game_version
		FROM prices p
		JOIN entities c ON c.id = p.commodity_entity_id
		JOIN entities t ON t.id = p.terminal_entity_id
		WHERE p.terminal_entity_id IN (` + strings.Join(placeholders, ", ") + `)`
	if side != "" {
		sqlText += " AND p.side = ?"
		args = append(args, side)
	}
	sqlText += " ORDER BY c.canonical_name, p.side, t.canonical_name"
	rows, err := db.Query(sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}
