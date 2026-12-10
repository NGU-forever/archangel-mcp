package query

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// UserTip is one section of the user-private TIPS.md file. It is loaded from
// disk at runtime only and is never written into the public knowledge DB.
type UserTip struct {
	Title  string `json:"title"`
	Body   string `json:"body"`
	Source string `json:"source"`
}

// UserTipMatch is a tip section matched against one question.
type UserTipMatch struct {
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
	Source  string `json:"source"`
}

// LoadUserTips returns the current TIPS.md sections, hot-reloading when the
// file's mtime/size changes. A missing or unreadable file yields an empty slice
// so callers can always treat it as an optional private layer.
func LoadUserTips() []UserTip {
	tipsMu.Lock()
	defer tipsMu.Unlock()
	path := ResolveUserTipsPath()
	if path == "" {
		resetTipsCache("")
		return nil
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		resetTipsCache(path)
		return nil
	}
	if tipsLoaded && path == tipsPath && st.Size() == tipsSize && st.ModTime().Equal(tipsModTime) {
		return append([]UserTip(nil), tipsSections...)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		resetTipsCache(path)
		return nil
	}
	loaded := parseUserTips(string(raw))
	tipsPath = path
	tipsModTime = st.ModTime()
	tipsSize = st.Size()
	tipsSections = loaded
	tipsLoaded = true
	return append([]UserTip(nil), loaded...)
}

var (
	tipsMu       sync.Mutex
	tipsPath     string
	tipsModTime  time.Time
	tipsSize     int64
	tipsSections []UserTip
	tipsLoaded   bool
)

// ResetTipsCache drops the in-memory cache (tests and explicit reloads).
func ResetTipsCache() {
	tipsMu.Lock()
	defer tipsMu.Unlock()
	resetTipsCache("")
}

func resetTipsCache(path string) {
	tipsPath = path
	tipsSections = nil
	tipsLoaded = false
	tipsSize = -1
}

// ResolveUserTipsPath locates the private TIPS.md without ever touching the
// public DB: SC_SEARCH_TIPS wins, then the release layout around SC_SEARCH_DB,
// then the current checkout (repo root or its go/ subdirectory).
func ResolveUserTipsPath() string {
	if p := strings.TrimSpace(os.Getenv("SC_SEARCH_TIPS")); p != "" {
		return p
	}
	if dbPath := strings.TrimSpace(os.Getenv("SC_SEARCH_DB")); dbPath != "" {
		dataDir := filepath.Dir(dbPath)
		for _, cand := range []string{
			filepath.Join(dataDir, "TIPS.md"),
			filepath.Join(filepath.Dir(dataDir), "TIPS.md"),
		} {
			if isRegularFile(cand) {
				return cand
			}
		}
	}
	if wd, err := os.Getwd(); err == nil {
		for _, dir := range []string{wd, filepath.Dir(wd)} {
			cand := filepath.Join(dir, "TIPS.md")
			if isRegularFile(cand) {
				return cand
			}
		}
	}
	return ""
}

func isRegularFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// parseUserTips splits Markdown into ## / ### sections.
func parseUserTips(raw string) []UserTip {
	out := []UserTip{}
	var cur *UserTip
	var body []string
	flush := func() {
		if cur == nil {
			return
		}
		text := strings.TrimSpace(strings.Join(body, "\n"))
		if text != "" {
			cur.Body = text
			out = append(out, *cur)
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") {
			flush()
			title := strings.TrimSpace(strings.TrimLeft(trimmed, "#"))
			cur = &UserTip{Title: title, Source: "local_tips"}
			body = nil
			continue
		}
		if cur != nil {
			body = append(body, line)
		}
	}
	flush()
	return out
}

// MatchUserTips scores sections against the question plus caller-supplied
// standard names/terms. English tokens, Chinese bigrams and explicit terms all
// count; the top matches are returned with a readable snippet.
func MatchUserTips(question string, terms []string, limit int) []UserTipMatch {
	if limit <= 0 {
		limit = 3
	}
	tips := LoadUserTips()
	if len(tips) == 0 {
		return nil
	}
	keys := tipMatchKeys(question, terms)
	if len(keys) == 0 {
		return nil
	}
	type scored struct {
		idx   int
		score int
		tip   UserTip
	}
	hits := []scored{}
	for i, tip := range tips {
		text := strings.ToLower(tip.Title + "\n" + tip.Body)
		title := strings.ToLower(tip.Title)
		score := 0
		for _, k := range keys {
			if !strings.Contains(text, k.text) {
				continue
			}
			score += k.weight
			if strings.Contains(title, k.text) {
				score += 5
			}
		}
		if score >= 8 {
			hits = append(hits, scored{idx: i, score: score, tip: tip})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].idx < hits[j].idx
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]UserTipMatch, 0, len(hits))
	for _, h := range hits {
		out = append(out, UserTipMatch{
			Title:   h.tip.Title,
			Snippet: snippetOf(h.tip.Body),
			Source:  "local_tips",
		})
	}
	return out
}

type tipKey struct {
	text   string
	weight int
}

func tipMatchKeys(question string, terms []string) []tipKey {
	seen := map[string]struct{}{}
	keys := []tipKey{}
	add := func(k string, weight int) {
		k = strings.ToLower(strings.TrimSpace(k))
		if len([]rune(k)) < 2 {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		keys = append(keys, tipKey{text: k, weight: weight})
	}
	// Caller-supplied standard names are the strongest signal, including
	// two-character Chinese names that bigram extraction alone would underweight.
	for _, term := range terms {
		add(term, 20)
	}
	q := strings.ToLower(question)
	for _, run := range letterRuns(q) {
		runes := []rune(run)
		if isCJKRunes(runes) {
			for i := 0; i+1 < len(runes); i++ {
				bigram := string(runes[i : i+2])
				if _, stop := tipStopBigrams[bigram]; stop {
					continue
				}
				add(bigram, 3)
			}
			continue
		}
		if isAllDigits(run) {
			continue
		}
		if _, stop := tipStopTokens[run]; stop {
			continue
		}
		add(run, 8)
	}
	return keys
}

var tipStopTokens = map[string]struct{}{
	"sc": {}, "scu": {}, "auec": {}, "uec": {}, "star": {}, "citizen": {},
	"live": {}, "game": {}, "ship": {}, "ships": {}, "price": {}, "prices": {},
}

func isAllDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

var tipStopBigrams = map[string]struct{}{
	"怎么": {}, "什么": {}, "多少": {}, "哪里": {}, "哪些": {}, "哪个": {}, "可以": {},
	"现在": {}, "一个": {}, "这个": {}, "那个": {}, "是不": {}, "不是": {},
	"有没": {}, "为什": {}, "如何": {}, "推荐": {}, "请问": {}, "一下": {},
	"的话": {}, "还是": {}, "就是": {}, "我们": {}, "你们": {}, "他们": {},
	"知道": {}, "告诉": {}, "想要": {}, "需要": {}, "有什": {}, "么样": {},
	"以上": {}, "以下": {}, "游戏": {}, "运输": {}, "货舱": {}, "飞船": {},
	"价格": {}, "买到": {}, "能买": {}, "卖贵": {}, "便宜": {},
	"时候": {}, "材料": {}, "任务": {}, "蓝图": {},
}

func letterRuns(s string) []string {
	runs := []string{}
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			runs = append(runs, b.String())
			b.Reset()
		}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()
	return runs
}

func isCJKRunes(rs []rune) bool {
	for _, r := range rs {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func snippetOf(body string) string {
	body = strings.NewReplacer("*", "", "`", "", "#", "").Replace(body)
	text := strings.Join(strings.Fields(body), " ")
	rs := []rune(text)
	const maxSnippet = 180
	if len(rs) > maxSnippet {
		return string(rs[:maxSnippet]) + "…"
	}
	return text
}
