package orchestrate

import (
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/frankxiong/sc-search/internal/anyx"
)

// FocusEntry is one recently bound canonical entity kept for pronoun
// continuation across turns in the same stdio MCP session.
type FocusEntry struct {
	CanonicalName string    `json:"canonical_name"`
	Kind          string    `json:"kind"`
	DisplayZh     string    `json:"display_zh,omitempty"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// FocusStack is a concurrency-safe bounded ring buffer of recent entity
// bindings. Entries expire after TTL so a stale subject cannot hijack a much
// later unrelated question.
type FocusStack struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	now      func() time.Time
	entries  []FocusEntry // oldest first
}

// NewFocusStack builds a stack. capacity<=0 defaults to 5; ttl<=0 defaults to
// 15 minutes.
func NewFocusStack(capacity int, ttl time.Duration) *FocusStack {
	if capacity <= 0 {
		capacity = 5
	}
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	return &FocusStack{capacity: capacity, ttl: ttl, now: time.Now}
}

// Push records a binding, merging a repeated (name, kind) pair so follow-up
// turns refresh its timestamp instead of filling the buffer with duplicates.
func (f *FocusStack) Push(entry FocusEntry) {
	if f == nil || strings.TrimSpace(entry.CanonicalName) == "" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	entry.CanonicalName = strings.TrimSpace(entry.CanonicalName)
	entry.Kind = strings.TrimSpace(entry.Kind)
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = f.now()
	}
	f.pruneLocked()
	for i := range f.entries {
		if f.entries[i].CanonicalName == entry.CanonicalName && f.entries[i].Kind == entry.Kind {
			f.entries = append(f.entries[:i], f.entries[i+1:]...)
			break
		}
	}
	f.entries = append(f.entries, entry)
	if len(f.entries) > f.capacity {
		f.entries = append([]FocusEntry{}, f.entries[len(f.entries)-f.capacity:]...)
	}
}

// PushEntity is the canonical_name/kind convenience form.
func (f *FocusStack) PushEntity(name, kind, displayZh string) {
	f.Push(FocusEntry{CanonicalName: name, Kind: kind, DisplayZh: displayZh})
}

// Snapshot returns live entries newest first. The returned slice is a copy.
func (f *FocusStack) Snapshot() []FocusEntry {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruneLocked()
	out := make([]FocusEntry, 0, len(f.entries))
	for i := len(f.entries) - 1; i >= 0; i-- {
		out = append(out, f.entries[i])
	}
	return out
}

// Len reports the number of live (non-expired) entries.
func (f *FocusStack) Len() int {
	return len(f.Snapshot())
}

// Clear drops every entry (session reset).
func (f *FocusStack) Clear() {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = nil
}

// Latest returns the newest live entry, optionally restricted to one kind.
func (f *FocusStack) Latest(kind string) (FocusEntry, bool) {
	if f == nil {
		return FocusEntry{}, false
	}
	kind = strings.TrimSpace(kind)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pruneLocked()
	for i := len(f.entries) - 1; i >= 0; i-- {
		if kind == "" || f.entries[i].Kind == kind {
			return f.entries[i], true
		}
	}
	return FocusEntry{}, false
}

// ResolvePronoun returns the most recent live binding when the question carries
// a back-reference/attribute-follow-up cue. A non-pronoun question never binds,
// which prevents silent cross-turn contamination.
func (f *FocusStack) ResolvePronoun(question string) (FocusEntry, bool) {
	return f.ResolvePronounKind(question, "")
}

// ResolvePronounKind is ResolvePronoun restricted to one entity kind.
func (f *FocusStack) ResolvePronounKind(question, kind string) (FocusEntry, bool) {
	if f == nil || !HasPronounCue(question) {
		return FocusEntry{}, false
	}
	return f.Latest(kind)
}

func (f *FocusStack) pruneLocked() {
	cutoff := f.now().Add(-f.ttl)
	out := f.entries[:0]
	for _, entry := range f.entries {
		if entry.UpdatedAt.After(cutoff) {
			out = append(out, entry)
		}
	}
	f.entries = out
}

// pronounCueRE is an explicit back-reference ("它 / 这艘 / 那个 / it").
var pronounCueRE = regexp.MustCompile(`(?i)(它|这艘|那艘|这船|那船|这架|那架|这个|那个|该船|该任务|上述|刚才|刚那|\bit\b|\bits\b|\bthis one\b|\bthat one\b)`)

// attributeFollowupRE is a bare property question that only makes sense against
// the previous subject ("手续费多少", "在哪买", "材料是什么").
var attributeFollowupRE = regexp.MustCompile(`(?i)^(手续费|冷却|时效|材料|价格|多少钱|在哪买|哪买|哪里买|怎么去|要什么材料|什么材料)[^，。！？?]{0,12}$`)

// domainNounRE means the question names a new subject/domain itself, so a bare
// attribute word must not borrow the previous turn's entity.
var domainNounRE = regexp.MustCompile(`(?i)(船|飞船|舰|任务|货物|商品|物品|蓝图|材料|地点|空间站|终端|星系|厂家|武器|配件|护甲|组件)`)

// HasPronounCue reports whether a question carries a back-reference that
// justifies borrowing the session focus subject. A bare attribute question with
// a new domain noun ("任务要交多少钱") deliberately does not.
func HasPronounCue(question string) bool {
	q := strings.TrimSpace(question)
	if pronounCueRE.MatchString(q) {
		return true
	}
	if domainNounRE.MatchString(q) {
		return false
	}
	return attributeFollowupRE.MatchString(q)
}

func ambiguousNames(st *State) map[string]bool {
	out := map[string]bool{}
	if st == nil || st.Audit == nil {
		return out
	}
	for _, binding := range st.Audit.BoundEntities {
		if len(binding.AmbiguousCandidates) > 0 {
			out[binding.CanonicalName] = true
		}
	}
	return out
}

// rememberFocus persists the successfully bound entities of a finished turn.
// Ambiguous or failed bindings are deliberately not stored.
func rememberFocus(st *State) {
	if st == nil || st.Focus == nil || st.Status == StatusFailed || st.Status == StatusNotFact {
		return
	}
	for _, b := range st.ExtraBindings {
		if b.CanonicalName == "" || len(b.AmbiguousCandidates) > 0 {
			continue
		}
		st.Focus.PushEntity(b.CanonicalName, b.Kind, "")
	}
	blocked := ambiguousNames(st)
	for _, ev := range st.Evidence {
		if asString(ev["tool"]) != "sc_resolve_name" {
			continue
		}
		for _, row := range anyx.Maps(ev["data"]) {
			name := asString(row["canonical_name"])
			kind := asString(row["kind"])
			if name == "" || kind == "" || kind == "dictionary_term" || blocked[name] {
				continue
			}
			st.Focus.PushEntity(name, kind, asString(row["display_zh"]))
		}
	}
}
