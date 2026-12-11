package query

import (
	"fmt"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// MissionDisplayTitle renders the player-facing mission name. The internal
// debug_name (e.g. Adagio_RG_FPSSalvage_Pyro_S1Components) is never the primary
// title; it is only appended when includeDebug is explicitly requested.
func MissionDisplayTitle(row map[string]any) string {
	return MissionDisplayTitleWithDebug(row, false)
}

// MissionDisplayTitleWithDebug is MissionDisplayTitle with an opt-in debug tag
// for `detail="full"` or an explicit debug_name search.
func MissionDisplayTitleWithDebug(row map[string]any, includeDebug bool) string {
	title := cleanField(row["title"])
	titleZh := cleanField(row["title_zh"])
	debug := cleanField(row["debug_name"])
	if title == "" {
		title = cleanField(row["canonical_name"])
	}
	if looksLikeDebugName(title) {
		if debug == "" {
			debug = title
		}
		title = ""
	}
	base := title
	if titleZh != "" && !strings.EqualFold(titleZh, title) {
		if title == "" {
			base = titleZh
		} else {
			base = titleZh + " (" + title + ")"
		}
	}
	if base == "" {
		base = titleZh
	}
	if base == "" {
		base = "未命名任务"
	}
	if includeDebug && debug != "" && !strings.Contains(base, debug) {
		base += "（debug: " + debug + "）"
	}
	return base
}

func cleanField(v any) string {
	return strings.TrimSpace(anyx.String(v))
}

// looksLikeDebugName recognizes the underscore-separated internal template IDs
// without mistaking normal multi-word English titles for debug names.
func looksLikeDebugName(name string) bool {
	s := strings.TrimSpace(name)
	if s == "" || !isASCII(s) {
		return false
	}
	if !strings.Contains(s, "_") {
		return false
	}
	for _, r := range s {
		if r == ' ' {
			return false
		}
	}
	return true
}

// FoldMissionFamilies collapses same-template mission variants into one row.
// The family key mirrors the contract: title + contractor + reputation rank +
// reward + cost + illegal. Each folded row carries variant_count and up to 3
// representative sample_locations.
func FoldMissionFamilies(rows []map[string]any) []map[string]any {
	if len(rows) == 0 {
		return []map[string]any{}
	}
	type family struct {
		key     string
		first   map[string]any
		count   int
		rows    []map[string]any
		display string
	}
	order := []*family{}
	byKey := map[string]*family{}
	for _, row := range rows {
		if row == nil {
			continue
		}
		title := MissionDisplayTitle(row)
		key := missionFamilyKey(row, title)
		fam, ok := byKey[key]
		if !ok {
			fam = &family{key: key, first: row, display: title}
			byKey[key] = fam
			order = append(order, fam)
		}
		fam.count++
		fam.rows = append(fam.rows, row)
	}
	out := make([]map[string]any, 0, len(order))
	for _, fam := range order {
		if fam.count <= 1 {
			out = append(out, missionRowWithDisplay(fam.first))
			continue
		}
		merged := missionRowWithDisplay(fam.first)
		merged["variant_count"] = fam.count
		merged["sample_locations"] = sampleMissionLocations(fam.rows, 3)
		out = append(out, merged)
	}
	return out
}

func missionRowWithDisplay(row map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range row {
		out[k] = v
	}
	display := MissionDisplayTitle(row)
	out["display_title"] = display
	// Mission profile rows expose debug_name as canonical_name; replace the
	// main display key so no downstream renderer can surface it by accident.
	if looksLikeDebugName(anyx.String(out["canonical_name"])) {
		if _, ok := out["debug_name"]; !ok {
			out["debug_name"] = out["canonical_name"]
		}
		out["canonical_name"] = display
	}
	return out
}

func missionFamilyKey(row map[string]any, display string) string {
	return strings.Join([]string{
		strings.ToLower(display),
		strings.ToLower(cleanField(row["contractor"])),
		strings.ToLower(cleanField(row["reputation_rank"])),
		formatFloatKey(row["reward_uec"]),
		formatFloatKey(row["cost_uec"]),
		fmt.Sprint(missionIllegal(row)),
	}, "\x00")
}

func formatFloatKey(v any) string {
	f := anyx.Float(v)
	if f == 0 {
		return "0"
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", f), "0"), ".")
}

func missionIllegal(row map[string]any) bool {
	switch t := row["illegal"].(type) {
	case bool:
		return t
	case int64:
		return t != 0
	case int:
		return t != 0
	case float64:
		return t != 0
	case string:
		return t == "1" || strings.EqualFold(t, "true")
	}
	return false
}

func sampleMissionLocations(rows []map[string]any, limit int) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, row := range rows {
		for _, loc := range missionLocationNames(row) {
			if loc == "" || seen[loc] {
				continue
			}
			seen[loc] = true
			out = append(out, loc)
			if len(out) >= limit {
				return out
			}
		}
	}
	sort.Strings(out)
	return out
}

func missionLocationNames(row map[string]any) []string {
	out := []string{}
	for _, key := range []string{"locations", "location_names", "sample_locations"} {
		out = append(out, locationTexts(row[key])...)
	}
	for _, key := range []string{"site_pool", "site_pool_by_region"} {
		if text := cleanField(row[key]); text != "" {
			out = append(out, splitLocationText(text)...)
		}
	}
	return out
}

func locationTexts(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := []string{}
		for _, item := range t {
			switch val := item.(type) {
			case string:
				out = append(out, strings.TrimSpace(val))
			case map[string]any:
				out = append(out, anyx.FirstField(val, "name", "canonical_name", "location", "title"))
			}
		}
		return out
	case string:
		return splitLocationText(t)
	default:
		return nil
	}
}

func splitLocationText(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == ';' || r == '、' || r == '|'
	})
	out := []string{}
	for _, f := range fields {
		if s := strings.TrimSpace(f); s != "" {
			out = append(out, s)
		}
	}
	return out
}
