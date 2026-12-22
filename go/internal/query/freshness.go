package query

import (
	"database/sql"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/frankxiong/sc-search/internal/anyx"
)

const LiveFallback = "4.10.3"

var livePrefix = regexp.MustCompile(`^(\d+\.\d+(?:\.\d+)?)`)

func ShortLiveLabel(gameVersion string) string {
	text := strings.TrimSpace(gameVersion)
	if text == "" {
		return ""
	}
	if m := livePrefix.FindStringSubmatch(text); len(m) > 1 {
		return m[1]
	}
	return text
}

// IsComparableGameVersion is true for semver-like Live labels (e.g. 4.10.3 / 3.24.2),
// false for non-game ingest markers (aliases, localization, wiki-live, …).
func IsComparableGameVersion(gameVersion string) bool {
	return livePrefix.MatchString(strings.TrimSpace(gameVersion))
}

func LiveGameVersion(db *sql.DB) (string, error) {
	if db != nil {
		var metaVer string
		if err := db.QueryRow(`SELECT value FROM db_meta WHERE key = 'active_game_version'`).Scan(&metaVer); err == nil {
			if label := ShortLiveLabel(metaVer); label != "" {
				return label, nil
			}
		}
	}
	rows, err := DataFreshness(db, "scmdb")
	if err != nil {
		return LiveFallback, err
	}
	for _, row := range rows {
		if anyx.String(row["status"]) == "ok" {
			if label := ShortLiveLabel(anyx.String(row["game_version"])); label != "" {
				return label, nil
			}
		}
	}
	return LiveFallback, nil
}

func DataFreshness(db *sql.DB, source string) ([]map[string]any, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if source != "" {
		rows, err = db.Query(`
			SELECT id, source, game_version, started_at, finished_at, status, row_count, notes
			FROM ingest_runs
			WHERE source = ?
			ORDER BY id DESC
			LIMIT 5
		`, source)
	} else {
		rows, err = db.Query(`
			SELECT r.id, r.source, r.game_version, r.started_at, r.finished_at,
			       r.status, r.row_count, r.notes
			FROM ingest_runs r
			INNER JOIN (
			  SELECT source, MAX(id) AS max_id
			  FROM ingest_runs
			  GROUP BY source
			) latest ON r.id = latest.max_id
			ORDER BY r.source
		`)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMaps(rows)
}

// AnnotateFreshnessRows adds per-source as_of / stale flags (only comparable game versions).
func AnnotateFreshnessRows(db *sql.DB, rows []map[string]any) (annotated []map[string]any, meta map[string]any) {
	live, _ := LiveGameVersion(db)
	snap := overlayActive(db)
	staleSources := []string{}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		cp := map[string]any{}
		for k, v := range row {
			cp[k] = v
		}
		if snap != nil && strings.EqualFold(anyx.String(cp["source"]), "uex") {
			cp["game_version"] = snap.GameVersion
			cp["finished_at"] = snap.GeneratedAt.UTC().Format(time.RFC3339)
			cp["row_count"] = snap.Overlay.RowCount()
			cp["overlay"] = true
		}
		gv := ShortLiveLabel(anyx.String(cp["game_version"]))
		comparable := IsComparableGameVersion(gv)
		stale := comparable && live != "" && gv != live
		cp["as_of"] = live
		cp["stale"] = stale
		cp["version_comparable"] = comparable
		if stale {
			if src := anyx.String(cp["source"]); src != "" {
				staleSources = append(staleSources, src)
			}
		}
		out = append(out, cp)
	}
	meta = map[string]any{
		"as_of":         live,
		"stale_any":     len(staleSources) > 0,
		"stale_sources": staleSources,
	}
	if snap != nil {
		meta["overlay"] = true
		meta["overlay_game_version"] = snap.GameVersion
		meta["overlay_generated_at"] = snap.GeneratedAt.UTC().Format(time.RFC3339)
	}
	return out, meta
}

// MetaFromRows copies game_version / sync timestamps from the first result row.
func MetaFromRows(rows []map[string]any) map[string]any {
	meta := map[string]any{}
	if len(rows) == 0 {
		return meta
	}
	first := rows[0]
	if gv, ok := first["game_version"]; ok {
		meta["game_version"] = gv
	}
	if v, ok := first["reported_at"]; ok && v != nil {
		meta["synced_at"] = v
	} else if v, ok := first["finished_at"]; ok && v != nil {
		meta["synced_at"] = v
	}
	if src, ok := first["source"]; ok && src != nil && anyx.String(src) != "" {
		meta["source"] = src
	}
	return meta
}

// AttachFreshness sets as_of (Live) and stale when row game_version disagrees with SCMDB Live.
// Non-comparable versions (aliases / localization markers) never set stale=true.
func AttachFreshness(db *sql.DB, meta map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range meta {
		out[k] = v
	}
	live, _ := LiveGameVersion(db)
	out["as_of"] = live
	if snap := overlayActive(db); snap != nil && strings.EqualFold(anyx.String(out["source"]), "uex") {
		out["game_version"] = snap.GameVersion
		out["source"] = "uex"
		out["overlay"] = true
		out["overlay_generated_at"] = snap.GeneratedAt.UTC().Format(time.RFC3339)
	}
	rowVer := ShortLiveLabel(anyx.String(out["game_version"]))
	if !IsComparableGameVersion(rowVer) {
		out["stale"] = false
		out["version_comparable"] = false
		return out
	}
	out["version_comparable"] = true
	out["stale"] = rowVer != "" && live != "" && rowVer != live
	return out
}

// IsStaleVsLive is true when sourceVer is a comparable game version that differs from live.
func IsStaleVsLive(live, sourceVer string) bool {
	v := ShortLiveLabel(sourceVer)
	return live != "" && IsComparableGameVersion(v) && v != live
}

// MajorVersion returns the leading major version number of a semver-like label.
func MajorVersion(gameVersion string) (int, bool) {
	label := ShortLiveLabel(gameVersion)
	if !IsComparableGameVersion(label) {
		return 0, false
	}
	part := label
	if i := strings.IndexByte(label, '.'); i > 0 {
		part = label[:i]
	}
	n, err := strconv.Atoi(part)
	if err != nil {
		return 0, false
	}
	return n, true
}

// VersionNum converts a semver-like label (e.g. "4.10.3") into a comparable integer.
func VersionNum(gameVersion string) (int64, bool) {
	label := ShortLiveLabel(gameVersion)
	if !IsComparableGameVersion(label) {
		return 0, false
	}
	parts := strings.Split(label, ".")
	if len(parts) < 2 {
		return 0, false
	}
	maj, err1 := strconv.Atoi(parts[0])
	min, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return 0, false
	}
	var pat int
	if len(parts) >= 3 {
		pat, _ = strconv.Atoi(parts[2])
	}
	return int64(maj)*1_000_000 + int64(min)*1_000 + int64(pat), true
}

// IsReportedAtStale reports whether an RFC3339 reported_at timestamp is older than maxAge.
func IsReportedAtStale(reportedAt string, now time.Time, maxAge time.Duration) bool {
	s := strings.TrimSpace(reportedAt)
	if s == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return false
	}
	return now.Sub(t) > maxAge
}

// CollectStaleFields inspects entity facts and price summaries against live and
// now, returning concise human-readable descriptors such as "cargo_scu (4.10.3)"
// or "price:buy (older than 30d: 2025-03-14)".
func CollectStaleFields(live string, facts []map[string]any, prices map[string]any, now time.Time) []string {
	seen := map[string]bool{}
	var out []string
	add := func(label string) {
		if label == "" || seen[label] || len(out) >= 12 {
			return
		}
		seen[label] = true
		out = append(out, label)
	}
	const maxPriceAge = 30 * 24 * time.Hour
	for _, side := range []string{"buy", "sell", "rent"} {
		entry, ok := prices[side].(map[string]any)
		if !ok {
			continue
		}
		gv := anyx.String(entry["game_version"])
		rep := anyx.String(entry["reported_at"])
		if IsStaleVsLive(live, gv) {
			add(fmt.Sprintf("price:%s (%s)", side, ShortLiveLabel(gv)))
		} else if IsReportedAtStale(rep, now, maxPriceAge) {
			day := rep
			if len(day) >= 10 {
				day = day[:10]
			}
			add(fmt.Sprintf("price:%s (reported %s)", side, day))
		}
	}
	for _, f := range facts {
		key := anyx.String(f["key"])
		gv := anyx.String(f["game_version"])
		if key != "" && IsStaleVsLive(live, gv) {
			add(fmt.Sprintf("%s (%s)", key, ShortLiveLabel(gv)))
		}
	}
	return out
}

// LatestSourceGameVersion returns the latest ok comparable game version for a
// single ingest source (e.g. "scmdb", "sccraft", "uex").
func LatestSourceGameVersion(db *sql.DB, source string) string {
	if db == nil || strings.TrimSpace(source) == "" {
		return ""
	}
	var gv string
	err := db.QueryRow(`
		SELECT COALESCE(game_version, '')
		FROM ingest_runs
		WHERE source = ? AND status = 'ok'
		ORDER BY id DESC LIMIT 1
	`, strings.TrimSpace(source)).Scan(&gv)
	if err != nil {
		return ""
	}
	short := ShortLiveLabel(gv)
	if !IsComparableGameVersion(short) {
		return ""
	}
	return short
}

// CollectSourceVersions extracts distinct comparable source->version pairs
// from an entity's facts and price summary (ignoring non-version markers like
// "scw-live" or "localization-full").
func CollectSourceVersions(facts []map[string]any, prices map[string]any) map[string]string {
	out := map[string]string{}
	record := func(src, rawVer string) {
		src = strings.TrimSpace(src)
		short := ShortLiveLabel(rawVer)
		if src == "" || !IsComparableGameVersion(short) {
			return
		}
		if prev, ok := out[src]; !ok || prev == short {
			out[src] = short
		} else if nCur, okCur := VersionNum(short); okCur {
			if nPrev, okPrev := VersionNum(prev); okPrev && nCur > nPrev {
				out[src] = short
			}
		}
	}
	for _, f := range facts {
		record(anyx.String(f["source"]), anyx.String(f["game_version"]))
	}
	for _, side := range []string{"buy", "sell", "rent"} {
		if entry, ok := prices[side].(map[string]any); ok {
			record(anyx.String(entry["source"]), anyx.String(entry["game_version"]))
		}
	}
	return out
}

// HasVersionSkew reports whether a source->version map spans two or more
// distinct comparable game versions (e.g. 5.0.0 mixed with 4.10.3).
func HasVersionSkew(versions map[string]string) bool {
	if len(versions) < 2 {
		return false
	}
	first := ""
	for _, v := range versions {
		short := ShortLiveLabel(v)
		if !IsComparableGameVersion(short) {
			continue
		}
		if first == "" {
			first = short
		} else if short != first {
			return true
		}
	}
	return false
}

// FormatVersionSkewNote formats a deterministic human-readable note listing
// each source's version when cross-version mixing is detected.
func FormatVersionSkewNote(versions map[string]string) string {
	keys := make([]string, 0, len(versions))
	for k, v := range versions {
		if strings.TrimSpace(k) != "" && IsComparableGameVersion(ShortLiveLabel(v)) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, ShortLiveLabel(versions[k])))
	}
	if len(parts) == 0 {
		return ""
	}
	return "跨版本混源提示：" + strings.Join(parts, ", ") + "（不同上游源所处游戏版本不一致，引用旧源数据请留意版本变动）"
}
