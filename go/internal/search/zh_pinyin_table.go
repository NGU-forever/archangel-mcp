package search

import (
	_ "embed"
	"strconv"
	"strings"
)

//go:embed zh_pinyin_table.txt
var zhPinyinTableRaw string

var zhPinyinTable = loadZhPinyinTable(zhPinyinTableRaw)

func loadZhPinyinTable(raw string) map[rune]string {
	out := make(map[rune]string, 7000)
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		hexStr, py, ok := strings.Cut(line, " ")
		if !ok || py == "" {
			continue
		}
		cp, err := strconv.ParseInt(hexStr, 16, 32)
		if err != nil {
			continue
		}
		out[rune(cp)] = py
	}
	return out
}

// NormalizeSyllableFuzzy folds common Mandarin fuzzy-pinyin confusions
// (n/l, zh/ch/sh vs z/c/s, f/h, and -ng vs -n) at syllable boundaries.
func NormalizeSyllableFuzzy(py string) string {
	if py == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(py, "zh"):
		py = "z" + py[2:]
	case strings.HasPrefix(py, "ch"):
		py = "c" + py[2:]
	case strings.HasPrefix(py, "sh"):
		py = "s" + py[2:]
	case strings.HasPrefix(py, "l"):
		py = "n" + py[1:]
	case strings.HasPrefix(py, "f"):
		py = "h" + py[1:]
	}
	switch {
	case strings.HasSuffix(py, "ang"):
		py = py[:len(py)-1]
	case strings.HasSuffix(py, "eng"):
		py = py[:len(py)-1]
	case strings.HasSuffix(py, "ing"):
		py = py[:len(py)-1]
	}
	return py
}

// hanToPinyinPair converts Han runes to concatenated exact and fuzzy-normalized
// toneless pinyin strings, plus the count of mapped characters.
func hanToPinyinPair(runes []rune) (exact string, fuzzy string, mapped int) {
	var eb, fb strings.Builder
	eb.Grow(len(runes) * 4)
	fb.Grow(len(runes) * 4)
	for _, r := range runes {
		py, ok := zhPinyinTable[r]
		if !ok || py == "" {
			continue
		}
		mapped++
		eb.WriteString(py)
		fb.WriteString(NormalizeSyllableFuzzy(py))
	}
	return eb.String(), fb.String(), mapped
}
