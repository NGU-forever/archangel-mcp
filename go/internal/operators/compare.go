package operators

import (
	"database/sql"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// CompareResult is the deterministic 2~4 entity alignment matrix returned by
// CompareEntities. Columns drives the display order; each row carries
// canonical_name/zh_name plus one value per column.
type CompareResult struct {
	Kind           string           `json:"kind"`
	Columns        []string         `json:"columns"`
	Rows           []map[string]any `json:"rows"`
	DiffHighlights []string         `json:"diff_highlights"`
	Resolved       []map[string]any `json:"resolved,omitempty"`
	Missing        []string         `json:"missing,omitempty"`
	Warnings       []string         `json:"warnings,omitempty"`
}

// compareColumns is the canonical column order per entity kind.
var compareColumns = map[string][]string{
	"ship": {
		"厂商", "尺寸", "定位", "货舱(SCU)", "质量(kg)",
		"最低买价(aUEC)", "买点", "每百万aUEC货舱(SCU)",
	},
	"blueprint": {"产出", "制造时间", "材料数", "获取池", "掉落任务"},
	"commodity": {"最低买价(aUEC)", "最低买点", "最高卖价(aUEC)", "最高卖点", "每SCU毛利(aUEC)"},
}

// CompareEntities aligns 2~4 resolved entities side by side. kind is optional;
// when empty the dominant resolved kind is used. It never guesses a missing
// number: absent prices stay nil and are reported through Missing/Warnings.
func CompareEntities(db *sql.DB, kind string, rawNames []string) (*CompareResult, error) {
	names := cleanCompareNames(rawNames)
	res := &CompareResult{
		Kind:    strings.ToLower(strings.TrimSpace(kind)),
		Rows:    []map[string]any{},
		Missing: []string{},
	}
	if len(names) < 2 {
		res.Warnings = append(res.Warnings, "对比至少需要 2 个实体")
		return res, nil
	}
	resolved, err := resolveCompareEntities(db, res.Kind, names, res)
	if err != nil {
		return nil, err
	}
	if len(resolved) < 2 {
		res.Warnings = append(res.Warnings, "可对齐的实体不足 2 个")
		return res, nil
	}
	if res.Kind == "" {
		res.Kind = anyx.String(resolved[0]["kind"])
	}
	ids := make([]int64, 0, len(resolved))
	for _, row := range resolved {
		ids = append(ids, anyx.Int64(row["id"]))
	}
	switch res.Kind {
	case "ship":
		res.Columns = compareColumns["ship"]
		res.Rows = compareShipRows(db, ids, res)
	case "blueprint":
		res.Columns = compareColumns["blueprint"]
		res.Rows = compareBlueprintRows(db, ids, res)
	case "commodity":
		res.Columns = compareColumns["commodity"]
		res.Rows = compareCommodityRows(db, ids, res)
	default:
		res.Columns = []string{"类型", "说明"}
		res.Rows = compareGenericRows(db, resolved)
	}
	if res.Kind == "ship" {
		res.DiffHighlights = shipDiffHighlights(res.Rows, res.Missing)
	}
	if len(res.Rows) == 0 {
		res.Missing = append(res.Missing, "alignable_fields")
	}
	return res, nil
}

func cleanCompareNames(raw []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, name := range raw {
		name = strings.TrimSpace(name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		out = append(out, name)
		if len(out) == 4 {
			break
		}
	}
	return out
}

// resolveCompareEntities binds each raw term and records genuine ambiguity so
// the host can ask the user to disambiguate instead of silently comparing the
// wrong hull.
func resolveCompareEntities(db *sql.DB, kind string, names []string, res *CompareResult) ([]map[string]any, error) {
	out := []map[string]any{}
	for _, name := range names {
		var matches []map[string]any
		var err error
		if kind != "" {
			matches, err = resolveNameByKinds(db, name, []string{kind})
		} else {
			matches, err = resolveName(db, name)
		}
		if err != nil {
			return nil, err
		}
		binding := firstComparableMatch(matches, kind)
		if binding == nil {
			res.Missing = append(res.Missing, "entity:"+name)
			res.Warnings = append(res.Warnings, "本地未收录实体 "+name)
			continue
		}
		if distinctKinds(matches) > 1 && len(matches) > 1 {
			res.Warnings = append(res.Warnings, "实体 "+name+" 命中多种类型，已取 "+anyx.String(binding["kind"]))
		}
		out = append(out, binding)
		res.Resolved = append(res.Resolved, map[string]any{
			"id": binding["id"], "kind": binding["kind"],
			"canonical_name": binding["canonical_name"],
			"display_zh":     binding["display_zh"],
			"matched_alias":  binding["matched_alias"],
		})
	}
	return out, nil
}

func distinctKinds(matches []map[string]any) int {
	kinds := map[string]bool{}
	for _, m := range matches {
		if k := anyx.String(m["kind"]); k != "" && k != "dictionary_term" {
			kinds[k] = true
		}
	}
	return len(kinds)
}

func firstComparableMatch(matches []map[string]any, kind string) map[string]any {
	for _, m := range matches {
		k := anyx.String(m["kind"])
		if k == "" || k == "dictionary_term" {
			continue
		}
		if kind == "" || k == kind {
			return m
		}
	}
	return nil
}
