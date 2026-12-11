package search

import (
	"sort"
	"strings"
)

// DictEntry is one dimension-table value (manufacturer, faction, system, …).
type DictEntry struct {
	Kind      string
	Value     string // pattern to match (may be a localized alias)
	Canonical string // canonical dimension value returned to callers
}

// DictMatch is one occurrence of a dimension value inside a question.
type DictMatch struct {
	Kind    string
	Value   string
	Start   int // rune offset, inclusive
	End     int // rune offset, exclusive
	Surface string
}

type dictOutput struct {
	entry DictEntry
	ascii bool
}

type dictNode struct {
	next map[rune]int
	fail int
	out  []dictOutput
}

// DictMatcher is a small Aho-Corasick automaton over dimension values. It
// replaces the brittle hard-coded manufacturer/faction regular expressions.
type DictMatcher struct {
	nodes []dictNode
	ready bool
}

// NewDictMatcher builds an automaton from entries (duplicates are dropped).
func NewDictMatcher(entries []DictEntry) *DictMatcher {
	m := &DictMatcher{nodes: []dictNode{{next: map[rune]int{}}}}
	seen := map[string]bool{}
	for _, entry := range entries {
		entry.Kind = strings.TrimSpace(entry.Kind)
		entry.Value = strings.TrimSpace(entry.Value)
		entry.Canonical = strings.TrimSpace(entry.Canonical)
		if entry.Canonical == "" {
			entry.Canonical = entry.Value
		}
		if entry.Kind == "" || entry.Value == "" {
			continue
		}
		key := entry.Kind + "|" + strings.ToLower(entry.Value)
		if seen[key] {
			continue
		}
		seen[key] = true
		m.insert(entry)
	}
	m.build()
	m.ready = len(m.nodes) > 1
	return m
}

func (m *DictMatcher) insert(entry DictEntry) {
	state := 0
	for _, r := range strings.ToLower(entry.Value) {
		next, ok := m.nodes[state].next[r]
		if !ok {
			next = len(m.nodes)
			m.nodes[state].next[r] = next
			m.nodes = append(m.nodes, dictNode{next: map[rune]int{}})
		}
		state = next
	}
	m.nodes[state].out = append(m.nodes[state].out, dictOutput{entry: entry, ascii: isASCIIOnly(entry.Value)})
}

func (m *DictMatcher) build() {
	queue := make([]int, 0, len(m.nodes))
	for _, child := range m.nodes[0].next {
		m.nodes[child].fail = 0
		queue = append(queue, child)
	}
	for len(queue) > 0 {
		state := queue[0]
		queue = queue[1:]
		for r, child := range m.nodes[state].next {
			fail := m.nodes[state].fail
			for fail != 0 {
				if _, ok := m.nodes[fail].next[r]; ok {
					break
				}
				fail = m.nodes[fail].fail
			}
			if next, ok := m.nodes[fail].next[r]; ok && next != child {
				fail = next
			}
			m.nodes[child].fail = fail
			m.nodes[child].out = append(m.nodes[child].out, m.nodes[fail].out...)
			queue = append(queue, child)
		}
	}
}

// Match returns every occurrence, longest-first within the same start.
func (m *DictMatcher) Match(text string) []DictMatch {
	if m == nil || !m.ready || text == "" {
		return nil
	}
	runes := []rune(strings.ToLower(text))
	state := 0
	out := []DictMatch{}
	seen := map[string]bool{}
	for i, r := range runes {
		for state != 0 {
			if _, ok := m.nodes[state].next[r]; ok {
				break
			}
			state = m.nodes[state].fail
		}
		if next, ok := m.nodes[state].next[r]; ok {
			state = next
		}
		for _, output := range m.nodes[state].out {
			length := len([]rune(output.entry.Value))
			start := i - length + 1
			if start < 0 {
				continue
			}
			if output.ascii && !asciiBoundary(runes, start, i+1) {
				continue
			}
			key := output.entry.Kind + "|" + output.entry.Value + "|" + string(runes[start:i+1])
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, DictMatch{
				Kind: output.entry.Kind, Value: output.entry.Canonical,
				Start: start, End: i + 1, Surface: string(runes[start : i+1]),
			})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		if out[i].End != out[j].End {
			return out[i].End > out[j].End
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// MatchUnique collapses repeated surface forms, keeping the longest span.
func (m *DictMatcher) MatchUnique(text string) []DictMatch {
	matches := m.Match(text)
	seen := map[string]DictMatch{}
	for _, match := range matches {
		key := match.Kind + "|" + strings.ToLower(match.Value)
		current, ok := seen[key]
		if !ok || (match.End-match.Start) > (current.End-current.Start) {
			seen[key] = match
		}
	}
	out := make([]DictMatch, 0, len(seen))
	for _, match := range seen {
		out = append(out, match)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Start != out[j].Start {
			return out[i].Start < out[j].Start
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

func asciiBoundary(runes []rune, start, end int) bool {
	if start > 0 && isLetterDigit(runes[start-1]) {
		return false
	}
	if end < len(runes) && isLetterDigit(runes[end]) {
		return false
	}
	return true
}

func isASCIIOnly(text string) bool {
	for _, r := range text {
		if r > 127 {
			return false
		}
	}
	return true
}

type dictPair struct {
	canonical string
	aliases   []string
}

var manufacturerDimensions = []dictPair{
	{"Crusader", []string{"Crusader Industries", "十字军", "CRUS"}},
	{"Anvil", []string{"Anvil Aerospace", "铁砧", "ANVL"}},
	{"Aegis", []string{"Aegis Dynamics", "圣盾", "AEGS"}},
	{"Drake", []string{"Drake Interplanetary", "德雷克", "DRAK"}},
	{"Origin", []string{"Origin Jumpworks", "原点", "ORIG"}},
	{"RSI", []string{"Roberts Space Industries", "银河"}},
	{"MISC", []string{"Musashi Industrial & Starflight Concern", "杂项"}},
	{"Argo", []string{"Argo Astronautics", "南船", "ARGO"}},
	{"Consolidated Outland", []string{"联合外域", "CNOU"}},
	{"Mirai", nil},
	{"Gatac", []string{"Gatac Manufacture", "加塔克"}},
	{"Tumbril", []string{"Tumbril Land Systems", "通布里"}},
	{"Esperia", []string{"Esperia Inc.", "埃斯佩里亚"}},
	{"Aopoa", []string{"Aopoa Corporation", "奥波阿"}},
	{"Banu", []string{"Banu Souli", "巴努"}},
	{"Kruger", []string{"Kruger Intergalactic", "克鲁格"}},
	{"Greycat", []string{"Greycat Industrial", "灰猫"}},
	{"Musashi", []string{"武藏"}},
	{"Behring", []string{"贝林"}},
	{"Klaus & Werner", []string{"K&W", "克劳斯"}},
	{"Gemini", []string{"Gemini", "双子"}},
	{"Kastak Arms", []string{"卡斯塔克"}},
	{"Lightning Power Ltd", []string{"闪电动力"}},
	{"J-Span", []string{"JSpan"}},
	{"Ascension", []string{"升腾"}},
	{"Basilisk", []string{"蛇怪"}},
	{"Seal Corp", []string{"海豹"}},
	{"Tarsus", []string{"塔苏斯"}},
	{"Sakura Sun", []string{"樱日"}},
	{"WillsOp", []string{"威尔索普"}},
	{"Yorm", []string{"约姆"}},
	{"Torral Aggregate", []string{"托拉尔"}},
}

var systemDimensions = []dictPair{
	{"stanton", []string{"斯坦顿"}},
	{"pyro", []string{"派罗"}},
	{"nyx", []string{"尼克斯"}},
	{"terra", nil},
}

var careerDimensions = []dictPair{
	{"Cargo", []string{"运输", "货船", "货运", "跑商", "freight", "transport", "hauling"}},
	{"Combat", []string{"战斗", "战机", "格斗", "fighter"}},
	{"Mining", []string{"采矿", "挖矿"}},
	{"Exploration", []string{"探索", "勘探"}},
	{"Racing", []string{"竞速", "racing"}},
	{"Salvage", []string{"打捞"}},
	{"Passenger", []string{"客运", "载客"}},
	{"Medical", []string{"医疗", "救援"}},
}

var itemTypeDimensions = []dictPair{
	{"Shield", []string{"护盾", "护罩"}},
	{"QuantumDrive", []string{"量子引擎", "量子驱动器", "量子驱动"}},
	{"PowerPlant", []string{"发电机", "电源", "动力装置"}},
	{"Cooler", []string{"冷却器", "散热器"}},
	{"ShipWeapon", []string{"舰炮", "机炮", "舰载武器"}},
	{"FPSWeapon", []string{"步枪", "机枪", "冲锋枪", "手枪", "狙击枪"}},
	{"Armor", []string{"护甲", "头盔", "胸甲", "护腿"}},
	{"MiningLaser", []string{"采矿激光", "采矿头"}},
	{"Gadget", []string{"工具", "挂件"}},
}

func DefaultDictEntries() []DictEntry {
	var out []DictEntry
	appendPairs := func(kind string, pairs []dictPair) {
		for _, pair := range pairs {
			out = append(out, DictEntry{Kind: kind, Value: pair.canonical, Canonical: pair.canonical})
			for _, alias := range pair.aliases {
				out = append(out, DictEntry{Kind: kind, Value: alias, Canonical: pair.canonical})
			}
		}
	}
	appendPairs("manufacturer", manufacturerDimensions)
	appendPairs("system", systemDimensions)
	appendPairs("career", careerDimensions)
	appendPairs("item_type", itemTypeDimensions)
	return out
}
