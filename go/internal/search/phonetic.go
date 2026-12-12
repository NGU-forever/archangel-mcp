package search

import (
	"strings"
	"unicode"
)

// phoneticEntry is one romanized or Latin name used by Tier 3.
type phoneticEntry struct {
	EntityID      int64
	Kind          string
	AliasText     string
	Full          string
	Abbr          string
	CanonicalName string
	DisplayZH     string
	Latin         bool
	Derived       bool
	HanRunes      int
	ExactPY       string
	FuzzyPY       string
}

// DamerauLevenshtein computes the Optimal String Alignment distance (adjacent
// transpositions count as one edit). max < 0 disables the early exit.
func DamerauLevenshtein(a, b string, max int) int {
	ar, br := []rune(a), []rune(b)
	n, m := len(ar), len(br)
	if max >= 0 && abs(n-m) > max {
		return max + 1
	}
	if n == 0 {
		return m
	}
	if m == 0 {
		return n
	}
	prev2 := make([]int, m+1)
	prev := make([]int, m+1)
	cur := make([]int, m+1)
	for j := 0; j <= m; j++ {
		prev[j] = j
	}
	for i := 1; i <= n; i++ {
		cur[0] = i
		rowMin := cur[0]
		for j := 1; j <= m; j++ {
			cost := 1
			if ar[i-1] == br[j-1] {
				cost = 0
			}
			value := min3(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ar[i-1] == br[j-2] && ar[i-2] == br[j-1] {
				if transposed := prev2[j-2] + 1; transposed < value {
					value = transposed
				}
			}
			cur[j] = value
			if value < rowMin {
				rowMin = value
			}
		}
		if max >= 0 && rowMin > max {
			return max + 1
		}
		prev2, prev, cur = prev, cur, prev2
	}
	result := prev[m]
	if max >= 0 && result > max {
		return max + 1
	}
	return result
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// latinSegments splits a question into lowercase ASCII words of length >= 2.
func latinSegments(text string) []string {
	var out []string
	var b strings.Builder
	flush := func() {
		if b.Len() >= 2 {
			out = append(out, b.String())
		}
		b.Reset()
	}
	for _, r := range strings.ToLower(text) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return out
}

// hanRuns returns contiguous CJK runs.
func hanRuns(text string) []string {
	var out []string
	var b strings.Builder
	for _, r := range text {
		if isHan(r) {
			b.WriteRune(r)
			continue
		}
		if b.Len() > 0 {
			out = append(out, b.String())
			b.Reset()
		}
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out
}

func isHan(r rune) bool {
	return r >= 0x3400 && r <= 0x9fff
}

// hanWindows returns the run plus every substring whose rune length is within
// delta of the run length. Used for typo matching against one alias length.
func hanWindows(run string, delta int) []string {
	runes := []rune(run)
	out := []string{run}
	if len(runes) < 2 || delta < 1 {
		return out
	}
	seen := map[string]bool{run: true}
	for width := len(runes) - delta; width <= len(runes)+delta; width++ {
		if width < 2 || width > len(runes) {
			continue
		}
		for start := 0; start+width <= len(runes); start++ {
			window := string(runes[start : start+width])
			if !seen[window] {
				seen[window] = true
				out = append(out, window)
			}
		}
	}
	return out
}

func runeLen(text string) int { return len([]rune(text)) }

func hasHan(text string) bool {
	for _, r := range text {
		if isHan(r) {
			return true
		}
	}
	return false
}

func normalizeLatin(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// windowsOfWidths returns every substring of run whose rune length is in
// [minWidth, maxWidth]. Used to compare a long CJK question against a short
// alias with one typo.
func windowsOfWidths(run string, minWidth, maxWidth int) []string {
	runes := []rune(run)
	if len(runes) < 2 {
		return nil
	}
	if minWidth < 2 {
		minWidth = 2
	}
	if maxWidth > len(runes) {
		maxWidth = len(runes)
	}
	out := make([]string, 0, 8)
	seen := map[string]bool{}
	for width := minWidth; width <= maxWidth; width++ {
		for start := 0; start+width <= len(runes); start++ {
			window := string(runes[start : start+width])
			if !seen[window] {
				seen[window] = true
				out = append(out, window)
			}
		}
	}
	return out
}

var zhStopRoots = map[string]bool{
	"步枪": true, "手枪": true, "冲锋枪": true, "狙击枪": true, "霰弹枪": true, "机枪": true,
	"能量步枪": true, "突击步枪": true, "狙击步枪": true, "轻机枪": true,
	"推进器": true, "护盾": true, "量子引擎": true, "跃迁引擎": true, "发电机": true, "冷却器": true,
	"涂装": true, "迷彩": true, "步枪电池": true, "弹匣": true, "瞄准镜": true,
	"空间站": true, "空间港": true, "前哨站": true, "采矿站": true, "精炼站": true,
	"货舱": true, "战斗机": true, "采矿船": true, "运输船": true, "探索船": true,
	"怎么造": true, "在哪里": true, "多少钱": true,
}

func isZHSeparator(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r',
		'"', '\'', '“', '”', '‘', '’',
		'(', ')', '（', '）', '[', ']', '【', '】', '「', '」', '《', '》',
		'·', '-', '_', '/', ':', '：', ',', '，', '、', '。', '；', ';':
		return true
	}
	return false
}

// SplitZHSubRoots extracts core Chinese sub-roots (rune length >= 3) from a
// long localized name such as `斯卡诺夫 步枪 “掠夺者迷彩”` -> ["斯卡诺夫", "掠夺者迷彩"].
func SplitZHSubRoots(text string) []string {
	if !hasHan(text) {
		return nil
	}
	parts := strings.FieldsFunc(text, isZHSeparator)
	var out []string
	seen := map[string]bool{strings.TrimSpace(text): true}
	for _, part := range parts {
		for _, run := range hanRuns(part) {
			if runeLen(run) < 3 || zhStopRoots[run] || seen[run] {
				continue
			}
			seen[run] = true
			out = append(out, run)
		}
	}
	return out
}

func extractHanRunes(text string) []rune {
	var out []rune
	for _, r := range text {
		if isHan(r) {
			out = append(out, r)
		}
	}
	return out
}

func enrichPhoneticEntry(e *phoneticEntry) {
	if e == nil || e.Latin {
		return
	}
	runes := extractHanRunes(e.AliasText)
	e.HanRunes = len(runes)
	if e.HanRunes < 3 {
		return
	}
	exact, fuzzy, mapped := hanToPinyinPair(runes)
	if mapped == e.HanRunes && exact != "" {
		e.ExactPY = exact
		e.FuzzyPY = fuzzy
	}
}

type hanWindow struct {
	Text    string
	Runes   int
	ExactPY string
	FuzzyPY string
}

// buildHanWindows precomputes all contiguous CJK windows (len >= 3, len <= 12)
// with their exact and fuzzy-normalized pinyin strings.
func buildHanWindows(runs []string) map[int][]hanWindow {
	if len(runs) == 0 {
		return nil
	}
	byLen := map[int][]hanWindow{}
	seen := map[string]bool{}
	for _, run := range runs {
		rr := []rune(run)
		if len(rr) < 3 {
			continue
		}
		maxW := len(rr)
		if maxW > 12 {
			maxW = 12
		}
		for width := 3; width <= maxW; width++ {
			for start := 0; start+width <= len(rr); start++ {
				sub := rr[start : start+width]
				txt := string(sub)
				if seen[txt] {
					continue
				}
				seen[txt] = true
				exact, fuzzy, mapped := hanToPinyinPair(sub)
				if mapped != width || exact == "" {
					continue
				}
				byLen[width] = append(byLen[width], hanWindow{
					Text:    txt,
					Runes:   width,
					ExactPY: exact,
					FuzzyPY: fuzzy,
				})
			}
		}
	}
	return byLen
}
