// Package mechanics loads and searches declarative Star Citizen game-mechanics
// causal cards from embedded defaults and optional hot-reloaded disk files.
package mechanics

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed cards/*.md
var embeddedFS embed.FS

// Card is one declarative game-mechanics causal guide.
type Card struct {
	Topic           string   `json:"topic"`
	Title           string   `json:"title"`
	Version         string   `json:"version,omitempty"`
	Keywords        []string `json:"keywords,omitempty"`
	LocalCoverage   string   `json:"local_coverage,omitempty"`
	ExternalDomains []string `json:"external_domains,omitempty"`
	Body            string   `json:"body"`
	Source          string   `json:"source,omitempty"`
}

// Store holds embedded cards and optionally hot-reloads overrides from disk.
type Store struct {
	mu       sync.Mutex
	dir      string
	modStamp string
	cards    map[string]Card
}

var defaultStore = NewStore("")

// NewStore creates a mechanics card store. If dir is empty, ResolveDir() is used.
func NewStore(dir string) *Store {
	return &Store{dir: strings.TrimSpace(dir)}
}

// DefaultStore returns the process-wide mechanics card store.
func DefaultStore() *Store { return defaultStore }

// SetDir overrides the external mechanics directory on the default store.
func SetDir(dir string) {
	defaultStore.mu.Lock()
	defer defaultStore.mu.Unlock()
	defaultStore.dir = strings.TrimSpace(dir)
	defaultStore.modStamp = ""
	defaultStore.cards = nil
}

// Search returns up to limit matching cards using the default store.
func Search(topic, query string, limit int) []Card {
	return defaultStore.Search(topic, query, limit)
}

// ListAll returns all loaded mechanics cards sorted by topic.
func ListAll() []Card {
	return defaultStore.ListAll()
}

// ListAll returns all loaded mechanics cards sorted by topic.
func (s *Store) ListAll() []Card {
	cards := s.snapshot()
	out := make([]Card, 0, len(cards))
	for _, c := range cards {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Topic < out[j].Topic })
	return out
}

// Search returns up to limit matching cards ordered by relevance.
func (s *Store) Search(topic, query string, limit int) []Card {
	if limit <= 0 {
		limit = 2
	}
	if limit > 3 {
		limit = 3
	}
	cards := s.snapshot()
	if len(cards) == 0 {
		return nil
	}
	t := strings.ToLower(strings.TrimSpace(topic))
	if t != "" {
		if c, ok := cards[t]; ok {
			return []Card{c}
		}
		// Partial topic match (e.g. "mining" -> "mining_and_crafting").
		matched := make([]Card, 0, len(cards))
		for k, c := range cards {
			if strings.Contains(k, t) {
				matched = append(matched, c)
			}
		}
		if len(matched) > 0 {
			sort.Slice(matched, func(i, j int) bool { return matched[i].Topic < matched[j].Topic })
			if len(matched) > limit {
				matched = matched[:limit]
			}
			return matched
		}
	}

	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		// Return deterministic list capped by limit when neither topic nor query is given.
		all := make([]Card, 0, len(cards))
		for _, c := range cards {
			all = append(all, c)
		}
		sort.Slice(all, func(i, j int) bool { return all[i].Topic < all[j].Topic })
		if len(all) > limit {
			all = all[:limit]
		}
		return all
	}

	type scored struct {
		card  Card
		score int
	}
	terms := splitQueryTerms(q)
	ranked := make([]scored, 0, len(cards))
	for _, c := range cards {
		if sc := scoreCard(c, q, terms); sc > 0 {
			ranked = append(ranked, scored{card: c, score: sc})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].card.Topic < ranked[j].card.Topic
	})
	if len(ranked) > limit {
		ranked = ranked[:limit]
	}
	out := make([]Card, 0, len(ranked))
	for _, r := range ranked {
		out = append(out, r.card)
	}
	return out
}

func (s *Store) snapshot() map[string]Card {
	s.mu.Lock()
	defer s.mu.Unlock()
	dir := s.resolveDirLocked()
	stamp := dirStamp(dir)
	if s.cards != nil && stamp == s.modStamp {
		return s.cards
	}
	merged := loadEmbeddedCards()
	if dir != "" {
		for k, c := range loadDirCards(dir) {
			merged[k] = c
		}
	}
	s.cards = merged
	s.modStamp = stamp
	return s.cards
}

func (s *Store) resolveDirLocked() string {
	if s.dir != "" {
		return s.dir
	}
	if env := strings.TrimSpace(os.Getenv("SC_SEARCH_MECHANICS_DIR")); env != "" {
		return env
	}
	if wd, err := os.Getwd(); err == nil {
		for _, cand := range []string{
			filepath.Join(wd, "data", "mechanics"),
			filepath.Join(filepath.Dir(wd), "data", "mechanics"),
		} {
			if isDir(cand) {
				return cand
			}
		}
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(filepath.Dir(exe)), "data", "mechanics")
		if isDir(cand) {
			return cand
		}
	}
	return ""
}

func loadEmbeddedCards() map[string]Card {
	out := map[string]Card{}
	entries, err := fs.ReadDir(embeddedFS, "cards")
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		raw, err := fs.ReadFile(embeddedFS, "cards/"+entry.Name())
		if err != nil {
			continue
		}
		if card, ok := parseCard(string(raw), "embedded"); ok {
			out[strings.ToLower(card.Topic)] = card
		}
	}
	return out
}

func loadDirCards(dir string) map[string]Card {
	out := map[string]Card{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return out
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if card, ok := parseCard(string(raw), path); ok {
			out[strings.ToLower(card.Topic)] = card
		}
	}
	return out
}

func parseCard(raw, source string) (Card, bool) {
	text := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return Card{}, false
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return Card{}, false
	}
	header := rest[:end]
	body := strings.TrimSpace(rest[end+5:])
	c := Card{Body: body, Source: source}
	for _, line := range strings.Split(header, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexByte(line, ':')
		if idx <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:idx]))
		val := strings.TrimSpace(line[idx+1:])
		switch key {
		case "topic":
			c.Topic = val
		case "title":
			c.Title = val
		case "version":
			c.Version = val
		case "local_coverage":
			c.LocalCoverage = strings.ToLower(val)
		case "keywords":
			c.Keywords = splitCSV(val)
		case "external_domains":
			c.ExternalDomains = splitCSV(val)
		}
	}
	if strings.TrimSpace(c.Topic) == "" {
		return Card{}, false
	}
	return c, true
}

func splitCSV(raw string) []string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "[")
	raw = strings.TrimSuffix(raw, "]")
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.Trim(strings.TrimSpace(p), `"'`)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func splitQueryTerms(q string) []string {
	fields := strings.FieldsFunc(q, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ',' || r == '，' || r == '、' || r == '/'
	})
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func scoreCard(c Card, fullQ string, terms []string) int {
	score := 0
	topicL := strings.ToLower(c.Topic)
	titleL := strings.ToLower(c.Title)
	bodyL := strings.ToLower(c.Body)
	if strings.Contains(topicL, fullQ) || strings.Contains(titleL, fullQ) {
		score += 10
	}
	for _, kw := range c.Keywords {
		kwL := strings.ToLower(kw)
		if strings.Contains(fullQ, kwL) || strings.Contains(kwL, fullQ) {
			score += 5
		}
	}
	for _, term := range terms {
		if strings.Contains(topicL, term) || strings.Contains(titleL, term) {
			score += 6
		}
		for _, kw := range c.Keywords {
			if strings.Contains(strings.ToLower(kw), term) {
				score += 5
				break
			}
		}
		if strings.Contains(bodyL, term) {
			score += 1
		}
	}
	return score
}

func dirStamp(dir string) string {
	if dir == "" {
		return "none"
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "missing"
	}
	var b strings.Builder
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		if info, err := e.Info(); err == nil {
			b.WriteString(e.Name())
			b.WriteByte(':')
			b.WriteString(info.ModTime().UTC().Format(time.RFC3339Nano))
			b.WriteByte(';')
		}
	}
	return b.String()
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
