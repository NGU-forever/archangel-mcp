package operators

import (
	"fmt"
	"sort"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

func shipDiffHighlights(rows []map[string]any, missing []string) []string {
	if len(rows) < 2 {
		return nil
	}
	highlights := []string{}
	if names, value := extremeFloat(rows, "货舱(SCU)", true); len(names) > 0 {
		highlights = append(highlights, "最大货舱: "+strings.Join(names, " / ")+fmt.Sprintf("（%s SCU）", trimFloat(value)))
	}
	if names, value := extremeFloat(rows, "最低买价(aUEC)", false); len(names) > 0 {
		highlights = append(highlights, "最低游戏内买价: "+strings.Join(names, " / ")+fmt.Sprintf("（%s aUEC）", trimFloat(value)))
	}
	if names, value := extremeFloat(rows, "每百万aUEC货舱(SCU)", true); len(names) > 0 {
		highlights = append(highlights, "每百万 aUEC 货舱性价比最高: "+strings.Join(names, " / ")+fmt.Sprintf("（%s SCU/百万）", trimFloat(value)))
	}
	_ = missing
	return highlights
}

func extremeFloat(rows []map[string]any, column string, wantMax bool) ([]string, float64) {
	best := 0.0
	names := []string{}
	found := false
	for _, row := range rows {
		v, ok := numericValue(row[column])
		if !ok || v <= 0 {
			continue
		}
		name := anyx.First(asStringValue(row["canonical_name"]), asStringValue(row["zh_name"]))
		if !found {
			best, found = v, true
		}
		switch {
		case wantMax && v > best:
			best, names = v, []string{name}
		case wantMax && v == best:
			names = append(names, name)
		case !wantMax && v < best:
			best, names = v, []string{name}
		case !wantMax && v == best:
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, best
}

func numericValue(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case int64:
		return float64(t), true
	case int:
		return float64(t), true
	default:
		return 0, false
	}
}

func asStringValue(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func nilIfEmpty(v any) any {
	if s := anyx.First(asStringValue(v), anyx.String(v)); s != "" {
		return s
	}
	return nil
}

func nilIfZero(v float64) any {
	if v == 0 {
		return nil
	}
	return v
}

func quoteFloat(row map[string]any, key string) float64 {
	if row == nil {
		return 0
	}
	return anyx.Float(row[key])
}

func quoteAny(row map[string]any, key string) any {
	if row == nil {
		return nil
	}
	return row[key]
}

func int64Placeholders(ids []int64) (string, []any) {
	parts := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		parts[i] = "?"
		args[i] = id
	}
	return strings.Join(parts, ", "), args
}

func factValueOr(f map[string]any) string {
	if s := anyx.String(f["value_text"]); s != "" {
		return s
	}
	if f["value_num"] != nil {
		return fmt.Sprint(f["value_num"])
	}
	return ""
}

func truncateText(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n]) + "…"
}

func trimFloat(v float64) string {
	if v == float64(int64(v)) {
		return fmt.Sprintf("%d", int64(v))
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}
