package orchestrate

import (
	"fmt"
	"strings"

	"github.com/frankxiong/sc-search/internal/anyx"
)

func buildDraft(st *State) {
	if st.projDraft != "" {
		st.Draft = st.projDraft
		if st.Blocks.Version != "" {
			st.Draft += "\n版本对照 Live " + st.Blocks.Version + "。"
		}
		if len(st.Blocks.Warnings) > 0 {
			st.Draft += "\n注意：" + strings.Join(st.Blocks.Warnings, "；")
		}
		return
	}
	if st.Answer != nil {
		if d := asString(st.Answer["answer_draft"]); d != "" && !anyx.Bool(st.Answer["route_required"]) {
			st.Draft = d
			if len(st.Blocks.Warnings) > 0 {
				st.Draft = st.Draft + "\n\n注意：" + strings.Join(st.Blocks.Warnings, "；")
			}
			return
		}
	}
	var b strings.Builder
	if st.Blocks.Headline != "" {
		b.WriteString(st.Blocks.Headline)
		b.WriteString("。")
	}
	if len(st.Blocks.Facts) > 0 {
		b.WriteString("\n")
		for _, f := range st.Blocks.Facts {
			b.WriteString("- ")
			b.WriteString(f.Label)
			b.WriteString(": ")
			b.WriteString(f.Value)
			b.WriteString("\n")
		}
	} else if containsStr(st.Blocks.Missing, "no_match") {
		b.WriteString("本地知识库未命中可用证据。")
	}
	if st.Blocks.Version != "" {
		b.WriteString("\n版本对照 Live ")
		b.WriteString(st.Blocks.Version)
		b.WriteString("。")
	}
	if len(st.Blocks.Warnings) > 0 {
		b.WriteString("\n注意：")
		b.WriteString(strings.Join(st.Blocks.Warnings, "；"))
	}
	if st.Primary == "loadout" {
		b.WriteString("\n改装：以下为本地静态/主流对照脚手架；需要 Erkul 计算器时请先确认后再打开。")
	}
	st.Draft = strings.TrimSpace(b.String())
	if st.Draft == "" {
		st.Draft = "本地查询完成，但没有可整理的字段。"
	}
}

func followUps(st *State) []string {
	out := []string{}
	if st.Answer != nil {
		if raw, ok := st.Answer["follow_ups"].([]string); ok {
			out = append(out, raw...)
		} else if raw, ok := st.Answer["follow_ups"].([]any); ok {
			for _, v := range raw {
				if s := asString(v); s != "" {
					out = append(out, s)
				}
			}
		}
	}
	if st.Browser.Needed && st.Browser.WaitConfirm {
		site := st.Browser.Site
		if site == "" {
			site = "外链工具"
		}
		out = anyx.AppendUnique(out, "确认后打开 "+site)
		out = anyx.AppendUnique(out, "只要本地结论")
	}
	if anyx.Bool(st.Meta["stale"]) {
		out = anyx.AppendUnique(out, "同步数据")
	}
	return out
}

func factValue(f map[string]any) string {
	if s := asString(f["value_text"]); s != "" {
		return s
	}
	if v, ok := f["value_num"]; ok && v != nil {
		return fmt.Sprintf("%v", v)
	}
	if v, ok := f["value"]; ok && v != nil {
		return fmt.Sprintf("%v", v)
	}
	return ""
}

// asStringSlice trims entries and drops empties, unlike anyx.Strings, so it
// stays package-local.
func asStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s := asString(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func joinAny(v any) string {
	switch t := v.(type) {
	case []string:
		return strings.Join(t, ", ")
	case []any:
		parts := make([]string, 0, len(t))
		for _, item := range t {
			if s := asString(item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	default:
		return asString(v)
	}
}

func containsStr(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
