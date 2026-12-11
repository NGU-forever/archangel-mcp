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
