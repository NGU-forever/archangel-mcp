package ingest

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/anyx"
)

var uexParenSystemRE = regexp.MustCompile(`(?i)\((stanton|pyro|nyx|terra)\)`)

// Lightweight terminal→system heuristic (mirrors query.InferSystemFromTerminalName; keep ingest free of query import).

func inferSystemFromTerminalName(terminalName string) string {
	name := strings.ToLower(strings.TrimSpace(terminalName))
	if name == "" {
		return ""
	}
	if m := uexParenSystemRE.FindStringSubmatch(name); len(m) == 2 {
		return strings.ToLower(m[1])
	}
	pois := []struct {
		system string
		tokens []string
	}{
		{"stanton", []string{"area 18", "lorville", "new babbage", "orison", "grim hex", "everus", "hur-l", "cru-l", "arc-l", "mic-l", "hurston", "arccorp", "microtech", "crusader"}},
		{"pyro", []string{"checkmate", "ruin station", "orbituary", "bloom", "terminus", "gaslight", "patch city", "rat's nest", "rab-", "starlight"}},
		{"nyx", []string{"nyx gateway"}},
	}
	for _, p := range pois {
		if strings.Contains(name, p.system) {
			return p.system
		}
		for _, tok := range p.tokens {
			if strings.Contains(name, tok) {
				return p.system
			}
		}
	}
	return ""
}

// UexPayload is the offline/test input for ApplyUex.

// pickGameVersion is a fallback when UexPayload.GameVersion (from /game_versions)
// is not supplied. In UEX, per-row game_version on /terminals and /vehicles marks
// when that record's schema was last modified (e.g. "3.24.2" for an untouched
// terminal), so pick the highest semver seen rather than the first non-empty row.
func pickGameVersion(groups ...[]map[string]any) string {
	var (
		bestStr   string
		bestTuple [3]int
		hasSemver bool
		fallback  string
	)
	for _, g := range groups {
		for _, item := range g {
			v := strings.TrimSpace(anyx.String(item["game_version"]))
			if v == "" {
				continue
			}
			if fallback == "" {
				fallback = v
			}
			tup, ok := parseSemverTuple(v)
			if !ok {
				continue
			}
			if !hasSemver ||
				tup[0] > bestTuple[0] ||
				(tup[0] == bestTuple[0] && tup[1] > bestTuple[1]) ||
				(tup[0] == bestTuple[0] && tup[1] == bestTuple[1] && tup[2] > bestTuple[2]) {
				hasSemver = true
				bestTuple = tup
				bestStr = v
			}
		}
	}
	if hasSemver {
		return bestStr
	}
	return fallback
}

// formatUexTimestamp converts the first usable timestamp value from a UEX row
// (typically a Unix epoch integer in date_modified / date_added, or an already
// formatted string) into UTC RFC3339.
func formatUexTimestamp(vals ...any) string {
	for _, v := range vals {
		if v == nil {
			continue
		}
		var sec int64
		var isUnix bool
		switch t := v.(type) {
		case float64:
			if t > 0 {
				sec = int64(t)
				isUnix = true
			}
		case int64:
			if t > 0 {
				sec = t
				isUnix = true
			}
		case int:
			if t > 0 {
				sec = int64(t)
				isUnix = true
			}
		case json.Number:
			if f, err := t.Float64(); err == nil && f > 0 {
				sec = int64(f)
				isUnix = true
			}
		case string:
			s := strings.TrimSpace(t)
			if s == "" || s == "0" {
				continue
			}
			if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 0 {
				sec = n
				isUnix = true
			} else {
				return s
			}
		}
		if isUnix {
			if sec > 1_000_000_000_000 {
				sec /= 1000
			}
			return time.Unix(sec, 0).UTC().Format(time.RFC3339)
		}
	}
	return ""
}

func maybeFloat(v any) *float64 {
	if v == nil {
		return nil
	}
	switch t := v.(type) {
	case float64:
		return &t
	case int:
		f := float64(t)
		return &f
	case int64:
		f := float64(t)
		return &f
	case string:
		if t == "" {
			return nil
		}
		f, err := strconv.ParseFloat(t, 64)
		if err != nil {
			return nil
		}
		return &f
	default:
		return nil
	}
}

func asIntID(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		return int(t), true
	case int:
		return t, true
	case int64:
		return int(t), true
	case json.Number:
		i, err := t.Int64()
		return int(i), err == nil
	case string:
		i, err := strconv.Atoi(t)
		return i, err == nil
	default:
		return 0, false
	}
}

func findExistingShipID(conn DBTX, names ...string) (int64, bool) {
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		var id int64
		err := conn.QueryRow(`
			SELECT e.id FROM entities e
			WHERE e.kind = 'ship' AND e.canonical_name = ?
			ORDER BY CASE WHEN e.game_version LIKE 'scw%' THEN 0 ELSE 1 END, e.id
			LIMIT 1
		`, name).Scan(&id)
		if err == nil {
			return id, true
		}
		err = conn.QueryRow(`
			SELECT e.id FROM aliases a
			JOIN entities e ON e.id = a.entity_id
			WHERE e.kind = 'ship' AND a.alias = ? COLLATE NOCASE
			ORDER BY CASE WHEN e.game_version LIKE 'scw%' THEN 0 ELSE 1 END, e.id
			LIMIT 1
		`, name).Scan(&id)
		if err == nil {
			return id, true
		}
	}
	return 0, false
}

// ApplyUex writes terminals/commodities/prices (+ optional vehicles) without HTTP.
