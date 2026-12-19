package ingest

import (
	"database/sql"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type versionKind int

const (
	versionUnversioned versionKind = iota
	versionRolling
	versionExact
)

type volatilityClass int

const (
	volLow volatilityClass = iota
	volMedium
	volHigh
)

var (
	semverPrefixRE   = regexp.MustCompile(`^(\d+)\.(\d+)(?:\.(\d+))?`)
	semverEmbeddedRE = regexp.MustCompile(`\b(\d+\.\d+(?:\.\d+)?)\b`)
)

func parseSemverTuple(v string) ([3]int, bool) {
	m := semverPrefixRE.FindStringSubmatch(strings.TrimSpace(v))
	if len(m) < 3 {
		return [3]int{}, false
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return [3]int{}, false
	}
	var pat int
	if len(m) >= 4 && m[3] != "" {
		pat, _ = strconv.Atoi(m[3])
	}
	return [3]int{maj, min, pat}, true
}

func semverNum(v string) (int64, bool) {
	t, ok := parseSemverTuple(v)
	if !ok {
		return 0, false
	}
	return int64(t[0])*1_000_000 + int64(t[1])*1_000 + int64(t[2]), true
}

func shortSemver(v string) string {
	m := semverPrefixRE.FindStringSubmatch(strings.TrimSpace(v))
	if len(m) < 3 {
		return ""
	}
	return m[0]
}

// extractPatchNoteVersion pulls the game version out of a patch-note title such
// as "Update:Star Citizen Alpha 4.10.3" -> "4.10.3".
func extractPatchNoteVersion(title string) string {
	if m := semverEmbeddedRE.FindStringSubmatch(title); len(m) >= 2 {
		return m[1]
	}
	return ""
}

func classifyVersion(v string) versionKind {
	s := strings.ToLower(strings.TrimSpace(v))
	if s == "" {
		return versionUnversioned
	}
	if _, ok := parseSemverTuple(s); ok {
		return versionExact
	}
	if strings.Contains(s, "live") {
		return versionRolling
	}
	return versionUnversioned
}

// versionTier classifies how far v trails behind active:
//
//	0 = same major & minor (or newer than active)
//	1 = same major, older minor (or rolling/unversioned marker)
//	2 = 1 major version behind (e.g. 4.x vs 5.0)
//	3 = 2+ major versions behind (e.g. 3.24 vs 5.0)
func versionTier(v, active string) int {
	at, okA := parseSemverTuple(active)
	vt, okV := parseSemverTuple(v)
	if !okA {
		return 0
	}
	if !okV {
		return 1
	}
	dm := at[0] - vt[0]
	switch {
	case dm < 0:
		return 0
	case dm == 0:
		if vt[1] >= at[1] {
			return 0
		}
		return 1
	case dm == 1:
		return 2
	default:
		return 3
	}
}

func factVolatility(kind, key string) volatilityClass {
	switch key {
	case "description", "description_zh", "manufacturer", "manufacturer_code",
		"web_url", "wiki_url", "foci", "career", "career_zh", "production_status",
		"size_zh", "item_type", "sub_type":
		return volLow
	}
	switch kind {
	case "mission", "blueprint", "blueprint_pool", "cargo_pool":
		return volHigh
	}
	lk := strings.ToLower(key)
	for _, tok := range []string{
		"price", "reward", "cost", "dps", "damage", "alpha", "hp", "shield",
		"cooldown", "lifetime", "yield", "craft_time", "scu_available", "enemy_",
		"is_lootable", "reputation_min",
	} {
		if strings.Contains(lk, tok) {
			return volHigh
		}
	}
	return volMedium
}

func relationVolatility(relType string) volatilityClass {
	if strings.HasPrefix(relType, "mission_") ||
		relType == "blueprint_requires" ||
		relType == "pool_contains_blueprint" ||
		relType == "refinery_yield_bonus" {
		return volHigh
	}
	return volMedium
}

// preferCandidate compares two staged candidates A and B for the same canonical
// slot. Returns < 0 if A wins, > 0 if B wins, 0 on tie.
func preferCandidate(kind string, vol volatilityClass, srcA, verA, srcB, verB, active string) int {
	rankA := kindSourceRank(kind, srcA)
	rankB := kindSourceRank(kind, srcB)
	tierA := versionTier(verA, active)
	tierB := versionTier(verB, active)
	numA, _ := semverNum(verA)
	numB, _ := semverNum(verB)

	switch vol {
	case volHigh:
		if tierA != tierB {
			return cmpInt(tierA, tierB)
		}
		if numA != numB {
			return cmpInt64(numB, numA)
		}
		return cmpInt(rankA, rankB)
	case volMedium:
		staleMajorA := tierA >= 2
		staleMajorB := tierB >= 2
		if staleMajorA != staleMajorB {
			if staleMajorA {
				return 1
			}
			return -1
		}
		if rankA != rankB {
			return cmpInt(rankA, rankB)
		}
		return cmpInt64(numB, numA)
	default: // volLow
		if rankA != rankB {
			return cmpInt(rankA, rankB)
		}
		return cmpInt64(numB, numA)
	}
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func cmpInt64(a, b int64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// resolveActiveGameVersion picks the highest exact semver across authoritative
// snapshots (scmdb, scw_items, uex, sccraft), falling back to ingest_runs if staging has none.
func resolveActiveGameVersion(tx *sql.Tx) string {
	var best string
	var bestNum int64
	consider := func(v string) {
		n, ok := semverNum(v)
		if !ok {
			return
		}
		if best == "" || n > bestNum {
			bestNum = n
			best = shortSemver(v)
		}
	}
	if rows, err := tx.Query(`SELECT game_version FROM src_snapshots WHERE source IN ('scmdb', 'scw_items', 'uex', 'sccraft')`); err == nil {
		for rows.Next() {
			var v string
			if rows.Scan(&v) == nil {
				consider(v)
			}
		}
		rows.Close()
	}
	if best == "" {
		if rows, err := tx.Query(`SELECT game_version FROM ingest_runs WHERE status = 'ok' AND source IN ('scmdb', 'scw_items', 'uex', 'sccraft') ORDER BY id DESC LIMIT 10`); err == nil {
			for rows.Next() {
				var v sql.NullString
				if rows.Scan(&v) == nil && v.Valid {
					consider(v.String)
				}
			}
			rows.Close()
		}
	}
	return best
}

func updateDBMeta(tx *sql.Tx, active string) error {
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS db_meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
		return err
	}
	if active != "" {
		if err := SetDBMeta(tx, "active_game_version", active); err != nil {
			return err
		}
	}
	if err := SetDBMeta(tx, "schema_version", fmt.Sprintf("%d", CurrentSchemaVersion)); err != nil {
		return err
	}
	return SetDBMeta(tx, "built_at", utcNow())
}
